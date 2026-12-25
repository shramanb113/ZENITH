package embedding

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestRemoteErrorGivesTheProvidersReason(t *testing.T) {
	for body, want := range map[string]string{
		`{"status":404,"title":"Not Found","detail":"Function 'x': Not found for account 'y'"}`: "Not found for account",
		`{"error":{"message":"model is DEGRADED"}}`:                                             "DEGRADED",
		`{"error":"model \"nope\" not found"}`:                                                  "not found",
	} {
		f := &fakeProvider{fail: func(_ int, w http.ResponseWriter) bool {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, body)
			return true
		}}
		r := newAPI(t, RemoteConfig{URL: f.start(t), Model: "m", APIKey: testKey})
		_, err := r.Embed(context.Background(), "some private words to embed")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", body, err)
		}
	}
}
