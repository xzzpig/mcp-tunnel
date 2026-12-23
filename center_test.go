//go:build !agentonly && !relayonly

package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestConfigurationCenter(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/", "/center.css", "/center.js", "/api"} {
		req, err := http.NewRequest("GET", f.url+path, nil)
		must(t, err)
		if path == "/api" {
			req.Header.Set("Authorization", "Bearer "+f.admin)
		}
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		must(t, err)
		text := string(body)
		if resp.StatusCode != 200 || len(body) == 0 {
			t.Fatal(path, resp.StatusCode)
		}
		for _, key := range []string{f.admin, f.key, f.device} {
			if strings.Contains(text, key) || strings.Contains(text, digest(key)) {
				t.Fatal("unexpected credential in", path)
			}
		}
		if path == "/api" {
			for _, field := range []string{"listen", "oidc", "agents", "clients", "groups", "aliases", "home/demo/hello"} {
				if !strings.Contains(text, field) {
					t.Error("missing", field)
				}
			}
		}
	}
}
