// Package modelspec is the registry of embedding models ZENITH knows how to run.
// It has no dependencies (in particular no go:embed), so build tooling such as
// scripts/download_assets.go can read it before any model has been downloaded.
package modelspec

import (
	"fmt"
	"sort"
	"strings"
)

// Pooling is how per-token hidden states are reduced to one sentence vector.
type Pooling int

const (
	// PoolMean averages the hidden states of real (non-padding) tokens.
	PoolMean Pooling = iota
	// PoolCLS uses the hidden state of the leading [CLS] token.
	PoolCLS
)

// Spec describes an embedding model the engine knows how to run. The ID is
// what gets recorded in a saved index's header (as "onnx:<ID>"), so it must be
// stable: changing what an ID points at would silently invalidate old indexes.
type Spec struct {
	ID          string
	Description string
	Dims        int
	Pooling     Pooling
	// QueryPrefix / DocPrefix are prepended to text before tokenising, for
	// models trained with asymmetric instructions. Empty for symmetric models.
	QueryPrefix string
	DocPrefix   string
	// ModelURL is the quantized ONNX export the model is fetched from.
	ModelURL string
	// VocabURL is a model-specific vocab.txt, fetched alongside ModelURL when
	// non-empty. Empty for every model that shares the bundled bert-base-uncased
	// vocabulary; set for models (e.g. cased or multilingual ones) that need a
	// different one.
	VocabURL string
	// DenseURL is a small safetensors file holding a trained linear+tanh
	// projection (sentence-transformers' "Dense" module) applied after
	// pooling, fetched alongside ModelURL when non-empty. Most ONNX exports
	// only expose last_hidden_state with no such layer; when the upstream
	// sentence-transformers model ships one separately (e.g. LaBSE's
	// 2_Dense), wiring it in here closes that gap without re-exporting the
	// (much larger) base model.
	DenseURL string
	// Cased, when true, skips lowercasing before WordPiece tokenization. False
	// (the default) matches every existing model's bert-base-uncased vocabulary.
	Cased bool
	// NoTokenTypeIDs is true for models whose ONNX graph has no
	// token_type_ids input — DistilBERT-family models, unlike BERT, were
	// never trained with segment embeddings and don't expose that input at
	// all; passing one makes onnxruntime refuse the run ("Invalid input
	// name"). False (the default) matches every BERT-family model.
	NoTokenTypeIDs bool
	// HiddenOutput is the name of the graph's per-token output, for exports
	// that do not call it last_hidden_state. Empty means last_hidden_state.
	HiddenOutput string
	// HiddenDims is the transformer's native hidden size, when it differs from
	// Dims (the final, post-Dense output size recorded in the index header).
	// Zero means "same as Dims" — true for every model without a DenseURL, and
	// for one (LaBSE) whose Dense projection happens to be square. Set this
	// when DenseURL points at a non-square projection (e.g. 768 hidden -> 512
	// output), so pooling reads the raw hidden width instead of the final one.
	HiddenDims int
	// SizeMB is the approximate download size, for user-facing messages.
	SizeMB int
	// Languages is a short human-readable coverage note.
	Languages string
}

// IndexName is the embedder identity recorded in saved index files.
func (s Spec) IndexName() string { return "onnx:" + s.ID }

// Models here mostly share the bert-base-uncased WordPiece vocabulary (30522
// entries), which is why one bundled vocab.txt serves all of them. Models with
// a different tokenizer family (e.g. multilingual-e5-small, which needs
// SentencePiece) are deliberately not listed until a tokenizer for them
// exists. labse and distiluse-multilingual are the exceptions that fit: both
// are still WordPiece, just with their own (much larger, cased) vocab fetched
// via VocabURL — see Spec.VocabURL / Spec.Cased / Spec.HiddenDims.
var registry = []Spec{
	{
		ID:          "all-MiniLM-L6-v2",
		Description: "general-purpose English sentence embeddings: smaller and faster, weaker on out-of-domain text (the previous default)",
		Dims:        384, Pooling: PoolMean,
		ModelURL:  "https://huggingface.co/Xenova/all-MiniLM-L6-v2/resolve/751bff37182d3f1213fa05d7196b954e230abad9/onnx/model_quantized.onnx",
		SizeMB:    23,
		Languages: "English",
	},
	{
		ID:          "gte-small",
		Description: "GTE-small: stronger English retrieval, +4.7 nDCG@10 over MiniLM in hybrid on SciFact (the default)",
		Dims:        384, Pooling: PoolMean,
		ModelURL:  "https://huggingface.co/Xenova/gte-small/resolve/5927d1727bb12db490052a1b33265ad78058de08/onnx/model_quantized.onnx",
		SizeMB:    34,
		Languages: "English",
	},
	{
		ID:          "bge-small-en-v1.5",
		Description: "BGE-small: English retrieval with a query instruction prefix",
		Dims:        384, Pooling: PoolCLS,
		QueryPrefix: "Represent this sentence for searching relevant passages: ",
		ModelURL:    "https://huggingface.co/Xenova/bge-small-en-v1.5/resolve/ea104dacec62c0de699686887e3f920caeb4f3e3/onnx/model_quantized.onnx",
		SizeMB:      34,
		Languages:   "English",
	},
	{
		ID:          "gte-base",
		Description: "GTE-base: a larger English retrieval model (110 MB, 768 dims) that matches paraphrases with no shared words better than the small default; indexing and first start are about three times slower",
		Dims:        768, Pooling: PoolMean,
		ModelURL:  "https://huggingface.co/Xenova/gte-base/resolve/ffdeea73386c8c0f73931ebed6878aa715eca7d3/onnx/model_quantized.onnx",
		SizeMB:    110,
		Languages: "English",
	},
	{
		ID:          "bge-base-en-v1.5",
		Description: "BGE-base: a larger English retrieval model (110 MB, 768 dims) with a query instruction prefix",
		Dims:        768, Pooling: PoolCLS,
		QueryPrefix: "Represent this sentence for searching relevant passages: ",
		ModelURL:    "https://huggingface.co/Xenova/bge-base-en-v1.5/resolve/4d6cd88e18e51a5e020c2c305726d76ada9c03cf/onnx/model_quantized.onnx",
		SizeMB:      110,
		Languages:   "English",
	},
	{
		ID:          "e5-base-v2",
		Description: "E5-base: a larger English retrieval model (110 MB, 768 dims) trained with \"query:\" and \"passage:\" prefixes",
		Dims:        768, Pooling: PoolMean,
		QueryPrefix: "query: ", DocPrefix: "passage: ",
		ModelURL:  "https://huggingface.co/Xenova/e5-base-v2/resolve/21f8d0e36fdfe76e6a023802dfb293fc6d750ad1/onnx/model_quantized.onnx",
		SizeMB:    110,
		Languages: "English",
	},
	// Snowflake/snowflake-arctic-embed-s, Apache-2.0. Card and
	// 1_Pooling/config.json: CLS pooling, the query prefix below, no document
	// prefix, 512 tokens.
	{
		ID:          "snowflake-arctic-embed-s",
		Description: "Snowflake Arctic Embed S: English retrieval, 384 dims, with a query instruction prefix (Apache-2.0); not yet benchmarked here",
		Dims:        384, Pooling: PoolCLS,
		QueryPrefix: "Represent this sentence for searching relevant passages: ",
		ModelURL:    "https://huggingface.co/Snowflake/snowflake-arctic-embed-s/resolve/e596f507467533e48a2e17c007f0e1dacc837b33/onnx/model_int8.onnx",
		SizeMB:      34,
		Languages:   "English",
	},
	// mixedbread-ai/mxbai-embed-xsmall-v1, Apache-2.0. 1_Pooling/config.json:
	// mean pooling; no prompts in config_sentence_transformers.json or the
	// card; the tokenizer reads 512 tokens. This export takes no
	// token_type_ids and names its per-token output token_embeddings.
	{
		ID:          "mxbai-embed-xsmall-v1",
		Description: "mxbai-embed-xsmall-v1: a small (24 MB, 6-layer) English retrieval model, 384 dims (Apache-2.0); not yet benchmarked here",
		Dims:        384, Pooling: PoolMean,
		ModelURL:       "https://huggingface.co/mixedbread-ai/mxbai-embed-xsmall-v1/resolve/e6ac24e5d6efb8782b59de1647b3ececb4ece94e/onnx/model_int8.onnx",
		NoTokenTypeIDs: true,
		HiddenOutput:   "token_embeddings",
		SizeMB:         24,
		Languages:      "English",
	},
	{
		ID:          "labse",
		Description: "LaBSE: BERT-based cross-lingual sentence embeddings trained for translation ranking across 109 languages; opt-in, never the bundled default. The base ONNX export exposes last_hidden_state only, so the real sentence-transformers pipeline (CLS pool -> trained dense+tanh projection -> normalize) is reconstructed here: CLS pooling plus the small separate 2_Dense projection fetched via DenseURL, matching sentence-transformers/LaBSE's own module config (1_Pooling: cls, 2_Dense: Linear(768,768)+Tanh) -- not a guess. Smoke-tested, not BEIR-benchmarked; a hand-built real-Wikipedia cross-lingual check is in README.md",
		Dims:        768, Pooling: PoolCLS,
		ModelURL:  "https://huggingface.co/Xenova/LaBSE/resolve/147002d501fc76ecd313c631999ea796520fea74/onnx/model_quantized.onnx",
		VocabURL:  "https://huggingface.co/Xenova/LaBSE/resolve/147002d501fc76ecd313c631999ea796520fea74/vocab.txt",
		DenseURL:  "https://huggingface.co/sentence-transformers/LaBSE/resolve/836121a0533e5664b21c7aacc5d22951f2b8b25b/2_Dense/model.safetensors",
		Cased:     true,
		SizeMB:    450,
		Languages: "109 languages (LaBSE)",
	},
	{
		ID:          "distiluse-multilingual",
		Description: "distiluse-base-multilingual-cased-v2: DistilBERT-based multilingual sentence embeddings, knowledge-distilled from a strong English teacher for cross-lingual similarity (not naive mean-pooled BERT) across 50+ languages; opt-in, never the bundled default. Verified via sentence-transformers/distiluse-base-multilingual-cased-v2's own module config (1_Pooling: mean, word_embedding_dimension 768; 2_Dense: Linear(768,512)+Tanh) and the Xenova ONNX export's config.json (architectures: [\"DistilBertModel\"], a base encoder with no masked-LM head, so last_hidden_state is actually exposed) -- not a guess. The plain bert-base-multilingual-cased export on Xenova's hub was checked and rejected for the same reason noted elsewhere in this file: it carries a BertForMaskedLM head and exposes only logits, not hidden states.",
		Dims:        512, Pooling: PoolMean, HiddenDims: 768, NoTokenTypeIDs: true,
		ModelURL:  "https://huggingface.co/Xenova/distiluse-base-multilingual-cased-v2/resolve/cad454171d918d9873a2701ba245054b6c1760dd/onnx/model_quantized.onnx",
		VocabURL:  "https://huggingface.co/Xenova/distiluse-base-multilingual-cased-v2/resolve/cad454171d918d9873a2701ba245054b6c1760dd/vocab.txt",
		DenseURL:  "https://huggingface.co/sentence-transformers/distiluse-base-multilingual-cased-v2/resolve/bfe45d0732ca50787611c0fe107ba278c7f3f889/2_Dense/model.safetensors",
		Cased:     true,
		SizeMB:    130,
		Languages: "50+ languages (distiluse-base-multilingual-cased-v2)",
	},
}

// Models returns every registered model, sorted by ID.
func Models() []Spec {
	out := append([]Spec(nil), registry...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Lookup finds a model by ID (case-insensitive).
func Lookup(id string) (Spec, error) {
	for _, s := range registry {
		if strings.EqualFold(s.ID, id) {
			return s, nil
		}
	}
	ids := make([]string, 0, len(registry))
	for _, s := range registry {
		ids = append(ids, s.ID)
	}
	return Spec{}, fmt.Errorf("localembedder: unknown model %q (available: %s)", id, strings.Join(ids, ", "))
}

// DefaultID is the model bundled into release binaries and fetched by
// scripts/download_assets.go when no -model is given. Changing it changes what
// new indexes are built with; existing indexes keep working because the model
// they were built with is recorded in their header (and refused on mismatch).
const DefaultID = "gte-small"

// RerankerSpec describes a cross-encoder that reorders a shortlist of hybrid
// search hits. Unlike Spec, a reranker jointly encodes (query, passage) pairs
// and outputs one relevance logit rather than independent vectors — it has no
// Dims/Pooling, and it is never bundled into the binary (opt-in only, fetched
// with `zenith models pull` like a non-default embedding model).
type RerankerSpec struct {
	ID          string
	Description string
	ModelURL    string
	SizeMB      int
}

// Rerankers share the embedding models' bert-base-uncased WordPiece vocabulary.
var rerankerRegistry = []RerankerSpec{
	{
		ID:          "ms-marco-MiniLM-L-6-v2",
		Description: "cross-encoder trained on MS MARCO; reorders the top hybrid hits, too slow to run over a whole corpus",
		ModelURL:    "https://huggingface.co/Xenova/ms-marco-MiniLM-L-6-v2/resolve/a09144355adeed5f58c8ed011d209bf8ee5a1fec/onnx/model_quantized.onnx",
		SizeMB:      23,
	},
	// The two below are ONNX exports of the cross-encoder/ models of the same
	// name, which are Apache-2.0.
	{
		ID:          "ms-marco-MiniLM-L-12-v2",
		Description: "cross-encoder trained on MS MARCO, twice the depth of L-6 (Apache-2.0); not yet benchmarked here",
		ModelURL:    "https://huggingface.co/Xenova/ms-marco-MiniLM-L-12-v2/resolve/42a4a787e30451cf9dbd09080c2a5b8dde332c1e/onnx/model_int8.onnx",
		SizeMB:      34,
	},
	{
		ID:          "ms-marco-TinyBERT-L-2-v2",
		Description: "cross-encoder trained on MS MARCO, two layers: the fastest and weakest (Apache-2.0); not yet benchmarked here",
		ModelURL:    "https://huggingface.co/Xenova/ms-marco-TinyBERT-L-2-v2/resolve/b76bb5e1fefd66aa36cd108622d768e86c015ff1/onnx/model_int8.onnx",
		SizeMB:      5,
	},
}

// RerankerModels returns every registered reranker, sorted by ID.
func RerankerModels() []RerankerSpec {
	out := append([]RerankerSpec(nil), rerankerRegistry...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// LookupReranker finds a reranker by ID (case-insensitive).
func LookupReranker(id string) (RerankerSpec, error) {
	for _, s := range rerankerRegistry {
		if strings.EqualFold(s.ID, id) {
			return s, nil
		}
	}
	ids := make([]string, 0, len(rerankerRegistry))
	for _, s := range rerankerRegistry {
		ids = append(ids, s.ID)
	}
	return RerankerSpec{}, fmt.Errorf("modelspec: unknown reranker %q (available: %s)", id, strings.Join(ids, ", "))
}

// DefaultRerankerID is used by WithReranker(true) / --rerank when no specific
// reranker model is named.
const DefaultRerankerID = "ms-marco-MiniLM-L-6-v2"

// VisualSpec describes a dual-tower (image + text) embedding model that
// shares one geometric space with no relation to Spec's text-only models —
// CLIP's own vocabulary, tokenizer algorithm, and preprocessing are entirely
// separate from the bert-base-uncased-vocabulary models above. Never bundled
// (see internal/ai/localembedder's bundle_cgo.go doc comment on why text models
// are bundled and this is not): fetched like labse/distiluse-multilingual via
// `zenith models pull`.
type VisualSpec struct {
	ID          string
	Description string
	// Dims is the shared output size of both towers (512 for CLIP ViT-B/32).
	Dims int
	// ImageSize is the square pixel size the vision tower expects after
	// resize+center-crop (224 for CLIP ViT-B/32).
	ImageSize int
	// ContextLength is the fixed text-tower sequence length (77 for CLIP).
	ContextLength int
	// VisionModelURL / TextModelURL are the two independent ONNX graphs —
	// CLIP exports as two separate models, not one fused graph.
	VisionModelURL string
	TextModelURL   string
	// VocabURL / MergesURL are CLIP's own byte-level BPE vocabulary and merge
	// rules (vocab.json + merges.txt) — unrelated to Spec.VocabURL's
	// WordPiece vocab.txt format.
	VocabURL  string
	MergesURL string
	// ImageMean / ImageStd are the per-channel (RGB order) normalization
	// constants from the model's real preprocessor_config.json.
	ImageMean [3]float32
	ImageStd  [3]float32
	// SizeMB is the combined approximate download size (both ONNX graphs +
	// vocab + merges), for user-facing messages.
	SizeMB int
}

// IndexName is the embedder identity recorded in a saved index's visual
// embedder header field (see the visual-image-search design spec §4) — "clip:"
// rather than Spec's "onnx:" prefix, so a visual and a text embedder mismatch
// can never be confused with each other in an error message.
func (s VisualSpec) IndexName() string { return "clip:" + s.ID }

var visualRegistry = []VisualSpec{
	{
		ID:             "clip-vit-base-patch32",
		Description:    "CLIP ViT-B/32: dual-tower image+text embedding in one shared 512-dim space, for visual/semantic image search (finds a photo with no readable text, unlike OCR). English text tower only — no claim is made about non-English query quality.",
		Dims:           512,
		ImageSize:      224,
		ContextLength:  77,
		VisionModelURL: "https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/6b7c523703ae26e39be4b03774966f8571c7f523/onnx/vision_model_quantized.onnx",
		TextModelURL:   "https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/6b7c523703ae26e39be4b03774966f8571c7f523/onnx/text_model_quantized.onnx",
		VocabURL:       "https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/6b7c523703ae26e39be4b03774966f8571c7f523/vocab.json",
		MergesURL:      "https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/6b7c523703ae26e39be4b03774966f8571c7f523/merges.txt",
		ImageMean:      [3]float32{0.48145466, 0.4578275, 0.40821073},
		ImageStd:       [3]float32{0.26862954, 0.26130258, 0.27577711},
		SizeMB:         150,
	},
}

// VisualModels returns every registered visual model, sorted by ID.
func VisualModels() []VisualSpec {
	out := append([]VisualSpec(nil), visualRegistry...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// LookupVisual finds a visual model by ID (case-insensitive).
func LookupVisual(id string) (VisualSpec, error) {
	for _, s := range visualRegistry {
		if strings.EqualFold(s.ID, id) {
			return s, nil
		}
	}
	ids := make([]string, 0, len(visualRegistry))
	for _, s := range visualRegistry {
		ids = append(ids, s.ID)
	}
	return VisualSpec{}, fmt.Errorf("modelspec: unknown visual model %q (available: %s)", id, strings.Join(ids, ", "))
}

// DefaultVisualID is used by `zenith create --visual-model` and
// `zenith.WithVisualModel(id)` (per the visual-image-search design spec §9,
// WithVisualModel takes a model ID string, not a bool) when no specific
// model ID is given.
const DefaultVisualID = "clip-vit-base-patch32"
