package sidecar

// A Chroma client that embeds text itself sends only vectors to query, never
// the question. To serve it, the vectors that arrive beside documents are kept
// in a file in the collection's folder, and a vector query ranks them by
// cosine, as Chroma does. ZENITH's own hybrid ranking needs the text and is
// used for query_texts.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

const chromaVectorFile = "chroma.vectors"

// errNoVectors answers a vector query nothing stored can be compared with.
var errNoVectors = errors.New("this collection holds no vectors of the query's size: a query by vector compares " +
	"it with the embeddings sent to add, so add documents with the same embedding function, or send \"query_texts\"")

// vectorRecord is one line of the file. Text is a hash of the document the
// vector was made from, so a document changed or removed since, by any route,
// is not ranked by an old vector.
type vectorRecord struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Vec  []byte `json:"vec"` // little-endian float32, unit length
}

type vectorCache struct {
	size     int64
	modified time.Time
	records  map[string]vectorRecord
}

type vectorStore struct {
	mu    sync.Mutex
	cache map[string]vectorCache // by file path
}

func textHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

// unitBytes packs v at unit length; false for a vector with no direction.
func unitBytes(v []float32) ([]byte, bool) {
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if norm == 0 || math.IsInf(norm, 0) || math.IsNaN(norm) {
		return nil, false
	}
	norm = math.Sqrt(norm)
	out := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(float32(float64(x)/norm)))
	}
	return out, true
}

func cosineDistance(a, b []byte) float64 {
	var dot float64
	for i := 0; i+4 <= len(a); i += 4 {
		dot += float64(math.Float32frombits(binary.LittleEndian.Uint32(a[i:]))) *
			float64(math.Float32frombits(binary.LittleEndian.Uint32(b[i:])))
	}
	return 1 - dot
}

// load returns the newest record of each id. The caller holds s.mu.
func (s *vectorStore) load(path string) (map[string]vectorRecord, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		delete(s.cache, path)
		return map[string]vectorRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	if c, ok := s.cache[path]; ok && c.size == info.Size() && c.modified.Equal(info.ModTime()) {
		return c.records, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	records := map[string]vectorRecord{}
	lines := 0
	scan := bufio.NewScanner(bytes.NewReader(data))
	scan.Buffer(nil, len(data)+1)
	for scan.Scan() {
		var r vectorRecord
		if json.Unmarshal(scan.Bytes(), &r) != nil {
			continue // a write cut short
		}
		records[r.ID] = r
		lines++
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if lines > 2*len(records)+100 {
		if info, err = rewriteVectors(path, records); err != nil {
			return nil, err
		}
	}
	if s.cache == nil {
		s.cache = map[string]vectorCache{}
	}
	s.cache[path] = vectorCache{info.Size(), info.ModTime(), records}
	return records, nil
}

func rewriteVectors(path string, records map[string]vectorRecord) (os.FileInfo, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	for _, r := range records {
		if err := enc.Encode(r); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(path+".tmp", out.Bytes(), 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return nil, err
	}
	return os.Stat(path)
}

// keep stores the vectors sent beside the documents ids name, after those
// documents have been stored.
func (s *Server) keepVectors(ctx context.Context, name string, ids []string, vectors [][]float32) error {
	if len(vectors) != len(ids) {
		return nil
	}
	return s.cfg.Collections.WithDir(ctx, name, func(db *zenith.DB, dir string) error {
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		for i, id := range ids {
			if _, marker := textFromVector(vectors[i]); marker {
				continue
			}
			packed, ok := unitBytes(vectors[i])
			if !ok {
				continue
			}
			text, found, err := db.Get(id)
			if err != nil {
				return err
			}
			if found {
				if err := enc.Encode(vectorRecord{id, textHash(text), packed}); err != nil {
					return err
				}
			}
		}
		if out.Len() == 0 {
			return nil
		}
		s.vectors.mu.Lock()
		defer s.vectors.mu.Unlock()
		f, err := os.OpenFile(filepath.Join(dir, chromaVectorFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		// The leading newline ends a line an earlier write left unfinished.
		_, err = f.Write(append([]byte("\n"), out.Bytes()...))
		return errors.Join(err, f.Close())
	})
}

type vectorHit struct {
	id       string
	distance float64
}

// nearest ranks the collection's documents by cosine distance to query.
func (s *Server) nearest(ctx context.Context, name string, query []float32, filter *zenith.Filter, n int) ([]vectorHit, error) {
	want, ok := unitBytes(query)
	if !ok {
		return nil, errNoVectors
	}
	var hits []vectorHit
	err := s.cfg.Collections.WithDir(ctx, name, func(db *zenith.DB, dir string) error {
		s.vectors.mu.Lock()
		records, err := s.vectors.load(filepath.Join(dir, chromaVectorFile))
		var comparable []vectorRecord
		for _, r := range records {
			if len(r.Vec) == len(want) {
				comparable = append(comparable, r)
			}
		}
		s.vectors.mu.Unlock()
		if err != nil {
			return err
		}
		if len(comparable) == 0 && db.Count() > 0 {
			return errNoVectors
		}
		slices.SortFunc(comparable, func(a, b vectorRecord) int {
			if d := cosineDistance(a.Vec, want) - cosineDistance(b.Vec, want); d < 0 {
				return -1
			} else if d > 0 {
				return 1
			}
			return strings.Compare(a.ID, b.ID)
		})
		for _, r := range comparable {
			if len(hits) == n {
				break
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			text, found, err := db.Get(r.ID)
			if err != nil {
				return err
			}
			if !found || textHash(text) != r.Text {
				continue
			}
			if filter != nil {
				attrs, err := db.GetAttrs(r.ID)
				if err != nil {
					return err
				}
				if !filter.Matches(attrs) {
					continue
				}
			}
			hits = append(hits, vectorHit{r.ID, cosineDistance(r.Vec, want)})
		}
		return nil
	})
	return hits, err
}
