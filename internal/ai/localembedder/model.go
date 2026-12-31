//go:build cgo

package localembedder

import (
	"fmt"
	"runtime"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

var ortMu sync.Mutex

// initORT loads the runtime once per process. A failed load is not remembered,
// so another library can be tried (see the GPU fallback in NewEmbedder).
func initORT(libPath string) error {
	ortMu.Lock()
	defer ortMu.Unlock()
	if ort.IsInitialized() {
		return nil
	}
	ort.SetSharedLibraryPath(libPath)
	return ort.InitializeEnvironment()
}

type onnxModel struct {
	session    *ort.DynamicAdvancedSession
	hasTypeIDs bool
	mu         sync.Mutex // one run at a time on session, which uses every core

	// Batches run on a second session with one thread per run, several runs at
	// once. It is made on first use, so a process that only searches never
	// pays for it. slots bounds the runs across every caller.
	batchOnce sync.Once
	batch     *ort.DynamicAdvancedSession
	batchErr  error
	slots     chan struct{}
	newBatch  func() (*ort.DynamicAdvancedSession, error)
}

// batchWorkers is how many texts are embedded at once: one per physical core on
// a machine with two threads a core. Measured on 6 cores, 6, 8 and 12 workers
// were within 3% of each other.
func batchWorkers() int { return max(1, runtime.NumCPU()/2) }

func (m *onnxModel) batchSession() (*ort.DynamicAdvancedSession, error) {
	m.batchOnce.Do(func() { m.batch, m.batchErr = m.newBatch() })
	return m.batch, m.batchErr
}

// oneThread keeps a run on the thread that calls it.
func oneThread() (*ort.SessionOptions, error) {
	o, err := ort.NewSessionOptions()
	if err != nil {
		return nil, err
	}
	if err := o.SetIntraOpNumThreads(1); err != nil {
		_ = o.Destroy()
		return nil, err
	}
	return o, nil
}

// newOnnxModel loads the ONNX model from bytes and initialises an inference
// session. libPath must point to the extracted onnxruntime shared library on
// disk. typeIDs must match the graph's real input signature — DistilBERT-
// family models have no token_type_ids input at all (see Spec.NoTokenTypeIDs)
// and onnxruntime refuses the run ("Invalid input name") if one is offered.
// output names the per-token output ("" for last_hidden_state).
func newOnnxModel(modelBytes []byte, libPath string, typeIDs bool, output string) (*onnxModel, error) {
	if err := initORT(libPath); err != nil {
		return nil, fmt.Errorf("ort init: %w", err)
	}
	inputs := []string{"input_ids", "attention_mask"}
	if typeIDs {
		inputs = append(inputs, "token_type_ids")
	}
	if output == "" {
		output = "last_hidden_state"
	}
	open := func(o *ort.SessionOptions) (*ort.DynamicAdvancedSession, error) {
		s, err := ort.NewDynamicAdvancedSessionWithONNXData(modelBytes, inputs, []string{output}, o)
		if err != nil {
			return nil, fmt.Errorf("ort session: %w", err)
		}
		return s, nil
	}
	session, err := open(nil)
	if err != nil {
		return nil, err
	}
	return &onnxModel{
		session:    session,
		hasTypeIDs: typeIDs,
		slots:      make(chan struct{}, batchWorkers()),
		newBatch: func() (*ort.DynamicAdvancedSession, error) {
			o, err := oneThread()
			if err != nil {
				return nil, fmt.Errorf("ort session options: %w", err)
			}
			defer o.Destroy()
			return open(o)
		},
	}, nil
}

// infer runs a forward pass and returns the raw per-token output as a flat
// []float32 of shape [batchSize * seqLen * hiddenSize].
func (m *onnxModel) infer(inputIDs, attnMask, typeIDs []int64, batchSize, seqLen, hiddenSize int) ([]float32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.run(m.session, inputIDs, attnMask, typeIDs, batchSize, seqLen, hiddenSize)
}

func (m *onnxModel) run(session *ort.DynamicAdvancedSession, inputIDs, attnMask, typeIDs []int64, batchSize, seqLen, hiddenSize int) ([]float32, error) {
	shape2D := ort.NewShape(int64(batchSize), int64(seqLen))

	idTensor, err := ort.NewTensor(shape2D, inputIDs)
	if err != nil {
		return nil, fmt.Errorf("ort input_ids tensor: %w", err)
	}
	defer idTensor.Destroy()

	maskTensor, err := ort.NewTensor(shape2D, attnMask)
	if err != nil {
		return nil, fmt.Errorf("ort attention_mask tensor: %w", err)
	}
	defer maskTensor.Destroy()

	inputs := make([]ort.Value, 0, 3) // cap 3: avoids a realloc when token_type_ids is appended below
	inputs = append(inputs, idTensor, maskTensor)
	if m.hasTypeIDs {
		typeTensor, err := ort.NewTensor(shape2D, typeIDs)
		if err != nil {
			return nil, fmt.Errorf("ort token_type_ids tensor: %w", err)
		}
		defer typeTensor.Destroy()
		inputs = append(inputs, typeTensor)
	}

	outData := make([]float32, batchSize*seqLen*hiddenSize)
	outShape := ort.NewShape(int64(batchSize), int64(seqLen), int64(hiddenSize))
	outTensor, err := ort.NewTensor(outShape, outData)
	if err != nil {
		return nil, fmt.Errorf("ort output tensor: %w", err)
	}
	defer outTensor.Destroy()

	if err := session.Run(
		inputs,
		[]ort.Value{outTensor},
	); err != nil {
		return nil, fmt.Errorf("ort run: %w", err)
	}

	result := make([]float32, len(outTensor.GetData()))
	copy(result, outTensor.GetData())
	return result, nil
}

func (m *onnxModel) close() {
	_ = m.session.Destroy()
	if m.batch != nil {
		_ = m.batch.Destroy()
	}
}
