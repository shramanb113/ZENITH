package main

import "testing"

func TestCORSOriginsNeedAKeyAndHTTP(t *testing.T) {
	app := []string{"https://app.example.com"}
	for name, c := range map[string]struct {
		list      []string
		http, key string
		ok        bool
	}{
		"off by default": {nil, "", "", true},
		"with a key":     {app, ":7700", "k", true},
		"no key":         {app, "127.0.0.1:7700", "", false},
		"gRPC":           {app, "", "k", false},
		"wildcard":       {[]string{"*"}, ":7700", "k", false},
	} {
		if _, err := corsOrigins(c.list, c.http, c.key); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
