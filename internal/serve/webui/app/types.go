// Package app is the dashboard's browser side: the model, messages and view
// that Gothic compiles to JavaScript (view_gothic.js) and also renders on the
// server. Everything that needs Go's libraries is done by package webui, which
// implements Procedures and sends finished strings.
//
// After changing model.go, view.go or types.go, regenerate and commit the
// generated files:
//
//	go generate ./internal/serve/webui/...
package app

import (
	"context"

	"github.com/metruzanca/gothic"
)

//go:generate go run github.com/metruzanca/gothic/cmd/gothic@v0.6.0 generate .

// Procedures are the server calls the page makes.
type Procedures interface {
	gothic.RPCService
	Search(ctx context.Context, args SearchArgs) (SearchResult, error)
	Describe(ctx context.Context, args OverviewArgs) (Overview, error)
	AddFolder(ctx context.Context, args AddArgs) (AddResult, error)
}

// SearchArgs asks a question of a collection.
type SearchArgs struct {
	Collection string
	Query      string
}

// Segment is a run of passage text; Hit marks a query word.
type Segment struct {
	Text string
	Hit  bool
}

// Passage is one numbered card.
type Passage struct {
	Key      string
	N        int
	Source   string // short name shown
	Path     string // full source, shown on hover
	Location string // "lines 3-9" or "page 2"
	Percent  int    // relevance, 0 to 100
	Score    string // relevance as shown, "0.82"
	Code     bool
	Segments []Segment
}

// SearchResult is one answer with the numbers the program measured for it.
type SearchResult struct {
	Collection   string
	Query        string
	Passages     []Passage
	AnswerTokens string // size of the assembled answer
	FullTokens   string // size of the cited files in full
	Files        string // "2 cited files"
	Elapsed      string // search time
	Weak         bool   // no passage is likely to hold the answer
	Small        bool   // the cited files are no larger than the answer
}

// OverviewArgs names the collection to describe.
type OverviewArgs struct {
	Collection string
}

// Overview is what is stored.
type Overview struct {
	Collections []string
	Collection  string
	Indexed     string // "3 files indexed"
	Empty       bool   // the collection holds nothing
}

// AddArgs indexes a folder of this machine into a collection.
type AddArgs struct {
	Path       string
	Collection string
}

// AddResult reports an indexed folder.
type AddResult struct {
	Overview Overview
	Message  string
}
