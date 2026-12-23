package main

import (
	"context"

	"fmt"

	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func waitFor(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("timed out")
}

type fixture struct {
	r                       *Relay
	url, admin, key, device string
}

func setup(t *testing.T) fixture {
	f := fixture{admin: secret(), key: secret(), device: secret()}
	path := filepath.Join(t.TempDir(), "relay.yaml")
	must(t, os.WriteFile(path, []byte(fmt.Sprintf("admin: %s\nagents: {home: %s}\nclients:\n  me:\n    token: %s\n    allow: [home/demo/*, home/demo/@resources, home/demo/@prompts]\ngroups: {public: [home/demo/hello]}\naliases: {home/demo/hello: greet}\n", f.admin, f.device, f.key)), 0600))
	r, e := newRelay(t.Context(), path)
	must(t, e)
	f.r = r
	srv := httptest.NewServer(r.handler())
	f.url = srv.URL
	t.Cleanup(func() {
		r.mu.Lock()
		for _, d := range r.devices {
			d.link.stop()
		}
		r.invalidate()
		r.mu.Unlock()
		srv.Close()
	})
	return f
}

func (f fixture) client(t *testing.T, path string) *mcp.ClientSession {
	c := mcp.NewClient(app, nil)
	cs, e := c.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp" + path, HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	must(t, e)
	t.Cleanup(func() { cs.Close() })
	return cs
}

func (f fixture) start(t *testing.T, svc Service) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		new(agentTunnel).run(ctx, Config{Name: "home", Token: f.device, Relay: f.url, Servers: map[string]Service{"demo": svc}})
	}()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d := f.r.devices["home"]
		return d != nil && d.catalogReady && d.catalogs["demo"] != nil && d.catalogs["demo"].Status == "online"
	})
}

func TestGateway(t *testing.T) {
	ctx := t.Context()
	server := demoServer()
	add := func(name string) {
		server.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, q *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: q.Session.ID()}}}, nil
		})
	}
	add("session")
	upstream := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	defer upstream.CloseClientConnections()
	t.Cleanup(upstream.Close)
	f := setup(t)
	f.start(t, Service{URL: upstream.URL, Timeout: 5 * time.Second, Concurrency: 2})
	cs := f.client(t, "/home/demo")
	list, e := cs.ListTools(ctx, nil)
	must(t, e)
	if len(list.Tools) != 2 {
		t.Fatalf("tools %s", encode(list))
	}
	call := func(c *mcp.ClientSession, n string) string {
		x, e := c.CallTool(ctx, &mcp.CallToolParams{Name: n})
		must(t, e)
		return x.Content[0].(*mcp.TextContent).Text
	}
	if !strings.Contains(call(cs, "greet"), "Hello") {
		t.Fatal("bad tool")
	}
	id := call(cs, "session")
	if id == "" || id == call(f.client(t, ""), "home__demo__session") {
		t.Fatal("session sharing")
	}
	group := f.client(t, "/groups/public")
	l, e := group.ListTools(ctx, nil)
	must(t, e)
	if len(l.Tools) != 1 {
		t.Fatal("group")
	}
	if x, e := group.CallTool(ctx, &mcp.CallToolParams{Name: "home__demo__session"}); e == nil && !x.IsError {
		t.Fatal("unauthorized tool")
	}
	pr, e := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "welcome"})
	must(t, e)
	if len(pr.Messages) != 1 {
		t.Fatal("prompt")
	}
	ls, e := cs.ListResources(ctx, nil)
	must(t, e)
	if len(ls.Resources) != 1 {
		t.Fatal("resource")
	}
	data, e := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: ls.Resources[0].URI})
	must(t, e)
	if data.Contents[0].Text != "Demo guide" {
		t.Fatal("resource content")
	}
	add("dynamic")
	waitFor(t, func() bool { l, e := cs.ListTools(ctx, nil); return e == nil && len(l.Tools) == 3 })
	f.r.mu.Lock()
	f.r.devices["home"].link.stop()
	f.r.mu.Unlock()
	waitFor(t, func() bool {
		l, e := cs.ListTools(ctx, nil)
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d := f.r.devices["home"]
		return e == nil && f.r.joins.Load() >= 2 && len(l.Tools) == 3 && d != nil && d.catalogReady
	})
	if id != call(cs, "session") {
		t.Fatal("upstream restarted after tunnel disconnect")
	}
}

func TestManagement(t *testing.T) {
	f := setup(t)
	post := func(path, key string, status int) {
		req, e := http.NewRequest("POST", f.url+path, nil)
		must(t, e)
		req.Header.Set("Authorization", "Bearer "+key)
		resp, e := http.DefaultClient.Do(req)
		must(t, e)
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
	}
	post("/api", f.key, 401)
	post("/api", f.admin, 404)
	post("/pair", f.admin, 404)
	r := f.r
	orig, e := os.ReadFile(r.path)
	must(t, e)
	for _, bad := range []string{"state: old.json", "---\nadmin: another", "listen: :3002"} {
		must(t, os.WriteFile(r.path, []byte(string(orig)+bad), 0600))
		post("/api/config/reload", f.admin, 400)
	}
	if r.cfg.Admin != digest(f.admin) {
		t.Fatal("lost previous config")
	}
	next := secret()
	must(t, os.WriteFile(r.path, []byte(strings.Replace(string(orig), f.admin, next, 1)), 0600))
	post("/api/config/reload", f.admin, 200)
	post("/api/config/reload", f.admin, 401)
	post("/api/config/reload", next, 200)
	files, e := os.ReadDir(filepath.Dir(r.path))
	must(t, e)
	if len(files) != 1 {
		t.Fatal("unexpected state file")
	}
}

func TestProjectedConfig(t *testing.T) {
	f := setup(t)
	r := f.r
	path := r.path
	orig, e := os.ReadFile(path)
	must(t, e)
	r.path = path + ".link"
	if os.Symlink(path, r.path) != nil {
		t.Skip("symlinks unavailable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go r.watchConfig(ctx, nil, 20*time.Millisecond)
	update := func(s string) {
		must(t, os.WriteFile(path+".new", []byte(s), 0600))
		must(t, os.Symlink(path+".new", path+".next"))
		must(t, os.Rename(path+".next", r.path))
	}
	f.client(t, "")
	f.client(t, "/groups/public")
	update(strings.Replace(string(orig), "public: [home/demo/hello]", "public: [home/demo/other]", 1))
	waitFor(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.views) == 1 && r.views["key:me\x00/mcp"] != nil
	})
	must(t, os.WriteFile(path, []byte(strings.Replace(string(orig), f.key, secret(), 1)), 0600))
	must(t, os.Symlink(path, path+".next"))
	must(t, os.Rename(path+".next", r.path))
	waitFor(t, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.views) == 0 })
}

func TestSSEAndControl(t *testing.T) {
	srv := demoServer()
	upstream := httptest.NewServer(mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	t.Cleanup(upstream.Close)
	f := setup(t)
	f.start(t, Service{URL: upstream.URL, SSE: true, Timeout: 3 * time.Second, Concurrency: 1})
	cs := f.client(t, "/home")
	x, e := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "demo__greet"})
	must(t, e)
	if len(x.Content) != 1 {
		t.Fatal("missing response")
	}
	for action, status := range []string{"stopped", "online"} {
		req, e := http.NewRequest("POST", f.url+"/api/agents/home/servers/demo/"+[]string{"stop", "start"}[action], nil)
		must(t, e)
		req.Header.Set("Authorization", "Bearer "+f.admin)
		resp, e := http.DefaultClient.Do(req)
		must(t, e)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(resp.StatusCode)
		}
		waitFor(t, func() bool {
			f.r.mu.Lock()
			defer f.r.mu.Unlock()
			return f.r.devices["home"].catalogs["demo"].Status == status
		})
	}
}

func TestTimeoutAndProgress(t *testing.T) {
	s := demoServer()
	stopped := make(chan bool, 1)
	s.AddTool(&mcp.Tool{Name: "wait", InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, q *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: q.Params.GetProgressToken(), Progress: 1, Total: 2})
		<-ctx.Done()
		stopped <- true
		return nil, ctx.Err()
	})
	upstream := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	t.Cleanup(upstream.Close)
	f := setup(t)
	f.start(t, Service{URL: upstream.URL, Timeout: 1500 * time.Millisecond, Concurrency: 1})
	progress := make(chan any, 1)
	c := mcp.NewClient(app, &mcp.ClientOptions{ProgressNotificationHandler: func(_ context.Context, q *mcp.ProgressNotificationClientRequest) { progress <- q.Params.ProgressToken }})
	cs, e := c.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp/home/demo", HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	must(t, e)
	defer cs.Close()
	params := &mcp.CallToolParams{Name: "wait"}
	params.SetProgressToken("phase")
	if res, e := cs.CallTool(t.Context(), params); e == nil && !res.IsError {
		t.Fatal("expected timeout")
	}
	select {
	case p := <-progress:
		if p != "phase" {
			t.Fatal(p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing progress")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("missing cancellation")
	}
}

func TestConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("SECRET_TEST", secret())
	for _, text := range []string{"admin: short", "admin: ${SECRET_TEST}\nagents: {home: ${SECRET_TEST}}", "admin: ${SECRET_TEST}\ngroups: {test: [invalid]}", "admin: ${SECRET_TEST}\nunknown: true"} {
		must(t, os.WriteFile(path, []byte(text), 0600))
		if _, e := load(path, "relay"); e == nil {
			t.Fatal("invalid config accepted")
		}
	}
	if allowed([]string{"*/*/*"}, "d", "s", "@resources") {
		t.Fatal("implicit resources")
	}
}

func TestNotifications(t *testing.T) {
	ctx := t.Context()
	s := mcp.NewServer(app, &mcp.ServerOptions{
		SubscribeHandler:   func(context.Context, *mcp.SubscribeRequest) error { return nil },
		UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil },
	})
	s.AddResource(&mcp.Resource{URI: "demo://news", Name: "news"}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) { return nil, denied })
	upstream := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	t.Cleanup(upstream.Close)
	f := setup(t)
	f.start(t, Service{URL: upstream.URL, Timeout: 4 * time.Second, Concurrency: 1})
	updates := make(chan string, 8)
	changes := make(chan bool, 8)
	c := mcp.NewClient(app, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, r *mcp.ResourceUpdatedNotificationRequest) { updates <- r.Params.URI },
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changes <- true },
	})
	cs, e := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp/home/demo", HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	must(t, e)
	defer cs.Close()
	uri := "gateway://home/demo/demo://news"
	must(t, cs.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
	must(t, s.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: "demo://news"}))
	select {
	case u := <-updates:
		if u != uri {
			t.Fatal(u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no resource notification")
	}
	must(t, cs.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: uri}))
	s.AddTool(&mcp.Tool{Name: "new", InputSchema: map[string]any{"type": "object"}}, nil)
	select {
	case <-changes:
	case <-time.After(3 * time.Second):
		t.Fatal("no catalog notification")
	}
}

func BenchmarkToolRoute(b *testing.B) {
	catalog := &Catalog{Status: "online"}
	for i := range 1000 {
		catalog.Tools = append(catalog.Tools, &mcp.Tool{Name: fmt.Sprintf("tool%d", i)})
	}
	r := &Relay{devices: map[string]*device{"home": {link: &Peer{}, catalogs: map[string]*Catalog{"test": catalog}}}}
	v := &view{r: r, grants: []string{"home/test/*"}}
	v.resolve("tools/list", "")
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := v.resolve("tools/call", "home__test__tool999"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCallbacks(t *testing.T) {
	ctx := t.Context()
	upstream := demoServer()
	upstream.AddTool(&mcp.Tool{Name: "ask", InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, q *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		message, e := q.Session.CreateMessage(ctx, &mcp.CreateMessageParams{MaxTokens: 8, Messages: []*mcp.SamplingMessage{{Role: "user", Content: &mcp.TextContent{Text: "test"}}}})
		if e != nil {
			return nil, e
		}
		result, e := q.Session.Elicit(ctx, &mcp.ElicitParams{Mode: "form", Message: "Test only", RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{}}})
		if e != nil {
			return nil, e
		}
		return &mcp.CallToolResult{Content: []mcp.Content{message.Content, &mcp.TextContent{Text: result.Action}}}, nil
	})
	server := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, nil))
	t.Cleanup(server.Close)
	f := setup(t)
	f.start(t, Service{URL: server.URL, Timeout: 5 * time.Second, Concurrency: 1, Callbacks: true})
	client := mcp.NewClient(app, &mcp.ClientOptions{
		CreateMessageHandler: func(context.Context, *mcp.CreateMessageRequest) (*mcp.CreateMessageResult, error) {
			return &mcp.CreateMessageResult{Content: &mcp.TextContent{Text: "sample"}, Model: "mock", Role: "assistant"}, nil
		},
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	cs, e := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp/home/demo", HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	must(t, e)
	defer cs.Close()
	result, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: "ask"})
	must(t, e)
	if len(result.Content) != 2 || result.Content[1].(*mcp.TextContent).Text != "decline" {
		t.Fatalf("callback failed %s", encode(result))
	}
}

func TestAutomaticNegotiation(t *testing.T) {
	ctx := t.Context()
	srv := demoServer()
	upstream := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	t.Cleanup(upstream.Close)
	f := setup(t)
	f.start(t, Service{URL: upstream.URL, Timeout: 4 * time.Second, Concurrency: 1})
	cs, e := mcp.NewClient(app, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp", HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, nil)
	must(t, e)
	if got := cs.InitializeResult().ProtocolVersion; got != "2025-11-25" {
		t.Fatalf("unexpected negotiated protocol %s", got)
	}
	defer cs.Close()
	l, e := cs.ListTools(ctx, nil)
	must(t, e)
	if len(l.Tools) != 1 {
		t.Fatalf("unexpected tools: %s", encode(l))
	}
	result, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: "home__demo__greet"})
	must(t, e)
	if result.IsError {
		t.Fatal("call failed")
	}
}
