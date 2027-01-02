package collections

import (
	"errors"
	"testing"
)

func TestCreateExistingAtTheLimit(t *testing.T) {
	m, err := New(Config{Root: t.TempDir(), MaxCollections: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer m.CloseAll()
	if _, _, err := m.Create("one", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Create("one", CreateOptions{}); !errors.Is(err, ErrExists) {
		t.Fatalf("an existing collection at the limit: %v", err)
	}
	if _, _, err := m.Create("two", CreateOptions{}); !errors.Is(err, ErrTooManyCollections) {
		t.Fatalf("a new one: %v", err)
	}
}
