package capi

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ai/gpu"
)

// Call is the single entry point behind the C ABI. method names the
// operation, argsJSON is its arguments as one JSON object, and the reply is
// always {"ok":true,"result":...} or {"ok":false,"error":"..."}. It never
// panics: a panic inside the library becomes an error reply.
func Call(method, argsJSON string) (reply string) {
	defer func() {
		if r := recover(); r != nil {
			reply = errReply(fmt.Errorf("zenith: internal error: %v", r))
		}
	}()
	var a struct {
		Handle  int64           `json:"handle"`
		Path    string          `json:"path"`
		ID      string          `json:"id"`
		Text    string          `json:"text"`
		Query   string          `json:"query"`
		Options json.RawMessage `json:"options"`
		Attrs   json.RawMessage `json:"attrs"`
		Docs    []BatchDoc      `json:"docs"`
		Job     int64           `json:"job"`
		// See extraArgs.
		Prefix string   `json:"prefix"`
		IDs    []string `json:"ids"`
		Fields []string `json:"fields"`
		TopK   int      `json:"top_k"`
	}
	if err := decode(argsJSON, &a); err != nil {
		return errReply(err)
	}
	opts := string(a.Options)
	if opts == "null" {
		opts = ""
	}
	attrs := string(a.Attrs)
	if attrs == "null" {
		attrs = ""
	}

	if strings.HasPrefix(method, "job_") {
		return reply2(callJob(method, a.Job))
	}
	ctx, err := jobContext(a.Job)
	if err != nil {
		return errReply(err)
	}
	if strings.HasPrefix(method, "collection_") {
		return reply2(callCollection(ctx, method, opts))
	}

	if extraMethods[method] {
		return reply2(callExtra(ctx, method, argsJSON, opts))
	}
	if strings.HasPrefix(method, "ui_") {
		return reply2(callUI(method, opts))
	}

	switch method {
	case "gpu_setup":
		r, err := gpu.Setup(ctx, nil)
		return reply2(r, err)
	case "version":
		return reply2(map[string]any{"abi": ABIVersion, "version": Version}, nil)
	case "open":
		h, err := Open(a.Path, opts)
		return reply2(map[string]any{"handle": h}, err)
	case "close":
		return reply2(true, Close(a.Handle))
	case "add":
		return reply2(true, Add(a.Handle, a.ID, a.Text, attrs))
	case "add_many":
		n, err := addMany(ctx, a.Handle, a.Docs)
		return reply2(n, err)
	case "add_file":
		n, err := addFile(ctx, a.Handle, a.Path, a.ID, attrs, opts)
		return reply2(n, err)
	case "delete":
		return reply2(true, Delete(a.Handle, a.ID))
	case "get":
		s, err := Get(a.Handle, a.ID)
		return rawReply(s, err)
	case "count":
		n, err := Count(a.Handle)
		return reply2(n, err)
	case "semantic":
		b, err := Semantic(a.Handle)
		return reply2(b, err)
	case "search":
		s, err := Search(a.Handle, a.Query, opts)
		return rawReply(s, err)
	case "retrieve":
		s, err := Retrieve(a.Handle, a.Query, opts)
		return rawReply(s, err)
	}
	return errReply(badArg("unknown method %q", method))
}

func reply2(v any, err error) string {
	if err != nil {
		return errReply(err)
	}
	b, merr := json.Marshal(map[string]any{"ok": true, "result": v})
	if merr != nil {
		return errReply(merr)
	}
	return string(b)
}

func rawReply(result string, err error) string {
	if err != nil {
		return errReply(err)
	}
	return `{"ok":true,"result":` + result + `}`
}

func errReply(err error) string {
	b, _ := json.Marshal(map[string]any{"ok": false, "code": codeOf(err), "error": err.Error()})
	return string(b)
}
