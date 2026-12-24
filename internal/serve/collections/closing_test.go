package collections

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// A Create that is under way when CloseAll runs must not leave a database open.
func TestCreateRacingCloseAllLeavesNothingOpen(t *testing.T) {
	var m *Manager
	var closeNow atomic.Bool
	m, err := New(Config{Root: t.TempDir(), Now: func() time.Time {
		if closeNow.CompareAndSwap(true, false) {
			m.CloseAll() // lands between the folder being made and registered
		}
		return time.Now()
	}})
	if err != nil {
		t.Fatal(err)
	}
	closeNow.Store(true)
	if _, _, err := m.Create("c", CreateOptions{}); !errors.Is(err, ErrShuttingDown) {
		t.Errorf("Create = %v, want ErrShuttingDown", err)
	}
	for _, e := range m.entries {
		if e.db != nil {
			t.Error("a database was left open")
			e.db.Close()
		}
	}
}
