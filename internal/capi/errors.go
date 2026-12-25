package capi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// ABIVersion changes only when an existing method's meaning changes
// incompatibly. Wrappers check it at load time so a stale library fails with a
// clear message instead of misbehaving.
const ABIVersion = 1

// Version is the library's release version, reported by the "version" method.
// bindings.yml stamps it; the default must match the packages' version.
var Version = "0.2.2"

var (
	errClosed   = errors.New("invalid or closed handle")
	errNotFound = errors.New("not found")
	errBadArg   = errors.New("invalid argument")
)

// codeOf maps an error to the stable code every language binding switches on.
func codeOf(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, errClosed), errors.Is(err, zenith.ErrClosed):
		return "closed"
	case errors.Is(err, errNotFound):
		return "not_found"
	case errors.Is(err, errBadArg), errors.Is(err, zenith.ErrInvalidID), errors.Is(err, zenith.ErrIDTooLong),
		errors.Is(err, zenith.ErrEmptyDocument), errors.Is(err, zenith.ErrInvalidOption), errors.Is(err, zenith.ErrInvalidAttrs),
		errors.Is(err, zenith.ErrInvalidFilter):
		return "invalid_argument"
	case errors.Is(err, zenith.ErrLocked):
		return "locked"
	case errors.Is(err, zenith.ErrSemanticUnavailable):
		return "semantic_unavailable"
	case errors.Is(err, zenith.ErrEmbedderMismatch):
		return "embedder_mismatch"
	case errors.Is(err, zenith.ErrIncompatibleVersion):
		return "incompatible_version"
	case errors.Is(err, zenith.ErrIndexFull):
		return "index_full"
	case errors.Is(err, zenith.ErrEmbedding):
		return "embedding"
	}
	return "internal"
}

func badArg(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errBadArg, fmt.Sprintf(format, a...))
}

// QuietLogs makes the library silent, because it runs inside the caller's
// process and must not write to their stderr unasked. level is "" (silent) or
// one of debug, info, warn, error (normally from the ZENITH_LOG variable).
func QuietLogs(level string) {
	var lv slog.Level
	switch strings.ToLower(level) {
	case "":
		slog.SetDefault(slog.New(slog.NewTextHandler(discard{}, &slog.HandlerOptions{Level: slog.Level(100)})))
		return
	case "debug":
		lv = slog.LevelDebug
	case "info":
		lv = slog.LevelInfo
	case "warn":
		lv = slog.LevelWarn
	default:
		lv = slog.LevelError
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lv})))
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
