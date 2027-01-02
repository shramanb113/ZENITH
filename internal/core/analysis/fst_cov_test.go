package analysis

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFSTFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "terms.fst")
	d := &FSTDictionary{}
	if err := d.BuildToFile([]string{"beta", "alpha", "alpine", "alpha"}, path); err != nil {
		t.Fatal(err)
	}
	// Rebuilding replaces the file that is already there.
	if err := d.BuildToFile([]string{"alpha", "alpine", "beta", "gamma"}, path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Error("temporary file left behind")
	}

	other := &FSTDictionary{}
	if other.Size() != 0 || other.Contains("alpha") {
		t.Error("an unbuilt dictionary holds nothing")
	}
	if err := other.OpenFromFile(path); err != nil {
		t.Fatal(err)
	}
	if other.Size() != 4 || !other.IsBuilt() || !other.Contains("gamma") || other.Contains("alp") {
		t.Errorf("size %d", other.Size())
	}
	got, err := other.PrefixSearch("alp", 0)
	if err != nil || !slices.Equal(got, []string{"alpha", "alpine"}) {
		t.Errorf("prefix = %v, %v", got, err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if other.IsBuilt() || other.Contains("alpha") || other.Size() != 0 {
		t.Error("still answering after Close")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFSTFileErrorsKeepTheOldDictionary(t *testing.T) {
	dir := t.TempDir()
	d := &FSTDictionary{}
	if err := d.BuildToFile([]string{"kept"}, filepath.Join(dir, "a.fst")); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.BuildToFile([]string{"new"}, filepath.Join(dir, "no", "such", "dir.fst")) == nil {
		t.Error("built into a missing directory")
	}
	if d.OpenFromFile(filepath.Join(dir, "missing.fst")) == nil {
		t.Error("opened a missing file")
	}
	bad := filepath.Join(dir, "bad.fst")
	os.WriteFile(bad, []byte("junk"), 0o600)
	if d.OpenFromFile(bad) == nil {
		t.Error("opened junk")
	}
	if !d.Contains("kept") {
		t.Error("a failed load dropped the dictionary")
	}
}
