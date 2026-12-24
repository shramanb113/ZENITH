package sidecar

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Every native route is in reference/openapi.json, and nothing else is.
func TestOpenAPIListsTheRoutes(t *testing.T) {
	raw, err := os.ReadFile("../../../reference/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct{ Paths map[string]map[string]any }
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for path, ops := range spec.Paths {
		for method := range ops {
			documented[strings.ToUpper(method)+" "+path] = true
		}
	}
	route := regexp.MustCompile(`route\(mux, "([A-Z]+ /(?:v1|healthz)[^"]*)"`)
	for _, file := range []string{"sidecar.go", "collections_http.go"} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range route.FindAllStringSubmatch(string(src), -1) {
			r := strings.Replace(m[1], "{doc...}", "{doc}", 1)
			if !documented[r] {
				t.Errorf("not in openapi.json: %s", r)
			}
			delete(documented, r)
		}
	}
	for r := range documented {
		t.Errorf("openapi.json lists a route the server lacks: %s", r)
	}
}
