package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// insideAllowed returns the real path of a folder under one of allowed, or an
// error. A link below an allowed folder is refused wherever it leads.
func insideAllowed(path string, allowed []string) (string, error) {
	refused := fmt.Errorf("%s is not inside a folder this server may read (%s)", path, strings.Join(allowed, ", "))
	real, err := resolve(path)
	if err != nil {
		// A folder that would be allowed and is not there is said to be missing;
		// outside the allowed folders nothing is said about what exists.
		if abs, aerr := filepath.Abs(path); aerr == nil && errors.Is(err, fs.ErrNotExist) {
			for _, a := range allowed {
				root, rerr := filepath.Abs(a)
				if rel, e := filepath.Rel(root, abs); rerr == nil && e == nil && filepath.IsLocal(rel) {
					return "", fmt.Errorf("%s does not exist", path)
				}
			}
		}
		return "", refused
	}
	for _, a := range allowed {
		root, err := resolve(a)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(root, real)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		// EvalSymlinks leaves some links in place (Windows junctions), so
		// every step below root must be a plain folder.
		at := root
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			if part == "." {
				continue
			}
			// index_folder skips hidden content; naming it does not change that.
			if strings.HasPrefix(part, ".") {
				return "", refused
			}
			at = filepath.Join(at, part)
			info, err := os.Lstat(at)
			if err != nil || !info.Mode().IsDir() {
				return "", refused
			}
		}
		return real, nil
	}
	return "", refused
}

func resolve(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

var indexFolderTool = toolDef{
	Name: "index_folder",
	Description: "Index every text file and PDF in a folder into a collection, so search_collection and retrieve can " +
		"answer from them with file and line. Run it again to pick up changes: new and changed files are indexed " +
		"and deleted ones dropped. Hidden files, dependency folders and links are skipped.",
	InputSchema: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"collection": map[string]any{"type": "string", "description": "Collection ID (created automatically if it doesn't exist)."},
			"path":       map[string]any{"type": "string", "description": "Folder to index. It must be inside a folder the server was allowed to read."},
		},
		"required":             []string{"collection", "path"},
		"additionalProperties": false,
	},
}

func handleIndexFolder(mgr *collections.Manager, allowed []string) toolHandler {
	return func(ctx context.Context, args json.RawMessage) (string, bool) {
		var req struct {
			Collection string `json:"collection"`
			Path       string `json:"path"`
		}
		if err := decodeArgs(args, &req); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if req.Collection == "" || req.Path == "" {
			return "both \"collection\" and \"path\" are required", true
		}
		dir, err := insideAllowed(req.Path, allowed)
		if err != nil {
			return err.Error(), true
		}
		_, _, cerr := mgr.Create(req.Collection, collections.CreateOptions{})
		if cerr != nil && !errors.Is(cerr, collections.ErrExists) {
			return describeErr(cerr), true
		}
		rep, err := mgr.AddDirSearchableFirst(ctx, req.Collection, dir)
		if err != nil {
			if cerr == nil {
				dropIfEmpty(mgr, req.Collection)
			}
			return describeErr(err), true
		}
		said := fmt.Sprintf("indexed %s into %q: %d added, %d updated, %d unchanged, %d removed",
			dir, req.Collection, rep.Added, rep.Updated, rep.Unchanged, rep.Removed)
		if rep.Added+rep.Updated > 0 {
			said += "\nsearchable now; sentence vectors are still being added in the background, which sharpens retrieve"
		}
		if n := len(rep.Failed); n > 0 {
			said += fmt.Sprintf("\n%d file(s) failed:\n%s", n, strings.Join(rep.Failed[:min(n, 10)], "\n"))
		}
		return said, false
	}
}

var readDocumentTool = toolDef{
	Name: "read_document",
	Description: "Read part of an indexed file or document by line numbers (or one page of a PDF), for example the " +
		"lines around a passage that retrieve cited. It reads what was indexed.",
	InputSchema: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"collection": map[string]any{"type": "string", "description": "Collection ID."},
			"id":         map[string]any{"type": "string", "description": "Document ID, or the file path as shown in a source."},
			"start_line": map[string]any{"type": "integer", "description": "First line, from 1 (default 1)."},
			"end_line":   map[string]any{"type": "integer", "description": "Last line (default: the end)."},
			"page":       map[string]any{"type": "integer", "description": "PDF page to read; lines then count within it."},
			"max_tokens": map[string]any{"type": "integer", "description": "Upper bound on the returned text (default 2000)."},
		},
		"required":             []string{"collection", "id"},
		"additionalProperties": false,
	},
}

func handleReadDocument(mgr *collections.Manager) toolHandler {
	return func(ctx context.Context, args json.RawMessage) (string, bool) {
		var req struct {
			Collection string `json:"collection"`
			ID         string `json:"id"`
			StartLine  int    `json:"start_line"`
			EndLine    int    `json:"end_line"`
			Page       int    `json:"page"`
			MaxTokens  int    `json:"max_tokens"`
		}
		if err := decodeArgs(args, &req); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if req.Collection == "" || req.ID == "" {
			return "both \"collection\" and \"id\" are required", true
		}
		var span zenith.Span
		var found bool
		err := mgr.With(ctx, req.Collection, func(db *zenith.DB) error {
			o := zenith.ReadOptions{StartLine: req.StartLine, EndLine: req.EndLine, Page: req.Page, MaxTokens: req.MaxTokens}
			var err error
			req.ID, span, found, err = readCited(db, req.ID, o)
			return err
		})
		if err != nil {
			return describeErr(err), true
		}
		if !found {
			return "document not found", true
		}
		if span.Text == "" {
			return "nothing there: the document ends earlier", false
		}
		head := fmt.Sprintf("%s, lines %d-%d", req.ID, span.StartLine, span.EndLine)
		if span.Page > 0 {
			head = fmt.Sprintf("%s, page %d, lines %d-%d", req.ID, span.Page, span.StartLine, span.EndLine)
		}
		if span.Truncated {
			head += fmt.Sprintf(" (cut to fit max_tokens; continue at line %d)", span.EndLine+1)
		}
		return head + ":\n" + span.Text, false
	}
}

// citedLines is the "path:42-47" form sources are cited in.
var citedLines = regexp.MustCompile(`^(.+):(\d+)-(\d+)$`)

// readCited reads id, which may also be written with forward slashes or as a
// citation with its lines. An id stored under exactly that name wins, and so do
// lines given in o. It returns the id that was read.
func readCited(db *zenith.DB, id string, o zenith.ReadOptions) (string, zenith.Span, bool, error) {
	read := func(id string, o zenith.ReadOptions) (string, zenith.Span, bool, error) {
		span, found, err := db.ReadRange(id, o)
		// filepath.FromSlash changes nothing outside Windows.
		if native := filepath.FromSlash(id); err == nil && !found && native != id {
			if span, found, err = db.ReadRange(native, o); found {
				id = native
			}
		}
		return id, span, found, err
	}
	at, span, found, err := read(id, o)
	m := citedLines.FindStringSubmatch(id)
	if err != nil || found || m == nil {
		return at, span, found, err
	}
	if o.StartLine == 0 && o.EndLine == 0 {
		o.StartLine, _ = strconv.Atoi(m[2])
		o.EndLine, _ = strconv.Atoi(m[3])
	}
	return read(m[1], o)
}
