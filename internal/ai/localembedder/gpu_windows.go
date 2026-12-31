//go:build cgo && windows

package localembedder

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	ort "github.com/yalue/onnxruntime_go"

	"github.com/shramanb113/ZENITH/internal/ai/gpu"
)

// GPU indexing is opt-in: it is on once the files of package gpu are in
// gpu.DefaultDir (`zenith gpu setup`), or in the folder ZENITH_GPU_DIR names;
// ZENITH_GPU_DIR=off keeps the CPU. ZENITH_GPU_DEVICE picks the adapter; left
// out, the one with the most memory of its own. Queries and single texts stay
// on the CPU.
const (
	gpuBatch   = 64
	gpuPadding = 128
)

func gpuDir(spec Spec) string {
	dir := os.Getenv("ZENITH_GPU_DIR")
	if dir == "off" || spec.ID != gpuModelID {
		return ""
	}
	if dir == "" {
		if dir = gpu.DefaultDir(); !gpu.Ready(dir) {
			return ""
		}
	}
	for _, f := range []string{"onnxruntime.dll", "DirectML.dll", "model_fp16.onnx"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			fmt.Fprintf(os.Stderr, "zenith: GPU off, using the CPU: %s is not in ZENITH_GPU_DIR\n", f)
			return ""
		}
	}
	// Loaded by full path first, or Windows hands onnxruntime the older copy in System32.
	if _, err := syscall.LoadDLL(filepath.Join(dir, "DirectML.dll")); err != nil {
		fmt.Fprintf(os.Stderr, "zenith: GPU off, using the CPU: %v\n", err)
		return ""
	}
	return dir
}

func (e *Embedder) attachGPU(dir string) error {
	model, err := os.ReadFile(filepath.Join(dir, "model_fp16.onnx"))
	if err != nil {
		return err
	}
	best, _ := gpu.Best(gpu.Adapters())
	device := best.Index
	if v := os.Getenv("ZENITH_GPU_DEVICE"); v != "" {
		if device, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("ZENITH_GPU_DEVICE %q is not a number", v)
		}
	}
	o, err := ort.NewSessionOptions()
	if err != nil {
		return err
	}
	defer o.Destroy()
	for _, err := range []error{o.SetMemPattern(false), o.SetExecutionMode(ort.ExecutionModeSequential), o.AppendExecutionProviderDirectML(device)} {
		if err != nil {
			return err
		}
	}
	session, err := ort.NewDynamicAdvancedSessionWithONNXData(model,
		[]string{"input_ids", "attention_mask", "token_type_ids"}, []string{"last_hidden_state"}, o)
	if err != nil {
		return err
	}
	e.gpu = newBatcher(gpuBatch, func(texts []string) ([][]float32, error) { return e.runGPU(session, texts) })
	return nil
}

// runGPU embeds one batch. Its shape is rounded up to a few sizes, because
// DirectML prepares the graph again for every new one.
func (e *Embedder) runGPU(session *ort.DynamicAdvancedSession, texts []string) ([][]float32, error) {
	ids := make([][]int64, len(texts))
	longest := 1
	for i, t := range texts {
		ids[i] = e.tok.encodeIDs(t, e.window)
		longest = max(longest, len(ids[i]))
	}
	seq := min((longest+gpuPadding-1)/gpuPadding*gpuPadding, e.window)
	in, mask, types := make([]int64, gpuBatch*seq), make([]int64, gpuBatch*seq), make([]int64, gpuBatch*seq)
	for row := range ids {
		copy(in[row*seq:], ids[row])
		for k := range ids[row] {
			mask[row*seq+k] = 1
		}
	}
	hidden := e.hiddenDims()
	h, err := e.model.run(session, in, mask, types, gpuBatch, seq, hidden)
	if err != nil {
		return nil, err
	}
	out := make([][]float32, len(texts))
	for row := range texts {
		out[row] = e.pool(h[row*seq*hidden:(row+1)*seq*hidden], mask[row*seq:(row+1)*seq], seq)
	}
	return out, nil
}
