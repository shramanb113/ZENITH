// Package localembedder provides in-process sentence embeddings from ONNX
// models (all-MiniLM-L6-v2, gte-small, bge-small-en-v1.5 — see spec.go). One
// model and the onnxruntime library are compiled into the binary via go:embed
// when they are in assets/ at build time (release builds) and read from
// ~/.zenith otherwise; other registered models are loaded from a models
// directory (see NewByID and `zenith models`).
//
// Requires CGo (CGO_ENABLED=1) and a C compiler to build. Without CGo, New()
// returns an error and the caller should fall back to a deterministic embedder.
//
//go:generate go run ../../../scripts/download_assets.go
package localembedder

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/ai/modelspec"

	"github.com/shramanb113/ZENITH/internal/panics"
)

// modelIDBytes names the registry entry the bundled model.onnx corresponds to.
// scripts/download_assets.go writes it next to the model it downloads, so the
// two can never disagree.
//
//go:embed assets/model.id
var modelIDBytes []byte

// BundledID is the registry ID of the model compiled into this binary.
func BundledID() string {
	if id := strings.TrimSpace(string(modelIDBytes)); id != "" {
		return id
	}
	return modelspec.DefaultID
}

// Embedder implements embedding.Embedder using in-process ONNX inference.
// All methods are safe for concurrent use.
type Embedder struct {
	spec   Spec
	window int // tokens read per text, [CLS] and [SEP] included
	tok    *tokenizer
	model  *onnxModel
	gpu    *textBatcher // nil unless GPU indexing is on
	dense  *denseLayer  // optional trained projection applied after pooling (see spec.DenseURL)
}

// New loads the bundled ONNX model and returns a ready Embedder.
// Requires CGo (CGO_ENABLED=1). Returns an error if CGo is unavailable or
// the onnxruntime library cannot be initialised.
func New() (*Embedder, error) {
	spec, err := Lookup(BundledID())
	if err != nil {
		return nil, err
	}
	model, err := defaultModel()
	if err != nil {
		return nil, err
	}
	return newEmbedder(spec, model, vocabBytes, nil)
}

// NewByID returns the embedder for a registered model. The bundled model is
// used directly; any other model is read from modelsDir/<id>/model.onnx (the
// layout `zenith models pull <id>` produces). An empty id means the bundled one.
func NewByID(id, modelsDir string) (*Embedder, error) {
	if id == "" || strings.EqualFold(id, BundledID()) {
		return New()
	}
	spec, err := Lookup(id)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(modelsDir, spec.ID)
	model, err := os.ReadFile(filepath.Join(dir, "model.onnx"))
	if err != nil {
		return nil, fmt.Errorf("localembedder: model %q is not installed (%w) — run: zenith models pull %s", spec.ID, err, spec.ID)
	}
	vocab := vocabBytes // every registered model shares the BERT-uncased vocabulary
	if v, err := os.ReadFile(filepath.Join(dir, "vocab.txt")); err == nil {
		vocab = v
	}
	var dense []byte
	if spec.DenseURL != "" {
		dense, err = os.ReadFile(filepath.Join(dir, "dense.safetensors"))
		if err != nil {
			return nil, fmt.Errorf("localembedder: model %q is missing its trained dense projection (%w) — run: zenith models pull %s", spec.ID, err, spec.ID)
		}
	}
	return newEmbedder(spec, model, vocab, dense)
}

func newEmbedder(spec Spec, model, vocab, dense []byte) (*Embedder, error) {
	if err := unavailable(); err != nil {
		return nil, err
	}
	tok, err := newTokenizerFromBytes(vocab, spec.Cased)
	if err != nil {
		return nil, fmt.Errorf("localembedder: tokenizer: %w", err)
	}

	libPath, err := ortLibPath()
	if err != nil {
		return nil, fmt.Errorf("localembedder: extract ort lib: %w", err)
	}

	gpu := gpuDir(spec)
	if gpu != "" {
		// The GPU runtime is older than some Go bindings can load: a program
		// that asks for a newer one keeps the bundled runtime and the CPU.
		if err := initORT(filepath.Join(gpu, "onnxruntime.dll")); err != nil {
			fmt.Fprintf(os.Stderr, "zenith: GPU off, using the CPU: %v\n", err)
			gpu = ""
		}
	}

	m, err := newOnnxModel(model, libPath, !spec.NoTokenTypeIDs, spec.HiddenOutput)
	if err != nil {
		return nil, fmt.Errorf("localembedder: ort session: %w", err)
	}

	e := &Embedder{spec: spec, window: defaultWindow, tok: tok, model: m}
	if len(dense) > 0 {
		d, err := parseDenseSafetensors(dense)
		if err != nil {
			return nil, fmt.Errorf("localembedder: dense projection: %w", err)
		}
		if d.in != e.hiddenDims() || d.out != spec.Dims {
			return nil, fmt.Errorf("localembedder: dense projection shape [%d,%d] does not match model dims (hidden %d, output %d)", d.out, d.in, e.hiddenDims(), spec.Dims)
		}
		e.dense = d
	}
	if gpu != "" {
		if err := e.attachGPU(gpu); err != nil {
			fmt.Fprintf(os.Stderr, "zenith: GPU off, using the CPU: %v\n", err)
		}
	}
	return e, nil
}

// hiddenDims is the transformer's native hidden size — what pooling reads
// from the raw ONNX output — which equals spec.Dims unless HiddenDims
// overrides it (a non-square Dense projection; see Spec.HiddenDims).
func (e *Embedder) hiddenDims() int {
	if e.spec.HiddenDims > 0 {
		return e.spec.HiddenDims
	}
	return e.spec.Dims
}

// WithWindow returns an embedder that reads n tokens per text (128 to 512),
// sharing this one's model session. A text that fits both windows gets the same
// vector from either. Experimental.
func (e *Embedder) WithWindow(n int) (*Embedder, error) {
	if n < 128 || n > 512 {
		return nil, fmt.Errorf("localembedder: window %d outside 128..512", n)
	}
	c := *e
	c.window = n
	return &c, nil
}

// Spec returns the model description this embedder runs.
func (e *Embedder) Spec() Spec { return e.spec }

// seqLenFor rounds n up to a multiple of 8 (efficient ONNX kernel shapes),
// capped at window. The model has dynamic sequence axes — padding every input
// to a fixed 256 wastes 3–60× compute on typical passages and single words.
func seqLenFor(n, window int) int {
	const align = 8
	l := (n + align - 1) / align * align
	if l > window {
		l = window
	}
	return l
}

func (e *Embedder) pool(hidden []float32, mask []int64, seqLen int) []float32 {
	var vec []float32
	if e.spec.Pooling == PoolCLS {
		vec = append([]float32(nil), hidden[:e.hiddenDims()]...)
	} else {
		vec = meanPool(hidden, mask, seqLen, e.hiddenDims())
	}
	if e.dense != nil {
		vec = e.dense.apply(vec)
	}
	return l2Normalize(vec)
}

// Embed returns an L2-normalised vector for a document (or any symmetric text).
func (e *Embedder) Embed(_ context.Context, text string) ([]float32, error) {
	return e.embedOne(e.spec.DocPrefix + text)
}

// EmbedQuery embeds a search query. For models trained with a query
// instruction (bge) that prefix is applied; for symmetric models it is
// identical to Embed. The engine calls this on the search path when available
// (see embedding.QueryEmbedder).
func (e *Embedder) EmbedQuery(_ context.Context, text string) ([]float32, error) {
	return e.embedOne(e.spec.QueryPrefix + text)
}

func (e *Embedder) embedOne(text string) ([]float32, error) {
	return e.embed(text, e.model.infer)
}

// CacheIdentityFor is what the vector of text is cached under. A text longer
// than the default window gets another vector from another window, so it has an
// entry per window; every other text shares one with all of them.
func (e *Embedder) CacheIdentityFor(text string) string {
	if e.window != defaultWindow {
		shared := min(e.window, defaultWindow)
		if len(e.tok.encodeIDs(e.spec.QueryPrefix+text, shared+1)) > shared {
			return fmt.Sprintf("%s|w%d", e.Name(), e.window)
		}
	}
	return e.Name()
}

type inferFunc func(inputIDs, attnMask, typeIDs []int64, batchSize, seqLen, hiddenSize int) ([]float32, error)

func (e *Embedder) embed(text string, infer inferFunc) ([]float32, error) {
	ids := e.tok.encodeIDs(text, e.window)
	seqLen := seqLenFor(len(ids), e.window)

	flatIDs := make([]int64, seqLen)
	flatMask := make([]int64, seqLen)
	flatTypeIDs := make([]int64, seqLen)
	copy(flatIDs, ids)
	for i := range ids {
		flatMask[i] = 1
	}

	hidden, err := infer(flatIDs, flatMask, flatTypeIDs, 1, seqLen, e.hiddenDims())
	if err != nil {
		return nil, err
	}
	return e.pool(hidden, flatMask, seqLen), nil
}

// EmbedBatch returns the embeddings of texts, each computed on its own, several
// at once. A text gets the same vector as from Embed whatever is beside it: the
// int8 model quantises a forward pass as a whole, so batching texts into one
// pass changes their vectors, and pays for the padding besides.
func (e *Embedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if e.gpu != nil {
		prefixed := make([]string, len(texts))
		for i, t := range texts {
			prefixed[i] = e.spec.DocPrefix + t
		}
		return e.gpu.embed(ctx, prefixed)
	}
	session, err := e.model.batchSession()
	if err != nil {
		return nil, err
	}
	infer := func(inputIDs, attnMask, typeIDs []int64, n, seqLen, hidden int) ([]float32, error) {
		return e.model.run(session, inputIDs, attnMask, typeIDs, n, seqLen, hidden)
	}

	result := make([][]float32, len(texts))
	var (
		wg    sync.WaitGroup
		next  atomic.Int64
		first atomic.Pointer[error]
	)
	for range min(len(texts), cap(e.model.slots)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for first.Load() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(texts) {
					return
				}
				if err := ctx.Err(); err != nil {
					first.CompareAndSwap(nil, &err)
					return
				}
				vec, err := e.embedSlot(e.spec.DocPrefix+texts[i], infer)
				if err != nil {
					first.CompareAndSwap(nil, &err)
					return
				}
				result[i] = vec
			}
		}()
	}
	wg.Wait()
	if err := first.Load(); err != nil {
		return nil, *err
	}
	return result, nil
}

// embedSlot is embed holding one of the model's slots, on a batch's goroutine.
func (e *Embedder) embedSlot(text string, infer inferFunc) (vec []float32, err error) {
	e.model.slots <- struct{}{}
	defer func() { <-e.model.slots }()
	defer panics.Recover("localembedder: embedding", func(perr error) { err = perr })
	return e.embed(text, infer)
}

// Dimensions returns the model's output size.
func (e *Embedder) Dimensions() int { return e.spec.Dims }

// FileWorkers is how many files to embed at once: many when a GPU gathers
// their passages into batches, otherwise no preference.
func (e *Embedder) FileWorkers() int {
	if e.gpu != nil {
		return 128
	}
	return 0
}

// Name identifies the embedding model for index-file compatibility checks
// (see internal/ai/embedding.Named).
func (e *Embedder) Name() string { return e.spec.IndexName() }

// Verify interfaces at compile time.
var (
	_ embedding.Embedder      = (*Embedder)(nil)
	_ embedding.QueryEmbedder = (*Embedder)(nil)
	_ embedding.TokenCounter  = (*Embedder)(nil)
)
