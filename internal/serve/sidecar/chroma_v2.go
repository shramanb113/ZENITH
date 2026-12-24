package sidecar

// The parts of Chroma's v2 protocol that differ from v1 (chroma_http.go): the
// start-up calls, tenant and database in the path, and the response shapes.

import "net/http"

const (
	chromaTenant   = "default_tenant"
	chromaDatabase = "default_database"
)

func (s *Server) registerChromaV2(mux *http.ServeMux) {
	route(mux, "GET /api/v2/heartbeat", http.HandlerFunc(s.chromaHeartbeat))
	route(mux, "GET /api/v2/version", http.HandlerFunc(s.chromaVersion))
	route(mux, "GET /api/v2/pre-flight-checks", s.chromaGuard(s.chromaPreFlight))
	route(mux, "GET /api/v2/auth/identity", s.chromaGuard(s.chromaIdentity))

	const base = "/api/v2/tenants/{tenant}/databases/{database}"
	v2 := func(pattern string, h http.HandlerFunc) {
		route(mux, pattern, s.chromaGuard(func(w http.ResponseWriter, r *http.Request) {
			// Answering for another tenant would mix its data with this one's.
			if r.PathValue("tenant") != chromaTenant || r.PathValue("database") != chromaDatabase {
				writeChromaErr(w, http.StatusNotFound, "only tenant "+chromaTenant+" and database "+chromaDatabase+" exist")
				return
			}
			h(w, r)
		}))
	}
	v2("POST "+base+"/collections", s.chromaCreateCollectionV2)
	v2("GET "+base+"/collections", s.chromaListCollectionsV2)
	v2("GET "+base+"/collections_count", s.chromaCountCollections)
	v2("GET "+base+"/collections/{name}", s.chromaGetCollectionV2)
	v2("DELETE "+base+"/collections/{name}", s.chromaDeleteCollection)
	v2("GET "+base+"/collections/{name}/count", s.chromaCount)
	v2("POST "+base+"/collections/{name}/add", s.chromaAdd)
	v2("POST "+base+"/collections/{name}/upsert", s.chromaAdd)
	v2("POST "+base+"/collections/{name}/get", s.chromaGet)
	v2("POST "+base+"/collections/{name}/query", s.chromaQuery)
	v2("POST "+base+"/collections/{name}/delete", func(w http.ResponseWriter, r *http.Request) {
		if deleted, ok := s.chromaDeleteMatching(w, r); ok {
			writeJSON(w, http.StatusOK, map[string]int{"deleted": len(deleted)})
		}
	})
}

func (s *Server) chromaPreFlight(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"max_batch_size": s.cfg.MaxBatch, "supports_base64_encoding": false})
}

func (s *Server) chromaIdentity(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user_id": "", "tenant": chromaTenant, "databases": []string{chromaDatabase}})
}

// chromaCollectionV2 adds the fields a v2 client expects to the v1 shape.
type chromaCollectionV2 struct {
	chromaCollection
	Tenant   string `json:"tenant"`
	Database string `json:"database"`
	// Configuration must be an object; an embedding function of type "legacy"
	// tells the client to keep the one the caller gave it.
	Configuration map[string]any `json:"configuration_json"`
}

func toChromaV2(c chromaCollection) chromaCollectionV2 {
	return chromaCollectionV2{c, chromaTenant, chromaDatabase,
		map[string]any{"embedding_function": map[string]string{"type": "legacy"}}}
}

func (s *Server) chromaCreateCollectionV2(w http.ResponseWriter, r *http.Request) {
	if c, ok := s.chromaCreate(w, r); ok {
		writeJSON(w, http.StatusOK, toChromaV2(c))
	}
}

func (s *Server) chromaGetCollectionV2(w http.ResponseWriter, r *http.Request) {
	info, err := s.cfg.Collections.Stat(r.PathValue("name"))
	if err != nil {
		s.chromaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toChromaV2(toChromaCollection(info)))
}

func (s *Server) chromaListCollectionsV2(w http.ResponseWriter, r *http.Request) {
	list := s.cfg.Collections.List()
	limit, offset := queryInt(r, "limit"), queryInt(r, "offset")
	list = list[min(offset, len(list)):]
	if limit > 0 {
		list = list[:min(limit, len(list))]
	}
	out := make([]chromaCollectionV2, len(list))
	for i, info := range list {
		out[i] = toChromaV2(toChromaCollection(info))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) chromaCountCollections(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, len(s.cfg.Collections.List()))
}
