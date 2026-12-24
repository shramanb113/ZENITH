package reconcile

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type docStore map[string]map[string]any

func (d docStore) IDs(prefix string) (out []string) {
	for id := range d {
		if strings.HasPrefix(id, prefix) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func (d docStore) RemoveBatch(_ context.Context, ids []string) error {
	for _, id := range ids {
		delete(d, id)
	}
	return nil
}

func (d docStore) read(id string) (map[string]any, string) {
	if d[id] == nil {
		return nil, "plain text of the file"
	}
	return d[id], ""
}

func TestRespelled(t *testing.T) {
	if !caseless {
		t.Skip("names are case-sensitive here")
	}
	root := filepath.Join(t.TempDir(), "Notes")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	file := func(name, text string) string {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b, c, d := file("a.txt", "x"), file("b.txt", "x"), file("c.txt", "edited"), file("d.txt", "x")
	low := func(p string) string { return filepath.Join(strings.ToLower(filepath.Dir(p)), filepath.Base(p)) }
	of := func(id string, kv ...any) map[string]any {
		m := map[string]any{"source": id}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	newStore := func() docStore {
		return docStore{
			a + "#c0": of(a), low(a) + "#c0": of(low(a)), // a second copy
			b + "#c0": of(b), low(b) + "#c0": of(low(b), "team", "x"), // added with a tag of its own
			c: of(c), low(c): nil, // as an earlier release stored a text file, since edited
			low(d) + "#c0": of(low(d)), // the only copy
		}
	}
	for _, tc := range []struct {
		ownsPlain bool
		gone      []string
	}{
		{true, []string{low(a) + "#c0", low(c)}},
		{false, []string{low(a) + "#c0"}},
	} {
		st := newStore()
		want := slices.DeleteFunc(st.IDs(""), func(id string) bool { return slices.Contains(tc.gone, id) })
		if _, err := Respelled(context.Background(), st, root, st.read, tc.ownsPlain); err != nil {
			t.Fatal(err)
		}
		if got := st.IDs(""); !slices.Equal(got, want) {
			t.Errorf("ownsPlain=%v: left %v, want %v", tc.ownsPlain, got, want)
		}
	}
}

// A hidden file indexed by an earlier release under another spelling of the
// folder goes like any other.
func TestSweepRemovesHiddenFilesUnderAnotherSpelling(t *testing.T) {
	if !caseless {
		t.Skip("names are case-sensitive here")
	}
	root := filepath.Join(t.TempDir(), "Notes")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env.txt", "keep.md"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(filepath.Dir(root), "notes")
	st := docStore{filepath.Join(other, ".env.txt"): nil, filepath.Join(other, "keep.md"): nil}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	if _, err := Sweep(context.Background(), st, root, exists); err != nil {
		t.Fatal(err)
	}
	if got, want := st.IDs(""), []string{filepath.Join(other, "keep.md")}; !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
}
