//go:build cgo

package localembedder

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ort "github.com/yalue/onnxruntime_go"
)

func checkEmbedder(t *testing.T, id string, inputs []string, output string) {
	t.Helper()
	dir := installedModel(t, id)
	checkGraph(t, filepath.Join(dir, id, "model.onnx"), inputs, output, -1, -1, 384)
	checkSharedVocab(t, filepath.Join(dir, id, "vocab.txt"))

	e, err := NewByID(id, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.model.close()
	// Both cards give a 512-token maximum; the arms run at that window.
	wide, err := e.WithWindow(512)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := wide.Embed(ctx, strings.Repeat("word ", 600)); err != nil {
		t.Fatalf("a full 512-token window: %v", err)
	}
	q, err := e.EmbedQuery(ctx, "how many calories are in an apple")
	if err != nil {
		t.Fatal(err)
	}
	docs, err := e.EmbedBatch(ctx, []string{
		"A medium apple has about 95 calories.",
		"The treaty was signed after a long negotiation between the two governments.",
	})
	if err != nil {
		t.Fatal(err)
	}
	dot := func(a, b []float32) (s float64) {
		for i := range a {
			s += float64(a[i]) * float64(b[i])
		}
		return s
	}
	if len(q) != 384 || len(docs) != 2 || len(docs[0]) != 384 {
		t.Fatalf("dims: query %d, %d docs", len(q), len(docs))
	}
	if n := math.Sqrt(dot(q, q)); math.Abs(n-1) > 1e-4 {
		t.Errorf("query vector has length %v", n)
	}
	if dot(q, docs[0]) <= dot(q, docs[1]) {
		t.Errorf("relevant passage %v, unrelated %v", dot(q, docs[0]), dot(q, docs[1]))
	}
}

func TestEmbedderSpec_snowflake_arctic_embed_s(t *testing.T) {
	checkEmbedder(t, "snowflake-arctic-embed-s", bertInputs, "last_hidden_state")
}

func TestEmbedderSpec_mxbai_embed_xsmall_v1(t *testing.T) {
	checkEmbedder(t, "mxbai-embed-xsmall-v1", noTypeInput, "token_embeddings")
}

// This export also carries the pooled vector. Pooling token_embeddings here
// must give the same one, which pins both the output read and the pooling.
func TestEmbedderSpec_mxbai_PoolingMatchesExport(t *testing.T) {
	const id, text = "mxbai-embed-xsmall-v1", "A medium apple has about 95 calories."
	dir := installedModel(t, id)
	e, err := NewByID(id, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.model.close()
	got, err := e.Embed(context.Background(), text)
	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(dir, id, "model.onnx"))
	if err != nil {
		t.Fatal(err)
	}
	session, err := ort.NewDynamicAdvancedSessionWithONNXData(data, []string{"input_ids", "attention_mask"}, []string{"sentence_embedding"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Destroy()
	// Padded as embedOne pads: int8 activations are scaled over the whole tensor.
	tokens := e.tok.encodeIDs(text, e.window)
	seqLen := seqLenFor(len(tokens), e.window)
	ids, mask := make([]int64, seqLen), make([]int64, seqLen)
	copy(ids, tokens)
	for i := range tokens {
		mask[i] = 1
	}
	shape := ort.NewShape(1, int64(seqLen))
	in, err := ort.NewTensor(shape, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Destroy()
	am, err := ort.NewTensor(shape, mask)
	if err != nil {
		t.Fatal(err)
	}
	defer am.Destroy()
	out, err := ort.NewEmptyTensor[float32](ort.NewShape(1, 384))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Destroy()
	if err := session.Run([]ort.Value{in, am}, []ort.Value{out}); err != nil {
		t.Fatal(err)
	}
	want := l2Normalize(append([]float32(nil), out.GetData()...))
	var cos float64
	for i := range want {
		cos += float64(want[i]) * float64(got[i])
	}
	if cos < 0.999 {
		t.Errorf("cosine with the export's sentence_embedding is %v", cos)
	}
}
