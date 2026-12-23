package evalrun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// stamp describes how an index was built, in <db>.stamp beside it. An index is
// reused only when everything that could change it is the same and known.
type stamp struct {
	Key     stampKey
	Seconds float64          // the build's indexing time
	Docs    int              // documents or files added
	Files   map[string]int64 // the index files and their sizes
}

type stampKey struct {
	Commit    string // of the index-affecting code; empty when unknown
	Binary    string // hash of this program, which may be older than the checkout
	Model     string
	ModelsDir string
	ModelFile string // sizes and times of a named model's files
	Chunking  zenith.ChunkOptions
	PathParts int
	BM25      bool
	Input     string // hash of what was indexed
}

var binaryHash = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	f, err := os.Open(exe)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
})

// keyFor returns the stamp key of an index of input, and false when some part
// of it cannot be told: such an index is neither reused nor stamped.
func keyFor(o Options, c config, input string) (stampKey, bool) {
	k := stampKey{
		Commit: o.Commit, Binary: binaryHash(), Model: o.Model, ModelsDir: o.ModelsDir,
		Chunking: o.Chunking, PathParts: o.Knobs.PathParts, BM25: c.bm25, Input: input,
	}
	known := k.Commit != "" && k.Binary != "" && k.Input != ""
	// Ollama holds its own model files; the id stands for them, so a model
	// pulled again under the same name is not noticed.
	if _, remote := ollamaModel(o.Model); !c.bm25 && o.Model != "" && !remote {
		k.ModelFile = modelFiles(o.ModelsDir, o.Model)
		known = known && k.ModelFile != ""
	}
	return k, known
}

// modelFiles identifies the files of a model on disk; empty when there are none.
func modelFiles(dir, id string) string {
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".zenith", "models")
	}
	var sb strings.Builder
	err := filepath.WalkDir(filepath.Join(dir, id), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&sb, "%s %d %d\n", d.Name(), info.Size(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		return ""
	}
	return sb.String()
}

// indexFiles lists the files of the database at path, without its stamp.
func indexFiles(path string) (map[string]int64, error) {
	names, err := filepath.Glob(path + "*")
	if err != nil {
		return nil, err
	}
	files := map[string]int64{}
	for _, name := range names {
		if name == path+".stamp" {
			continue
		}
		st, err := os.Stat(name)
		if err != nil {
			return nil, err
		}
		files[filepath.Base(name)] = st.Size()
	}
	return files, nil
}

func total(files map[string]int64) (n int64) {
	for _, size := range files {
		n += size
	}
	return n
}

// cached returns the stamp of the index at path if it was built as key says and
// its files are as they were left.
func cached(path string, key stampKey) (stamp, bool) {
	var s stamp
	b, err := os.ReadFile(path + ".stamp")
	if err != nil || json.Unmarshal(b, &s) != nil || s.Key != key {
		return stamp{}, false
	}
	files, err := indexFiles(path)
	if err != nil || len(s.Files) == 0 || !maps.Equal(files, s.Files) {
		return stamp{}, false
	}
	return s, true
}

func writeStamp(path string, s stamp) error {
	b, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path+".stamp", b, 0o644)
}

// removeIndex deletes the database at path, its stamp first so that a partly
// removed index is never taken for a whole one.
func removeIndex(path string) error {
	if err := os.Remove(path + ".stamp"); err != nil && !os.IsNotExist(err) {
		return err
	}
	old, err := filepath.Glob(path + "*")
	if err != nil {
		return err
	}
	for _, f := range old {
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	return nil
}

// hashDocs identifies a set of documents.
func hashDocs(docs map[string]string) string {
	h := sha256.New()
	for _, id := range slices.Sorted(maps.Keys(docs)) {
		fmt.Fprintf(h, "%d:%s%d:%s", len(id), id, len(docs[id]), docs[id])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// hashSnapshot identifies the files a snapshot would be indexed from.
func hashSnapshot(root string) (string, error) {
	files, _, err := snapshotFiles(root)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, f := range files {
		b, err := os.ReadFile(f.path)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%d:%s%d:", len(f.rel), f.rel, len(b))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
