package embedding

import "testing"

func TestOllamaURLForms(t *testing.T) {
	for in, want := range map[string]string{
		"http://localhost:11434":           "http://localhost:11434/api/embed",
		"http://localhost:11434/":          "http://localhost:11434/api/embed",
		"http://localhost:11434/v1":        "http://localhost:11434/api/embed",
		"http://localhost:11434/api":       "http://localhost:11434/api/embed",
		"http://localhost:11434/api/embed": "http://localhost:11434/api/embed",
		"localhost:11434":                  "http://localhost:11434/api/embed",
		"127.0.0.1:11434":                  "http://127.0.0.1:11434/api/embed",
		"https://host.test/ollama":         "https://host.test/ollama/api/embed",
	} {
		r, err := NewOllama(RemoteConfig{URL: in})
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if r.endpoint != want {
			t.Errorf("%q: endpoint %q, want %q", in, r.endpoint, want)
		}
	}
	for _, in := range []string{"ftp://x", "user:pw@localhost:11434"} {
		if _, err := NewOllama(RemoteConfig{URL: in}); err == nil {
			t.Errorf("%q: accepted", in)
		}
	}
}
