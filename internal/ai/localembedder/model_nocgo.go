//go:build !cgo

package localembedder

import "errors"

// errNoCGo is returned when New() is called in a binary built without CGo.
// Rebuild with CGO_ENABLED=1 and MinGW-w64 (Windows) or gcc (Linux/macOS).
var errNoCGo = errors.New("localembedder: CGo required — rebuild with CGO_ENABLED=1 and a C compiler")

type onnxModel struct{ slots chan struct{} }

// noSession stands in for the ONNX session type EmbedBatch passes to run.
type noSession struct{}

// batchSession fails as infer does: there is no model without CGo.
func (m *onnxModel) batchSession() (*noSession, error) {
	_, err := m.infer(nil, nil, nil, 0, 0, 0)
	return nil, err
}

func (m *onnxModel) run(_ *noSession, ids, mask, typeIDs []int64, n, seqLen, hidden int) ([]float32, error) {
	return m.infer(ids, mask, typeIDs, n, seqLen, hidden)
}

func newOnnxModel(_ []byte, _ string, _ bool, _ string) (*onnxModel, error) {
	return nil, errNoCGo
}

func (m *onnxModel) infer(_ []int64, _ []int64, _ []int64, _, _, _ int) ([]float32, error) {
	return nil, errNoCGo
}

func (m *onnxModel) close() {}

func initORT(string) error { return nil } // no runtime without CGo; no GPU either
