package localembedder

import "github.com/shramanb113/ZENITH/internal/ai/modelspec"

// The model registry lives in internal/ai/modelspec so tooling can read it without
// compiling this package (whose go:embed needs the model files to exist). These
// aliases keep the names callers already use.
type (
	Spec    = modelspec.Spec
	Pooling = modelspec.Pooling
)

const (
	PoolCLS = modelspec.PoolCLS
)

// Models returns every registered model, sorted by ID.
func Models() []Spec { return modelspec.Models() }

// Lookup finds a model by ID (case-insensitive).
func Lookup(id string) (Spec, error) { return modelspec.Lookup(id) }

// RerankerSpec describes a cross-encoder reranker (see internal/ai/modelspec).
type RerankerSpec = modelspec.RerankerSpec

// RerankerModels returns every registered reranker, sorted by ID.
func RerankerModels() []RerankerSpec { return modelspec.RerankerModels() }

// LookupReranker finds a reranker by ID (case-insensitive).
func LookupReranker(id string) (RerankerSpec, error) { return modelspec.LookupReranker(id) }

// VisualSpec describes a dual-tower (image+text) embedding model (see
// internal/ai/modelspec).
type VisualSpec = modelspec.VisualSpec

// VisualModels returns every registered visual model, sorted by ID.
func VisualModels() []VisualSpec { return modelspec.VisualModels() }

// LookupVisual finds a visual model by ID (case-insensitive).
func LookupVisual(id string) (VisualSpec, error) { return modelspec.LookupVisual(id) }

// DefaultVisualID is the registry ID `zenith create --visual-model` uses
// when none is specified.
const DefaultVisualID = modelspec.DefaultVisualID
