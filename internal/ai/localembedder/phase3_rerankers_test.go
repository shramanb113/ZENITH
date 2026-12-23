//go:build cgo

package localembedder

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	ort "github.com/yalue/onnxruntime_go"
)

// installedModel returns the models directory holding id, or skips. The
// directory is ZENITH_TEST_MODELS, else where `zenith models pull` writes.
func installedModel(t *testing.T, id string) string {
	t.Helper()
	dir := os.Getenv("ZENITH_TEST_MODELS")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip(err)
		}
		dir = filepath.Join(home, ".zenith", "models")
	}
	if _, err := os.Stat(filepath.Join(dir, id, "model.onnx")); err != nil {
		t.Skipf("%s is not installed under %s", id, dir)
	}
	return dir
}

// checkGraph compares the ONNX graph's inputs and its one output with what the
// session wrappers feed and read. A dimension of -1 is dynamic.
func checkGraph(t *testing.T, path string, inputs []string, output string, shape ...int64) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := extractToTemp(ortLibBytes, ortLibFilename)
	if err != nil {
		t.Fatal(err)
	}
	if err := initORT(lib); err != nil {
		t.Fatal(err)
	}
	in, out, err := ort.GetInputOutputInfoWithONNXData(data)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, i := range in {
		names = append(names, i.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, inputs) {
		t.Errorf("inputs %v, want %v", names, inputs)
	}
	for _, o := range out {
		t.Logf("output %s %v", o.Name, o.Dimensions)
		if o.Name != output {
			continue
		}
		if len(o.Dimensions) != len(shape) {
			t.Fatalf("%s has shape %v, want %v", output, o.Dimensions, shape)
		}
		for i, d := range shape {
			if d > 0 && o.Dimensions[i] != d {
				t.Errorf("%s has shape %v, want %v", output, o.Dimensions, shape)
			}
		}
		return
	}
	t.Fatalf("no output named %s", output)
}

// checkSharedVocab: these models are tokenised with the bundled vocabulary, so
// the one published with them must be the same, line for line.
func checkSharedVocab(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return // `models pull` fetches none for these
	}
	if err != nil {
		t.Fatal(err)
	}
	lines := func(b []byte) string { return strings.ReplaceAll(string(b), "\r\n", "\n") }
	if lines(data) != lines(vocabBytes) {
		t.Errorf("%s differs from the bundled bert-base-uncased vocabulary", path)
	}
}

var (
	bertInputs  = []string{"attention_mask", "input_ids", "token_type_ids"}
	noTypeInput = []string{"attention_mask", "input_ids"}
)

func checkReranker(t *testing.T, id string) {
	t.Helper()
	dir := installedModel(t, id)
	checkGraph(t, filepath.Join(dir, id, "model.onnx"), bertInputs, "logits", -1, 1)
	checkSharedVocab(t, filepath.Join(dir, id, "vocab.txt"))

	r, err := NewReranker(id, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	scores, err := r.ScoreBatch(context.Background(), "how many calories are in an apple", []string{
		"A medium apple has about 95 calories.",
		"The treaty was signed after a long negotiation between the two governments.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 2 {
		t.Fatalf("%d scores for two pairs", len(scores))
	}
	if !(scores[0] > scores[1]) {
		t.Errorf("relevant passage scored %v, unrelated %v", scores[0], scores[1])
	}
}

func TestRerankerSpec_ms_marco_MiniLM_L_12_v2(t *testing.T) {
	checkReranker(t, "ms-marco-MiniLM-L-12-v2")
}

func TestRerankerSpec_ms_marco_TinyBERT_L_2_v2(t *testing.T) {
	checkReranker(t, "ms-marco-TinyBERT-L-2-v2")
}
