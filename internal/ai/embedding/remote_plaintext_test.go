package embedding

import (
	"strings"
	"testing"
)

func TestAPIKeyIsNotSentOverPlainHTTP(t *testing.T) {
	for _, url := range []string{"http://example.test", "http://10.0.0.5:8080/v1", "http://host.docker.internal:11434"} {
		_, err := NewOpenAI(RemoteConfig{URL: url, Model: "m", APIKey: testKey})
		if err == nil {
			t.Errorf("%s: accepted", url)
		} else if !strings.Contains(err.Error(), "AllowInsecureHTTP") || strings.Contains(err.Error(), testKey) {
			t.Errorf("%s: %v", url, err)
		}
		if _, err := NewOpenAI(RemoteConfig{URL: url, Model: "m", APIKey: testKey, AllowInsecureHTTP: true}); err != nil {
			t.Errorf("%s with the opt-in: %v", url, err)
		}
		if _, err := NewOpenAI(RemoteConfig{URL: url, Model: "m"}); err != nil {
			t.Errorf("%s without a key: %v", url, err)
		}
	}
	for _, url := range []string{"https://example.test", "http://localhost:8080", "http://127.0.0.1", "http://127.8.9.1:1", "http://[::1]:9"} {
		if _, err := NewOpenAI(RemoteConfig{URL: url, Model: "m", APIKey: testKey}); err != nil {
			t.Errorf("%s: %v", url, err)
		}
	}
}
