//go:build !agentonly && !relayonly

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPathAuth(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	original, err := os.ReadFile(f.r.path)
	must(t, err)
	reload := func(key string) {
		t.Helper()
		data := string(original)
		if key != "" {
			data = strings.Replace(data, "    token: "+f.key, "    pathAuth: true\n    token: "+key, 1)
		}
		must(t, os.WriteFile(f.r.path, []byte(data), 0600))
		must(t, f.r.reload(ctx))
	}
	key := f.key
	prefix := "/access/" + key
	probe := func(path, auth string, status int) {
		t.Helper()
		req := httptest.NewRequest("POST", path, nil)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		f.r.handler().ServeHTTP(w, req)
		if w.Code != status || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), key) {
			t.Fatalf("unexpected response %d, expected %d", w.Code, status)
		}
	}
	probe(prefix+"/mcp", "", 404)
	bearerSession := f.client(t, "")
	reload(key)
	probe(prefix+"/mcp", f.key, 400)
	probe("/access/"+secret()+"/mcp", "", 404)

	probe("/api", key, 401)
	probe(prefix+"/api", "", 404)
	probe(prefix+"/mcp//home", "", 404)
	probe(prefix+"/mcp/other", "", 403)
	probe(prefix+"/mcp/groups/unknown", "", 404)
	server := demoServer()
	server.AddTool(&mcp.Tool{Name: "extra", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	upstream := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	t.Cleanup(upstream.Close)
	f.start(t, Service{URL: upstream.URL, Timeout: 5 * time.Second, Concurrency: 2})
	var logs bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(prior)
	for _, scope := range []string{"", "/home", "/home/demo", "/groups/public"} {
		cs, err := mcp.NewClient(app, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + prefix + "/mcp" + scope}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
		must(t, err)
		list, err := cs.ListTools(ctx, nil)
		must(t, err)
		if scope == "/groups/public" {
			if len(list.Tools) != 1 || list.Tools[0].Name != "home__demo__greet" {
				t.Fatal("group scope")
			}
			if out, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "home__demo__extra"}); err == nil && !out.IsError {
				t.Fatal("group allowed hidden tool")
			}
		} else if len(list.Tools) != 2 {
			t.Fatal("missing tools")
		}
		name := map[string]string{"": "home__demo__greet", "/home": "demo__greet", "/home/demo": "greet", "/groups/public": "home__demo__greet"}[scope]
		out, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name})
		must(t, err)
		if out.IsError || !strings.Contains(string(encode(out.Content)), "Hello from the private network") {
			t.Fatal("tool call failed")
		}
		must(t, cs.Close())
	}
	if !strings.Contains(logs.String(), "path:me") {
		t.Fatal("missing path principal")
	}
	req, err := http.NewRequest("GET", f.url+"/api", nil)
	must(t, err)
	req.Header.Set("Authorization", "Bearer "+f.admin)
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	dashboard, err := io.ReadAll(res.Body)
	must(t, err)
	if !bytes.Contains(dashboard, []byte(`"pathAuth":true`)) {
		t.Fatal("missing path status")
	}
	for _, value := range []string{key, digest(key)} {
		if strings.Contains(logs.String(), value) || bytes.Contains(dashboard, []byte(value)) {
			t.Fatal("credential in log or dashboard")
		}
		f.r.mu.Lock()
		for k := range f.r.views {
			if strings.Contains(k, value) {
				t.Error("credential in view index")
			}
		}
		f.r.mu.Unlock()
	}
	reload("")
	probe(prefix+"/mcp", "", 404)
	_, err = bearerSession.ListTools(ctx, nil)
	must(t, err)
	reload(key)
	next := secret()
	reload(next)
	probe("/mcp", key, 401)
	probe(prefix+"/mcp", "", 404)
	session, err := mcp.NewClient(app, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/access/" + next + "/mcp"}, nil)
	must(t, err)
	defer session.Close()

	restricted := strings.Replace(string(original), "    token: "+f.key, "    pathAuth: true\n    token: "+next, 1)
	restricted = strings.Replace(restricted, "home/demo/*", "home/demo/hello", 1)
	must(t, os.WriteFile(f.r.path, []byte(restricted), 0600))
	must(t, f.r.reload(ctx))
	session.Close()
	session, err = mcp.NewClient(app, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/access/" + next + "/mcp"}, nil)
	must(t, err)
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	must(t, err)
	if len(list.Tools) != 1 || list.Tools[0].Name != "home__demo__greet" {
		t.Fatal("stale path grants")
	}
	if out, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "home__demo__extra"}); err == nil && !out.IsError {
		t.Fatal("stale path permission")
	}
	reload("")
	probe("/access/"+next+"/mcp", "", 404)
}
