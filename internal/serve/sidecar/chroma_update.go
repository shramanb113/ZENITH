package sidecar

import (
	"net/http"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// chromaUpdate changes records that exist and ignores ids that do not, as
// Chroma does: a missing document keeps the stored text, and metadata is merged
// into what is there, with null removing a key.
func (s *Server) chromaUpdate(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req chromaAddRequest
	if !decodeCol(w, r, &req) {
		return
	}
	n := len(req.IDs)
	switch {
	case n == 0 || n > s.cfg.MaxBatch:
		writeChromaErr(w, http.StatusBadRequest, "ids is required, up to the batch limit")
		return
	case len(req.Documents) > 0 && len(req.Documents) != n, len(req.Metadatas) > 0 && len(req.Metadatas) != n:
		writeChromaErr(w, http.StatusBadRequest, "documents and metadatas must be the same length as ids")
		return
	case len(req.Embeddings) > 0 && len(req.Embeddings) != n:
		writeChromaErr(w, http.StatusBadRequest, "embeddings must be the same length as ids")
		return
	}
	found, err := s.chromaMatching(r.Context(), name, req.IDs, nil, 0, 0)
	if err != nil {
		s.chromaErr(w, err)
		return
	}
	exists := make(map[string]bool, len(found))
	for _, id := range found {
		exists[id] = true
	}

	docs := make(map[string]string, len(found))
	attrs := make(map[string]zenith.Attrs)
	var ids []string
	var vectors [][]float32
	for i, id := range req.IDs {
		if !exists[id] {
			continue
		}
		text, meta := s.fetchDocForQuery(r.Context(), name, id)
		if len(req.Documents) > 0 && req.Documents[i] != nil {
			text = *req.Documents[i]
		}
		if len(req.Metadatas) > 0 && len(req.Metadatas[i]) > 0 {
			merged := zenith.Attrs{}
			for k, v := range meta {
				merged[k] = v
			}
			for k, v := range req.Metadatas[i] {
				if v == nil {
					delete(merged, k)
				} else {
					merged[k] = v
				}
			}
			meta = merged
		}
		docs[id] = text
		if len(meta) > 0 {
			attrs[id] = meta
		}
		ids = append(ids, id)
		if len(req.Embeddings) == n {
			vectors = append(vectors, req.Embeddings[i])
		}
	}
	if len(ids) > 0 {
		if _, err := s.cfg.Collections.Upsert(r.Context(), name, docs, attrs); err != nil {
			s.chromaErr(w, err)
			return
		}
		if err := s.keepVectors(r.Context(), name, ids, vectors); err != nil {
			s.chromaErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, true)
}
