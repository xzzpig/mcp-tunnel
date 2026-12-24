//go:build !agentonly && !relayonly

package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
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
	discover := httptest.NewRequest("POST", prefix+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`))
	discover.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	discover.Header.Set("Mcp-Method", "server/discover")
	discover.Header.Set("Content-Type", "application/json")
	discover.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	f.r.handler().ServeHTTP(rec, discover)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "supportedVersions") || !strings.Contains(rec.Result().Header.Get("Cache-Control"), "no-store") {
		t.Fatal("path discovery response must not be cached")
	}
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

func TestMCPAuthenticationProtocols(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	public, private, err := ed25519.GenerateKey(nil)
	must(t, err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: private}, nil)
	must(t, err)
	signed, err := signer.Sign(encode(map[string]any{"iss": "https://issuer.example", "sub": "me", "aud": "relay", "exp": time.Now().Add(time.Hour).Unix()}))
	must(t, err)
	jwt, err := signed.CompactSerialize()
	must(t, err)
	f.r.mu.Lock()
	c := f.r.cfg.Clients["me"]
	c.PathAuth = true
	f.r.cfg.Clients["me"] = c
	f.r.cfg.OIDC.Users = map[string][]string{"me": c.Allow}
	f.r.verifier = oidc.NewVerifier("https://issuer.example", &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{public}}, &oidc.Config{ClientID: "relay", SupportedSigningAlgs: []string{"EdDSA"}})
	f.r.mu.Unlock()
	upstream := demoServer()
	upstream.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, m string, q mcp.Request) (mcp.Result, error) {
			if m == "tools/call" && q.GetParams().GetMeta()["example.com/trace"] != "trace" {
				t.Error("application metadata lost")
			}
			return next(ctx, m, q)
		}
	})
	up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, nil))
	t.Cleanup(up.Close)
	f.start(t, Service{URL: up.URL, Timeout: 5 * time.Second, Concurrency: 2})
	for auth, key := range map[string]string{"path": "", "bearer": f.key, "oidc": jwt} {
		for _, version := range []string{"2025-11-25", "2026-07-28"} {
			t.Run(auth+"/"+version, func(t *testing.T) {
				transport := &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp"}
				if key == "" {
					transport.Endpoint = f.url + "/access/" + f.key + "/mcp"
				} else {
					transport.HTTPClient = &http.Client{Transport: headers{"Authorization": "Bearer " + key}}
				}
				cs, err := mcp.NewClient(app, nil).Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: version})
				must(t, err)
				defer cs.Close()
				if cs.InitializeResult().ProtocolVersion != version {
					t.Fatal("unexpected fallback")
				}
				results := make(chan error, 6)
				for range cap(results) {
					go func() { _, err := cs.ListTools(ctx, nil); results <- err }()
				}
				for range cap(results) {
					must(t, <-results)
				}
				out, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "home__demo__greet", Meta: mcp.Meta{"example.com/trace": "trace"}})
				must(t, err)
				if out.IsError {
					t.Fatal("tool call failed")
				}
			})
		}
	}
}
