package reconcile

// Where file names ignore case (Windows, macOS), an earlier release made a
// file's id from the path as it was typed, so one folder typed in two cases was
// indexed twice. Ids are now spelled as the disk spells them; this is what
// finds and removes the leftovers.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

var caseless = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// under lists the ids of files below root, however the folders of the path are
// spelled where names ignore case.
func under(st Store, root string) []string {
	prefix := filepath.ToSlash(strings.TrimSuffix(root, string(filepath.Separator))) + "/"
	if !caseless {
		ids := st.IDs(root + string(filepath.Separator))
		if alt := filepath.ToSlash(root + string(filepath.Separator)); alt != root+string(filepath.Separator) {
			ids = append(ids, st.IDs(alt)...)
		}
		slices.Sort(ids)
		return slices.Compact(ids)
	}
	rootInfo, rootErr := os.Stat(root)
	same := map[string]bool{} // by the folder's spelling: is it root?
	var out []string
	for _, id := range st.IDs("") {
		if !hasPathPrefix(id, prefix) {
			continue
		}
		if filepath.ToSlash(id[:len(prefix)]) != prefix {
			dir := id[:len(prefix)-1]
			ok, seen := same[dir]
			if !seen {
				info, err := os.Stat(dir)
				ok = err == nil && rootErr == nil && os.SameFile(info, rootInfo)
				same[dir] = ok
			}
			if !ok {
				continue
			}
		}
		out = append(out, id)
	}
	return out
}

// hasPathPrefix reports whether id lies below prefix, which ends in "/".
func hasPathPrefix(id, prefix string) bool {
	if len(id) < len(prefix) {
		return false
	}
	head := filepath.ToSlash(id[:len(prefix)])
	if caseless {
		return strings.EqualFold(head, prefix)
	}
	return head == prefix
}

// Document reads what is stored under an id.
type Document func(id string) (attrs map[string]any, text string)

// Respelled removes the documents of a file under root that is also indexed as
// the disk spells its path: the same file, under an id that differs only in
// case. Nothing is removed unless the file stays searchable under its own
// spelling with every attribute the copy had, and a document that was not made
// from the file (an Add under a path-like id) stays. A document without any
// attribute is how earlier releases stored a text file: it goes when ownsPlain
// (the CLI's index, where they wrote it), and otherwise only when its text is
// the file's.
func Respelled(ctx context.Context, st Store, root string, read Document, ownsPlain bool) (Result, error) {
	var res Result
	if !caseless {
		return res, nil
	}
	root = filepath.Clean(root)
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	// The ids of each file, by how the file is spelled in them.
	files := map[string]map[string][]string{}
	for _, id := range under(st, root) {
		res.Checked++
		src, found := SourceOf(id, exists)
		if !found {
			continue
		}
		key := strings.ToLower(filepath.ToSlash(src))
		if files[key] == nil {
			files[key] = map[string][]string{}
		}
		files[key][src] = append(files[key][src], id)
	}
	var remove []string
	for _, spellings := range files {
		if len(spellings) < 2 {
			continue
		}
		var keep, keepAs string
		for src := range spellings {
			if want := crawler.TrueCase(filepath.FromSlash(src)); want == filepath.FromSlash(src) {
				keep, keepAs = src, want
			}
		}
		if keep == "" {
			continue
		}
		kept, err := os.Stat(keepAs)
		if err != nil {
			continue
		}
		have, _ := read(spellings[keep][0])
		for src, ids := range spellings {
			if src == keep {
				continue
			}
			if info, err := os.Stat(src); err != nil || !os.SameFile(info, kept) {
				continue // two files, in a folder where case matters
			}
			n := len(remove)
			for _, id := range ids {
				if copyOf(id, src, have, read, ownsPlain) {
					remove = append(remove, id)
				}
			}
			if len(remove) > n {
				res.GoneSources = append(res.GoneSources, src)
			}
		}
	}
	sort.Strings(res.GoneSources)
	if len(remove) == 0 {
		return res, nil
	}
	if err := st.RemoveBatch(ctx, remove); err != nil {
		return res, fmt.Errorf("reconcile: remove second copies of files: %w", err)
	}
	res.RemovedDocs = len(remove)
	return res, nil
}

// copyOf reports whether the document id, made from the file spelled src, can
// go: the kept spelling, whose attributes are have, says all it says.
func copyOf(id, src string, have map[string]any, read Document, ownsPlain bool) bool {
	attrs, text := read(id)
	if len(attrs) == 0 {
		if ownsPlain {
			return true
		}
		data, err := os.ReadFile(src)
		return err == nil && strings.TrimSpace(strings.ToValidUTF8(string(data), "")) == strings.TrimSpace(text)
	}
	source, _ := attrs["source"].(string)
	if !strings.EqualFold(filepath.ToSlash(source), filepath.ToSlash(src)) {
		return false
	}
	for k, v := range attrs {
		if k == "source" || k == "page" || strings.HasPrefix(k, "_") {
			continue
		}
		if !reflect.DeepEqual(v, have[k]) {
			return false
		}
	}
	return true
}
