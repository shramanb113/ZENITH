package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Indexing an address runs git or a cloud's program with this user's sign-in,
// so a model gets the tool only when the person started the server with
// --allow-remote.
var indexAddressTool = toolDef{
	Name: "index_address",
	Description: "Index a git repository (https://, ssh:// or user@host:path) or a bucket folder (s3://, gs://, Azure " +
		"blob storage) into a collection. Run it again to pick up changes. Only index an address the user gave you.",
	InputSchema: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"collection": map[string]any{"type": "string", "description": "Collection ID (created automatically if it doesn't exist)."},
			"address":    map[string]any{"type": "string", "description": "The repository or bucket address."},
			"ref":        map[string]any{"type": "string", "description": "Git branch or tag (default: the repository's default branch)."},
		},
		"required":             []string{"collection", "address"},
		"additionalProperties": false,
	},
}

func handleIndexAddress(mgr *collections.Manager) toolHandler {
	return func(ctx context.Context, args json.RawMessage) (string, bool) {
		var req struct {
			Collection string `json:"collection"`
			Address    string `json:"address"`
			Ref        string `json:"ref"`
		}
		if err := decodeArgs(args, &req); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if req.Collection == "" || req.Address == "" {
			return "both \"collection\" and \"address\" are required", true
		}
		if !zenith.IsURL(req.Address) {
			return "not a git or bucket address; index_folder reads folders", true
		}
		// A local repository would be read past --allow-dir.
		if strings.HasPrefix(strings.ToLower(req.Address), "file:") {
			return "file: addresses are not accepted; index_folder reads folders", true
		}
		_, _, cerr := mgr.Create(req.Collection, collections.CreateOptions{})
		if cerr != nil && !errors.Is(cerr, collections.ErrExists) {
			return describeErr(cerr), true
		}
		rep, err := mgr.AddURL(ctx, req.Collection, req.Address, req.Ref)
		if err != nil {
			if cerr == nil {
				dropIfEmpty(mgr, req.Collection)
			}
			return describeErr(err), true
		}
		said := fmt.Sprintf("indexed into %q: %d added, %d updated, %d unchanged, %d removed",
			req.Collection, rep.Added, rep.Updated, rep.Unchanged, rep.Removed)
		if n := len(rep.Failed); n > 0 {
			said += fmt.Sprintf("\n%d file(s) failed:\n%s", n, strings.Join(rep.Failed[:min(n, 10)], "\n"))
		}
		return said, false
	}
}

var listDocumentsTool = toolDef{
	Name:        "list_documents",
	Description: "List the ids of what a collection holds: documents, and the passages of indexed files (path#passage).",
	InputSchema: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"collection": map[string]any{"type": "string", "description": "Collection ID."},
			"prefix":     map[string]any{"type": "string", "description": "Only ids that start with this."},
			"limit":      map[string]any{"type": "integer", "description": "Most ids to return (default 200)."},
		},
		"required":             []string{"collection"},
		"additionalProperties": false,
	},
}

func handleListDocuments(mgr *collections.Manager) toolHandler {
	return func(ctx context.Context, args json.RawMessage) (string, bool) {
		var req struct {
			Collection string `json:"collection"`
			Prefix     string `json:"prefix"`
			Limit      int    `json:"limit"`
		}
		if err := decodeArgs(args, &req); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if req.Collection == "" {
			return "\"collection\" is required", true
		}
		if req.Limit <= 0 {
			req.Limit = 200
		}
		var ids []string
		if err := mgr.With(ctx, req.Collection, func(db *zenith.DB) error {
			ids = db.IDs(req.Prefix)
			return nil
		}); err != nil {
			return describeErr(err), true
		}
		if len(ids) == 0 {
			return "No documents.", false
		}
		said := fmt.Sprintf("%d id(s)", len(ids))
		if len(ids) > req.Limit {
			said += fmt.Sprintf(", the first %d", req.Limit)
			ids = ids[:req.Limit]
		}
		return said + ":\n" + strings.Join(ids, "\n"), false
	}
}
