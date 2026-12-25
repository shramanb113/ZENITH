package zenith

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/index"
)

var (
	ErrClosed              = errors.New("zenith: DB is closed")
	// ErrSemanticUnavailable is returned by Open when WithRequireSemantic was
	// given but no working embedding model is available (a build without CGo,
	// a model that failed to load, or WithBM25Only).
	ErrSemanticUnavailable = errors.New("zenith: semantic search required but no embedding model is available")
	ErrLocked              = errors.New("zenith: database is locked by another process or instance")
	ErrInvalidID           = errors.New("zenith: invalid document ID")
	ErrEmptyDocument       = errors.New("zenith: document text is empty")
	ErrIDTooLong           = errors.New("zenith: document ID exceeds maximum length (512 bytes)")
	// ErrReadOnly is returned by every write on a DB opened with WithReadOnly.
	ErrReadOnly            = errors.New("zenith: DB is open read-only")
	ErrInvalidOption       = errors.New("zenith: invalid option value")
	// ErrInvalidFilter is returned when a filter expression is malformed (an
	// unknown operator, a missing field, too deep or too large).
	ErrInvalidFilter       = index.ErrInvalidFilter
	ErrQueryTooLong        = index.ErrQueryTooLong
	ErrIndexFull           = errors.New("zenith: index has reached the configured memory limit")
	ErrIncompatibleVersion = errors.New("zenith: index file uses an older on-disk format — convert it with `zenith migrate <file>` (or zenith.Migrate), or delete it and re-index")
	// ErrEmbedding matches any failure of a remote embedding model (see
	// WithOllama and WithAPIEmbedder).
	// ErrCorrupt is returned by Open when the index files cannot be read. Nothing
	// is changed on disk. See WithRecoverFromLog.
	ErrCorrupt             = errors.New("zenith: the index is damaged — restore it from a backup, or open it with WithRecoverFromLog to set the files aside and keep only what the write-ahead log holds")
	ErrEmbedding           = embedding.ErrRemote
	ErrEmbedderMismatch    = errors.New("zenith: index file was written with a different embedder — use that embedder again, or re-index your documents into a new index")
)

// IsInvalidInput reports whether err means the caller sent something the
// library will never accept (a bad id, option, filter, attribute or an empty
// document), as opposed to a server-side failure. Servers use it to answer
// with a client error instead of an internal one.
func IsInvalidInput(err error) bool {
	for _, target := range []error{ErrInvalidID, ErrIDTooLong, ErrEmptyDocument, ErrInvalidAttrs, ErrInvalidOption, ErrInvalidFilter, ErrQueryTooLong} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// DefaultFacetTopK is how many values per field a facet request returns when
// the caller does not say.
const DefaultFacetTopK = 10

// ErrUnreadableFile means AddFile could not read the file's contents: it is
// corrupt, encrypted or not what its name says.
var ErrUnreadableFile = errors.New("zenith: unreadable file")

// prefixed adds the package's name to err, unless it already leads with it.
func prefixed(err error) error {
	if strings.HasPrefix(err.Error(), "zenith: ") {
		return err
	}
	return fmt.Errorf("zenith: %w", err)
}
