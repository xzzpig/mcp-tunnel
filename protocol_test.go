//go:build !agentonly && !relayonly

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func serveUpstream(t *testing.T, s *mcp.Server) fixture {
	up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	t.Cleanup(up.Close)
	f := setup(t)
	f.start(t, Service{URL: up.URL, Timeout: 4 * time.Second, Concurrency: 3})
	return f
}

func TestResourceRoundTrip(t *testing.T) {
	ctx := t.Context()
	s := demoServer()
	s.AddTool(&mcp.Tool{Name: "link", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ResourceLink{Name: "guide", URI: "demo://guide"}}}, nil
	})
	s.AddPrompt(&mcp.Prompt{Name: "embed"}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "demo://guide", Text: "guide"}}}}}, nil
	})
	cs := serveUpstream(t, s).client(t, "/home/demo")
	x, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "link"})
	must(t, err)
	y, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "embed"})
	must(t, err)
	for _, uri := range []string{x.Content[0].(*mcp.ResourceLink).URI, y.Messages[0].Content.(*mcp.EmbeddedResource).Resource.URI} {
		data, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		must(t, err)
		if data.Contents[0].URI != uri || data.Contents[0].Text != "Demo guide" {
			t.Fatal(uri)
		}
	}
}

func TestPromptCollision(t *testing.T) {
	cat := func(name string) *Catalog { return &Catalog{Status: "online", Prompts: []*mcp.Prompt{{Name: name}}} }
	r := &Relay{devices: map[string]*device{"home": {link: &Peer{}, catalogs: map[string]*Catalog{"a": cat("b__c"), "a__b": cat("c")}}}}
	v := view{r: r, device: "home", grants: []string{"home/*/@prompts"}}
	for _, m := range []string{"prompts/list", "prompts/get"} {
		if _, _, err := v.resolve(m, "a__b__c"); err == nil || !strings.Contains(err.Error(), "collision") {
			t.Fatal(m, err)
		}
	}
}

func TestSubscriptionIsolation(t *testing.T) {
	t.Run("baseline", func(t *testing.T) { testSubscriptions(t, "2025-11-25") })
	t.Run("subscriptions-listen", func(t *testing.T) { testSubscriptions(t, "2026-07-28") })
}

func testSubscriptions(t *testing.T, version string) {
	ctx := t.Context()
	s := mcp.NewServer(app, &mcp.ServerOptions{SubscribeHandler: func(context.Context, *mcp.SubscribeRequest) error { return nil }, UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil }})
	s.AddResource(&mcp.Resource{URI: "demo://news", Name: "news"}, nil)
	f := serveUpstream(t, s)
	uri := "gateway://home/demo/demo://news"
	events := make(chan int, 8)
	changed := make(chan int, 16)
	var first *mcp.ClientSession
	for i := range 2 {
		c := mcp.NewClient(app, &mcp.ClientOptions{
			ResourceUpdatedHandler: func(_ context.Context, r *mcp.ResourceUpdatedNotificationRequest) {
				if r.Params.URI != uri || r.Params.Meta[recipientKey] != nil {
					events <- 99
					return
				}
				events <- i
			},
			ResourceListChangedHandler: func(context.Context, *mcp.ResourceListChangedRequest) { changed <- i },
		})
		acks := make(chan struct{}, 2)
		c.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, m string, q mcp.Request) (mcp.Result, error) {
				if m == "notifications/subscriptions/acknowledged" {
					acks <- struct{}{}
				}
				return next(ctx, m, q)
			}
		})
		cs, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp/home/demo", HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, &mcp.ClientSessionOptions{ProtocolVersion: version})
		must(t, err)
		defer cs.Close()
		if negotiated := cs.InitializeResult().ProtocolVersion; negotiated != version {
			t.Fatalf("requested %s, negotiated %s", version, negotiated)
		}
		if i == 0 {
			first = cs
		}
		must(t, cs.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
		if version == "2026-07-28" {
			// Connect and Subscribe each start a background listen stream.
			for range 2 {
				select {
				case <-acks:
				case <-time.After(3 * time.Second):
					t.Fatal("missing listen acknowledgement")
				}
			}
		}
	}
	must(t, s.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: "demo://news"}))
	got := map[int]int{}
	for range 2 {
		select {
		case i := <-events:
			got[i]++
		case <-time.After(3 * time.Second):
			t.Fatal("missing notification")
		}
	}
	if got[0] != 1 || got[1] != 1 {
		t.Fatal(got)
	}
	select {
	case i := <-events:
		t.Fatal("duplicate", i)
	case <-time.After(200 * time.Millisecond):
	}
	for len(changed) > 0 {
		<-changed
	}
	const tmpl = "demo://doc/{id}"
	for _, name := range []string{"doc", "renamed", ""} {
		if name == "" {
			s.RemoveResourceTemplates(tmpl)
		} else {
			s.AddResourceTemplate(&mcp.ResourceTemplate{Name: name, URITemplate: tmpl}, nil)
		}
		pending := map[int]bool{0: true, 1: true}
		deadline := time.After(3 * time.Second)
		for len(pending) > 0 {
			select {
			case subscriber := <-changed:
				delete(pending, subscriber)
			case <-deadline:
				t.Fatalf("template %q: missing notifications %v", name, pending)
			}
		}
		list, err := first.ListResourceTemplates(ctx, nil)
		must(t, err)
		templates := list.ResourceTemplates
		if name == "" {
			if len(templates) != 0 {
				t.Fatal("template still listed after removal")
			}
		} else if len(templates) != 1 || templates[0].Name != name || templates[0].URITemplate != "gateway://home/demo/"+tmpl {
			t.Fatalf("unexpected template list for %q: %s", name, encode(list))
		}
	}
	if version == "2026-07-28" {
		must(t, first.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: uri}))
		waitFor(t, func() bool {
			count := 0
			f.r.bindings.Range(func(_, _ any) bool { count++; return true })
			return count == 1
		})
		must(t, s.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: "demo://news"}))
		select {
		case i := <-events:
			if i != 1 {
				t.Fatal("wrong recipient", i)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("remaining listener lost")
		}
	}
}

func TestTemplateDiscoveryFailure(t *testing.T) {
	s := demoServer()
	s.AddResourceTemplate(&mcp.ResourceTemplate{Name: "doc", URITemplate: "demo://doc/{id}"}, nil)
	var code atomic.Int64
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, m string, r mcp.Request) (mcp.Result, error) {
			if m == "resources/templates/list" && code.Load() != 0 {
				return nil, &jsonrpc.Error{Code: code.Load(), Message: "failure"}
			}
			return next(ctx, m, r)
		}
	})
	up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	defer up.Close()
	w := onlineWorker()
	w.cfg.URL = up.URL
	cs, err := w.connect(t.Context(), "")
	must(t, err)
	defer cs.Close()
	for _, test := range []struct {
		code int64
		want int
	}{{0, 1}, {-32603, 1}, {jsonrpc.CodeMethodNotFound, 0}} {
		code.Store(test.code)
		must(t, w.refresh(t.Context(), cs))
		if len(w.info.Load().Templates) != test.want {
			t.Fatal(test)
		}
	}
}

func resourceView(c *Catalog) *view {
	return &view{r: &Relay{devices: map[string]*device{
		"home": {link: &Peer{}, catalogs: map[string]*Catalog{"demo": c}},
	}}, grants: []string{"home/demo/@resources"}}
}

func TestResourceRouting(t *testing.T) {
	c := &Catalog{Status: "online", Resources: []*mcp.Resource{{URI: "demo://static"}}, Templates: []*mcp.ResourceTemplate{{URITemplate: "demo://{id}"}}}
	v := resourceView(c)
	const prefix = "gateway://home/demo/"
	list, _, err := v.resolve("resources/list", "")
	must(t, err)
	templates, _, err := v.resolve("resources/templates/list", "")
	must(t, err)
	if list.(*mcp.ListResourcesResult).Resources[0].URI != prefix+"demo://static" ||
		templates.(*mcp.ListResourceTemplatesResult).ResourceTemplates[0].URITemplate != prefix+"demo://{id}" ||
		c.Resources[0].URI != "demo://static" || c.Templates[0].URITemplate != "demo://{id}" {
		t.Fatal("expected prefixed copies and unchanged upstream catalog")
	}
	for _, method := range []string{"resources/read", "resources/subscribe", "resources/unsubscribe"} {
		const uri = prefix + "demo://42"
		_, dst, err := v.resolve(method, uri)
		must(t, err)
		if dst.original != "demo://42" || dst.link != v.r.devices["home"].link {
			t.Fatal(method, dst)
		}
		for _, change := range []func(*view){
			func(w *view) { w.device = "other" }, func(w *view) { w.service = "other" },
			func(w *view) { w.grants = nil }, func(w *view) { w.group = "restricted" },
			func(w *view) { w.r.devices["home"].catalogs["demo"].Status = "offline" },
		} {
			w := resourceView(&Catalog{Status: "online"})
			change(w)
			if _, _, err := w.resolve(method, uri); err != denied {
				t.Fatalf("%s expected denial, got %v", method, err)
			}
		}
	}
}

func BenchmarkResourceRead(b *testing.B) {
	c := &Catalog{Status: "online"}
	for range 1000 {
		c.Resources = append(c.Resources, &mcp.Resource{URI: "demo://static"})
		c.Templates = append(c.Templates, &mcp.ResourceTemplate{URITemplate: "demo://{id}"})
	}
	v := resourceView(c)
	for b.Loop() {
		if _, _, err := v.resolve("resources/read", "gateway://home/demo/demo://42"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestTemplateTimeoutPublishesOtherChanges(t *testing.T) {
	s := demoServer()
	s.AddResourceTemplate(&mcp.ResourceTemplate{Name: "doc", URITemplate: "demo://doc/{id}"}, nil)
	var stall atomic.Bool
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "resources/templates/list" && stall.Load() {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return next(ctx, method, req)
		}
	})
	up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	defer up.Close()
	w := onlineWorker()
	w.cfg.URL = up.URL
	w.cfg.Timeout = time.Second
	cs, err := w.connect(t.Context(), "")
	must(t, err)
	defer cs.Close()
	must(t, w.refresh(t.Context(), cs))
	stall.Store(true)
	s.RemoveTools("hello")
	must(t, w.refresh(t.Context(), cs))
	cat := w.info.Load()
	if cat.Status != "online" || len(cat.Tools) != 0 || len(cat.Templates) != 1 || cat.Templates[0].Name != "doc" {
		t.Fatalf("expected tool removal with previous template retained: %s", encode(cat))
	}
}

func TestUpstreamSubscriptionLoss(t *testing.T) {
	ctx := t.Context()
	upstream := make(chan *mcp.ServerSession, 3)
	s := mcp.NewServer(app, &mcp.ServerOptions{
		SubscribeHandler:   func(_ context.Context, q *mcp.SubscribeRequest) error { upstream <- q.Session; return nil },
		UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil },
	})
	s.AddResource(&mcp.Resource{URI: "demo://news", Name: "news"}, nil)
	f := serveUpstream(t, s)
	const uri = "gateway://home/demo/demo://news"
	events := make(chan int, 8)
	subscribe := func(n int) *mcp.ClientSession {
		c := mcp.NewClient(app, &mcp.ClientOptions{ResourceUpdatedHandler: func(_ context.Context, q *mcp.ResourceUpdatedNotificationRequest) {
			if q.Params.URI == uri {
				events <- n
			}
		}})
		cs, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp/home/demo", HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
		must(t, err)
		t.Cleanup(func() { cs.Close() })
		must(t, cs.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
		return cs
	}
	first := subscribe(1)
	lost := <-upstream
	subscribe(2)
	must(t, lost.Close())
	closed := make(chan struct{})
	go func() { first.Wait(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(6 * time.Second):
		t.Fatal("downstream session survived loss of subscribed upstream")
	}
	subscribe(3)
	must(t, s.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: "demo://news"}))
	want := map[int]bool{2: true, 3: true}
	for len(want) > 0 {
		select {
		case n := <-events:
			if !want[n] {
				t.Fatalf("unexpected subscriber %d", n)
			}
			delete(want, n)
		case <-time.After(3 * time.Second):
			t.Fatalf("missing notifications for %v", want)
		}
	}
}

func TestControlSubscriptionLoss(t *testing.T) {
	for _, action := range []string{"stop", "restart"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			s := mcp.NewServer(app, &mcp.ServerOptions{
				SubscribeHandler:   func(context.Context, *mcp.SubscribeRequest) error { return nil },
				UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil },
			})
			s.AddResource(&mcp.Resource{URI: "demo://news", Name: "news"}, nil)
			f := serveUpstream(t, s)
			const uri = "gateway://home/demo/demo://news"
			control := func(op string) {
				t.Helper()
				req, err := http.NewRequestWithContext(ctx, "POST", f.url+"/api/agents/home/servers/demo/"+op, nil)
				must(t, err)
				req.Header.Set("Authorization", "Bearer "+f.admin)
				resp, err := http.DefaultClient.Do(req)
				must(t, err)
				resp.Body.Close()
				if resp.StatusCode != 200 {
					t.Fatal(op, resp.Status)
				}
			}
			waitStatus := func(status string) {
				waitFor(t, func() bool {
					f.r.mu.Lock()
					defer f.r.mu.Unlock()
					return f.r.devices["home"].catalogs["demo"].Status == status
				})
			}
			// A former subscriber must keep its downstream session.
			other := f.client(t, "/home/demo")
			must(t, other.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
			must(t, other.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: uri}))
			first := f.client(t, "/home/demo")
			must(t, first.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
			control(action)
			closed := make(chan struct{})
			go func() { first.Wait(); close(closed) }()
			select {
			case <-closed:
			case <-time.After(7 * time.Second):
				t.Fatal("subscribed downstream stayed open after", action)
			}
			if action == "stop" {
				waitStatus("stopped")
				control("start")
			}
			waitStatus("online")
			must(t, other.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
			events := make(chan string, 1)
			c := mcp.NewClient(app, &mcp.ClientOptions{ResourceUpdatedHandler: func(_ context.Context, q *mcp.ResourceUpdatedNotificationRequest) { events <- q.Params.URI }})
			fresh, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp/home/demo", HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
			must(t, err)
			defer fresh.Close()
			must(t, fresh.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
			must(t, s.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: "demo://news"}))
			select {
			case got := <-events:
				if got != uri {
					t.Fatal(got)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no notification after resubscribing")
			}
		})
	}
}
