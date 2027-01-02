package webui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/metruzanca/gothic"

	"github.com/shramanb113/ZENITH/internal/core/retrieval"
	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/serve/webui/app"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

var _ app.Procedures = (*Server)(nil)

// maxQuery bounds a question, in bytes.
const maxQuery = 2000

// weakBelow is the relevance under which no source is likely to hold the
// answer: below it zenith does not treat relevance as evidence either (see
// RetrieveOptions.FloorFrom).
const weakBelow = 0.3

// Search answers a question from a collection and measures the answer against
// the cited files.
func (s *Server) Search(ctx context.Context, args app.SearchArgs) (app.SearchResult, error) {
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return app.SearchResult{}, gothic.BadRequest("type a question")
	}
	if len(query) > maxQuery {
		return app.SearchResult{}, gothic.BadRequest(fmt.Sprintf("the question is longer than %d characters", maxQuery))
	}
	if !collections.ValidID(args.Collection) {
		return app.SearchResult{}, s.describe(collections.ErrInvalidID, args.Collection)
	}
	var (
		pc      zenith.PromptContext
		elapsed time.Duration
		full    int
		cited   = map[string]bool{}
	)
	err := s.cfg.Manager.With(ctx, args.Collection, func(db *zenith.DB) error {
		start := time.Now()
		var err error
		if pc, err = db.Retrieve(ctx, query, zenith.RetrieveOptions{}); err != nil {
			return err
		}
		elapsed = time.Since(start)
		for _, c := range pc.Citations {
			if cited[c.Source] {
				continue
			}
			cited[c.Source] = true
			whole, found, err := db.ReadRange(c.Source, zenith.ReadOptions{MaxTokens: math.MaxInt32})
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("the cited source %s is no longer indexed: search again", c.Source)
			}
			full += retrieval.ApproxTokens(whole.Text)
		}
		return nil
	})
	if err != nil {
		return app.SearchResult{}, s.describe(err, args.Collection)
	}

	res := app.SearchResult{
		Collection:   args.Collection,
		Query:        query,
		Passages:     []app.Passage{},
		AnswerTokens: thousands(pc.Tokens),
		FullTokens:   thousands(full),
		Small:        full <= pc.Tokens,
		Files:        plural(len(cited), "cited file"),
		Elapsed:      duration(elapsed),
	}
	mark := s.marker(query)
	// A key no other answer has, so the page draws new cards for a new answer.
	stamp := strconv.FormatInt(time.Now().UnixNano(), 36)
	best := 0.0
	for _, c := range pc.Citations {
		best = max(best, c.Relevance)
		percent := int(math.Round(min(max(c.Relevance, 0), 1) * 100))
		res.Passages = append(res.Passages, app.Passage{
			Key:      stamp + "-" + strconv.Itoa(c.N),
			N:        c.N,
			Source:   shortName(c.Source, c.Attrs),
			Path:     c.Source,
			Location: location(c.Attrs),
			Percent:  percent,
			Score:    strconv.FormatFloat(c.Relevance, 'f', 2, 64),
			Code:     isCode(c.Source),
			Segments: mark(c.Text),
		})
	}
	res.Weak = len(res.Passages) > 0 && best < weakBelow
	return res, nil
}

// Describe reports the collections and what one of them holds. A name that does
// not exist gives the first collection.
func (s *Server) Describe(ctx context.Context, args app.OverviewArgs) (app.Overview, error) {
	o, err := s.overview(ctx, args.Collection)
	if err != nil {
		return o, s.describe(err, o.Collection)
	}
	return o, nil
}

// tally is what a collection holds, and the document count it was taken at.
type tally struct {
	count  int
	files  int
	others int
}

func (s *Server) overview(ctx context.Context, want string) (app.Overview, error) {
	o := app.Overview{Collections: []string{}, Indexed: "0 files indexed", Empty: true}
	for _, info := range s.cfg.Manager.List() {
		o.Collections = append(o.Collections, info.ID)
		if info.ID == want || o.Collection == "" {
			o.Collection = info.ID
		}
	}
	if o.Collection == "" {
		return o, nil
	}
	var t tally
	err := s.cfg.Manager.With(ctx, o.Collection, func(db *zenith.DB) error {
		t = s.tally(o.Collection, db)
		return nil
	})
	if err != nil {
		o.Indexed, o.Empty = "", false
		return o, err
	}
	o.Empty = t.files+t.others == 0
	o.Indexed = plural(t.files, "file") + " indexed"
	if t.others > 0 {
		o.Indexed = plural(t.others, "document") + " indexed"
		if t.files > 0 {
			o.Indexed = plural(t.files, "file") + " and " + o.Indexed
		}
	}
	return o, nil
}

// tally counts the files and the other documents of db. A file is stored as
// passages that name it in "source", so they are counted once. The result is
// kept until the number of stored documents changes, or AddFolder drops it.
func (s *Server) tally(id string, db *zenith.DB) tally {
	count := db.Count()
	s.mu.Lock()
	t, ok := s.files[id]
	s.mu.Unlock()
	if ok && t.count == count {
		return t
	}
	t = tally{count: count}
	files := map[string]bool{}
	for _, doc := range db.IDs("") {
		attrs, err := db.GetAttrs(doc)
		if err != nil {
			continue
		}
		if source, _ := attrs["source"].(string); source != "" && strings.HasPrefix(doc, source) {
			files[source] = true
		} else {
			t.others++
		}
	}
	t.files = len(files)
	s.mu.Lock()
	s.files[id] = t
	s.mu.Unlock()
	return t
}

// AddFolder indexes a folder of this machine, as the MCP server's
// index_folder does.
func (s *Server) AddFolder(ctx context.Context, args app.AddArgs) (app.AddResult, error) {
	path := strings.Trim(strings.TrimSpace(args.Path), `"'`)
	if path == "" {
		return app.AddResult{}, gothic.BadRequest("give the path of a folder")
	}
	dir, err := filepath.Abs(path)
	if err != nil {
		return app.AddResult{}, gothic.BadRequest("that is not a folder path: " + path)
	}
	switch info, err := os.Stat(dir); {
	case errors.Is(err, fs.ErrNotExist):
		return app.AddResult{}, gothic.BadRequest("there is no folder " + dir)
	case err != nil:
		return app.AddResult{}, gothic.BadRequest("cannot read " + dir + ": " + err.Error())
	case !info.IsDir():
		return app.AddResult{}, gothic.BadRequest(dir + " is a file; give the folder it is in")
	}
	id := strings.TrimSpace(args.Collection)
	if id == "" {
		id = collectionName(dir)
	}
	if !collections.ValidID(id) {
		return app.AddResult{}, gothic.BadRequest("a collection name has lower-case letters, digits, - and _, up to 63")
	}
	_, _, createErr := s.cfg.Manager.Create(id, collections.CreateOptions{})
	if createErr != nil && !errors.Is(createErr, collections.ErrExists) {
		return app.AddResult{}, s.describe(createErr, id)
	}
	created := createErr == nil
	rep, err := s.cfg.Manager.AddDirSearchableFirst(ctx, id, dir)
	s.mu.Lock()
	delete(s.files, id) // an update can leave the document count as it was
	s.mu.Unlock()
	held := rep.Added + rep.Updated + rep.Unchanged
	// A collection made for a folder that gave nothing is not kept.
	if created && held == 0 {
		if derr := s.cfg.Manager.Delete(id); derr != nil {
			s.cfg.Log.Warn("ui: removing an empty collection", "collection", id, "error", derr)
		}
	}
	if err != nil {
		return app.AddResult{}, s.describe(err, id)
	}
	if held+rep.Removed == 0 {
		why := "no text files or PDFs found in " + dir
		if len(rep.Failed) > 0 {
			why = fmt.Sprintf("%s could not be indexed: %s", plural(len(rep.Failed), "file"), rep.Failed[0])
		}
		return app.AddResult{}, gothic.BadRequest(why)
	}
	o, err := s.overview(ctx, id)
	if err != nil {
		return app.AddResult{}, s.describe(err, id)
	}
	message := fmt.Sprintf("Indexed %s into %s.", plural(held, "file"), id)
	if rep.Removed > 0 {
		message += " Dropped " + plural(rep.Removed, "deleted file") + "."
	}
	if n := len(rep.Failed); n > 0 {
		message += " " + plural(n, "file") + " failed: " + rep.Failed[0]
	}
	return app.AddResult{Overview: o, Message: message}, nil
}

// describe turns an error about collection id into one the page can show. The
// dashboard's user owns the files, so the cause is shown, and logged.
func (s *Server) describe(err error, id string) error {
	switch {
	case errors.Is(err, collections.ErrNotFound):
		return gothic.Errorf(http.StatusNotFound, "not_found", "there is no collection %q", id)
	case errors.Is(err, collections.ErrInvalidID):
		return gothic.BadRequest(fmt.Sprintf("%q is not a collection name", id))
	}
	s.cfg.Log.Error("ui: request failed", "collection", id, "error", err)
	return &gothic.Error{Status: http.StatusInternalServerError, Code: "failed", Message: err.Error(), Err: err}
}
