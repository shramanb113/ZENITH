package sidecar

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/internal/ingest/files"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// maxIngestMemory bounds how much of a multipart upload's non-file fields
// (id, attrs) are held in memory before Go's multipart reader spills parts
// to temp files on disk; the overall request is already bounded by
// colGuard's MaxBytesReader(maxBody), this just controls the in-memory vs.
// on-disk split for that bounded total.
const maxIngestMemory = 1 << 20


// ingestCollection serves POST /v1/collections/{id}/ingest: a multipart
// file upload (field "file") is run through the existing PDF/image
// extractors server-side and the resulting chunks are upserted into the
// collection — the file-ingest counterpart to PUT .../docs, which only
// accepts pre-extracted {id, text, attrs} and has no way to hand ZENITH a
// raw PDF or image. Form fields: "id" (required — the document ID chunks
// are derived from, e.g. "doc1#p1#c0" for a PDF), "attrs"
// (optional JSON object, applied to every resulting chunk).
func (s *Server) ingestCollection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	if err := r.ParseMultipartForm(maxIngestMemory); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeColErr(w, http.StatusRequestEntityTooLarge, "body_too_large", "body too large")
		} else {
			writeColErr(w, http.StatusBadRequest, "invalid_request", "invalid multipart form: "+err.Error())
		}
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	docID := strings.TrimSpace(r.FormValue("id"))
	if docID == "" {
		writeColErr(w, http.StatusBadRequest, "invalid_request", "id is required")
		return
	}
	var attrs zenith.Attrs
	if raw := r.FormValue("attrs"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &attrs); err != nil {
			writeColErr(w, http.StatusBadRequest, "invalid_request", "attrs must be a JSON object")
			return
		}
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeColErr(w, http.StatusBadRequest, "invalid_request", "file is required")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	tmp, err := os.CreateTemp("", "zenith-ingest-*"+ext)
	if err != nil {
		writeColErr(w, http.StatusInternalServerError, "internal", "could not stage upload")
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := io.Copy(tmp, file); err != nil {
		tmp.Close()
		writeColErr(w, http.StatusBadRequest, "invalid_request", "failed reading upload: "+err.Error())
		return
	}
	if err := tmp.Close(); err != nil {
		writeColErr(w, http.StatusInternalServerError, "internal", "could not stage upload")
		return
	}

	if ext != ".pdf" && !files.IsImageExt(ext) {
		writeColErr(w, http.StatusBadRequest, "invalid_request", "unsupported file type: "+ext)
		return
	}
	extracted, ocrErr, err := files.ExtractWithOCRStatus(tmpPath, ext, docID, nil)
	if err != nil {
		s.cfg.Log.Warn("ingest: could not parse upload", "collection", id, "doc", docID, "err", err)
		writeColErr(w, http.StatusBadRequest, "invalid_request", "could not read this file: it may be corrupt, encrypted or not a valid "+strings.TrimPrefix(ext, "."))
		return
	}
	if ocrErr != nil {
		s.cfg.Log.Warn("ingest: OCR failed, falling back to filename-only", "collection", id, "doc", docID, "err", ocrErr)
	}
	docs := make(map[string]string, len(extracted))
	attrsMap := make(map[string]zenith.Attrs)
	for _, d := range extracted {
		docs[d.ID] = d.Text
		if len(attrs) == 0 && len(d.Attrs) == 0 {
			continue
		}
		merged := make(zenith.Attrs, len(attrs)+len(d.Attrs))
		for k, v := range attrs {
			merged[k] = v
		}
		for k, v := range d.Attrs {
			merged[k] = v
		}
		attrsMap[d.ID] = merged
	}
	if len(docs) == 0 {
		writeColErr(w, http.StatusBadRequest, "invalid_request", "no text could be extracted from the file")
		return
	}
	if len(attrsMap) == 0 {
		attrsMap = nil
	}

	start := time.Now()
	res, err := s.cfg.Collections.Upsert(r.Context(), id, docs, attrsMap)
	if err != nil {
		s.colErr(w, err)
		return
	}
	if n, err := s.cfg.Collections.DropStale(r.Context(), id, docID+"#", docs); err != nil {
		s.colErr(w, err)
		return
	} else if n > 0 {
		s.cfg.Log.Info("collection ingest: dropped chunks of the earlier version", "id", id, "doc", docID, "chunks", n)
	}
	s.cfg.Log.Info("collection ingest", "id", id, "doc", docID, "chunks", len(docs), "ms", time.Since(start).Milliseconds())
	writeJSON(w, http.StatusOK, map[string]int{"upserted": res.Upserted, "new": res.New, "doc_count": res.DocCount})
}
