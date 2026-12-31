package crawler

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type peakIndexer struct {
	mu         sync.Mutex
	live, peak int
}

func (p *peakIndexer) run() {
	p.mu.Lock()
	p.live++
	p.peak = max(p.peak, p.live)
	p.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	p.mu.Lock()
	p.live--
	p.mu.Unlock()
}

func (p *peakIndexer) Add(context.Context, string, string) error { p.run(); return nil }
func (p *peakIndexer) Remove(context.Context, string) error      { return nil }
func (p *peakIndexer) Index(context.Context, string, string) (int, error) {
	p.run()
	return 1, nil
}

// A remote model is fed by sharing requests between files, which needs many
// files at once; reading PDFs and images stays as narrow as before.
func TestSetWorkers(t *testing.T) {
	dir := t.TempDir()
	for i := range 40 {
		for _, ext := range []string{".txt", ".pdf"} {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d%s", i, ext)), []byte("words here"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	text, pdf := &peakIndexer{}, &peakIndexer{}
	w, err := NewWatcher(text)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.RegisterFileIndexer(".pdf", pdf)
	w.SetWorkers(16)
	if err := w.IndexDir(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if text.peak <= indexWorkers {
		t.Errorf("text files in flight = %d, want more than %d", text.peak, indexWorkers)
	}
	if pdf.peak > indexWorkers {
		t.Errorf("PDFs in flight = %d, want at most %d", pdf.peak, indexWorkers)
	}
}
