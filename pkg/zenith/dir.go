package zenith

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/files"
)

// DirReport says what AddDir did, counting files.
type DirReport struct {
	Added, Updated, Unchanged, Removed int
	// Failed holds the files that could not be indexed, as "path: reason".
	Failed []string
}

// dirStamp is the passage attribute AddDir recognises its own files by.
const dirStamp = "_filehash"

// skippedDirs are folders of dependencies and build output. Folders and files
// whose name starts with a dot are skipped too.
var skippedDirs = map[string]bool{"node_modules": true, "vendor": true, "__pycache__": true, "venv": true}

// AddDir adds every text file and PDF under dir with AddFile, each under its
// absolute path. Running it again adds what is new, replaces what changed and
// removes what was deleted. Hidden files and folders, dependency folders,
// symbolic links and images are skipped.
//
// FileAttrs applies to every file, FileMaxNew to the whole folder; FileID and
// FileSource are refused. A file that fails is listed in the report and does
// not stop the others; ErrIndexFull and a cancelled ctx do stop.
func (db *DB) AddDir(ctx context.Context, dir string, opts ...FileOption) (rep DirReport, err error) {
	if db == nil {
		return rep, errors.New("zenith: AddDir called on nil DB")
	}
	var o fileOptions
	for _, fn := range opts {
		fn(&o)
	}
	if o.id != "" || o.source != "" {
		return rep, fmt.Errorf("zenith: %w: FileID and FileSource name one file", ErrInvalidOption)
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return rep, fmt.Errorf("zenith: %w", err)
	}
	if info, err := os.Stat(root); err != nil {
		return rep, fmt.Errorf("zenith: %w", err)
	} else if !info.IsDir() {
		return rep, fmt.Errorf("zenith: %w: %s is not a folder", ErrInvalidOption, dir)
	}
	attrs, err := json.Marshal(o.attrs)
	if err != nil {
		return rep, fmt.Errorf("zenith: %w: %v", ErrInvalidAttrs, err)
	}

	left := -1 // passages that may still be added; -1 is no limit
	if o.maxNew != nil {
		left = *o.maxNew
	}
	// One look at what is stored, not one for each file: the passages of every
	// file under root, and the stamp of those AddDir added.
	under := strings.TrimSuffix(root, string(filepath.Separator)) + string(filepath.Separator)
	stored, stamps := map[string]int{}, map[string]string{}
	for _, id := range db.IDs(under) {
		a, err := db.GetAttrs(id)
		if err != nil {
			continue
		}
		source, _ := a["source"].(string)
		if source == "" {
			continue
		}
		stored[source]++
		if s, ok := a[dirStamp].(string); ok {
			stamps[source] = s
		}
	}

	seen := map[string]bool{}
	var unread []string // what could not be looked at is not deleted
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, werr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if werr != nil {
			rep.Failed = append(rep.Failed, path+": "+werr.Error())
			unread = append(unread, path)
			return nil
		}
		hidden := path != root && strings.HasPrefix(d.Name(), ".")
		if d.IsDir() {
			if hidden || (path != root && skippedDirs[d.Name()]) {
				return fs.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if hidden || !d.Type().IsRegular() || !files.Supports(ext) || files.IsImageExt(ext) {
			return nil
		}
		seen[path] = true
		stamp, err := stampOf(path, attrs)
		if err != nil {
			rep.Failed = append(rep.Failed, path+": "+err.Error())
			return nil
		}
		known := stored[path] > 0
		if known && stamps[path] == stamp {
			rep.Unchanged++
			return nil
		}
		add := append(slices.Clone(opts), func(f *fileOptions) {
			f.stamp, f.maxNew = stamp, nil
			if left >= 0 {
				f.maxNew = &left
			}
		})
		n, err := db.AddFile(ctx, path, add...)
		switch {
		case errors.Is(err, ErrIndexFull), errors.Is(err, ErrClosed), errors.Is(err, ErrReadOnly):
			return err
		case errors.Is(err, crawler.ErrNotIndexable): // holds no text
			// AddFile has removed the old version of a text file that is now
			// empty. A PDF or page that yielded nothing may just not have been
			// read, so its old version stays.
			if known && ext != ".pdf" && ext != ".html" && ext != ".htm" {
				rep.Removed++
			}
			return nil
		case err != nil:
			rep.Failed = append(rep.Failed, path+": "+err.Error())
			return nil
		}
		if left >= 0 {
			left = max(left-max(n-stored[path], 0), 0)
		}
		if known {
			rep.Updated++
		} else {
			rep.Added++
		}
		return nil
	})
	if err != nil {
		return rep, err
	}

	// Remove what an earlier run added and is no longer there.
	for source := range stamps {
		if seen[source] || slices.ContainsFunc(unread, func(u string) bool {
			return source == u || strings.HasPrefix(source, u+string(filepath.Separator))
		}) {
			continue
		}
		if _, err := db.RemoveFile(ctx, source); err != nil {
			return rep, err
		}
		rep.Removed++
	}
	return rep, nil
}

// stampOf identifies a file's content together with the attributes it is added with.
func stampOf(path string, attrs []byte) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	h.Write([]byte{0})
	h.Write(attrs)
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}
