//go:build !agentonly && !relayonly

package main

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDiscoveryFailureDuringCall(t *testing.T) {
	for _, action := range []string{"refresh", "start", "stop", "restart"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			started, finish := make(chan struct{}), make(chan struct{})
			cancelled := make(chan struct{})
			var fail atomic.Bool
			blocked := make(chan struct{}, 1)
			discoveryCanceled := make(chan struct{})
			unblock := make(chan struct{})
			srv := demoServer()
			srv.AddTool(&mcp.Tool{Name: "long", InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				close(started)
				select {
				case <-ctx.Done():
					close(cancelled)
					return nil, ctx.Err()
				case <-finish:
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil
				}
			})
			srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, m string, r mcp.Request) (mcp.Result, error) {
					if m == "tools/list" && fail.Swap(false) {
						if action != "refresh" {
							blocked <- struct{}{}
							select {
							case <-ctx.Done():
								close(discoveryCanceled)
								return nil, ctx.Err()
							case <-unblock:
								return nil, errors.New("test cleanup")
							}
						}
						return nil, errors.New("discovery temporarily unavailable")
					}
					return next(ctx, m, r)
				}
			})
			up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
			defer up.Close()
			defer close(unblock)
			defer closeIfRunning(action, finish)
			w := onlineWorker()
			w.cfg.URL = up.URL
			w.dirty = make(chan struct{}, 1)
			w.control = make(chan string, 1)
			w.publish(&Catalog{Status: "starting"})
			done := make(chan struct{})
			go func() { defer close(done); w.run(ctx) }()
			defer func() { cancel(); <-done }()
			waitFor(t, func() bool { return w.info.Load().Status == "online" })
			result := make(chan error, 1)
			go func() {
				out, err := w.agent.handle(ctx, Frame{Kind: "call", Session: "a", Service: w.name, Method: "tools/call", Data: encode(mcp.CallToolParams{Name: "long"})})
				if err == nil && !strings.Contains(string(encode(out)), "done") {
					err = errors.New("unexpected tool response")
				}
				result <- err
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			startedControl := time.Now()
			fail.Store(true)
			w.changed()
			if action == "refresh" {
				waitFor(t, func() bool { return w.info.Load().Status == "offline" })
				close(finish)
			} else {
				select {
				case <-blocked:
				case <-ctx.Done():
					t.Fatal("refresh never blocked")
				}
				_, err := w.agent.handle(ctx, Frame{Kind: "control", Service: w.name, Method: action})
				must(t, err)
				if action == "start" {
					// Consuming a second start proves the first was processed.
					select {
					case w.control <- "start":
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
					waitFor(t, func() bool { return len(w.control) == 0 })
					w.mu.Lock()
					session := w.sessions["a"]
					w.mu.Unlock()
					if session == nil || session.life.Err() != nil {
						t.Fatal("start dropped the running session")
					}
					close(finish)
				}
			}
			select {
			case err := <-result:
				if action == "refresh" || action == "start" {
					must(t, err)
				} else if err == nil {
					t.Fatal("explicit control left call running")
				} else {
					select {
					case <-cancelled:
					case <-time.After(time.Second):
						t.Fatal("upstream did not receive cancellation")
					}
				}
			case <-time.After(3 * time.Second):
				t.Fatal("call did not finish")
			}
			if action != "refresh" && action != "start" {
				want := "stopped"
				if action == "restart" {
					want = "online"
				}
				waitFor(t, func() bool { return w.info.Load().Status == want })
				select {
				case <-discoveryCanceled:
				default:
					t.Fatal("blocked discovery did not receive cancellation")
				}
				if time.Since(startedControl) > 3*time.Second {
					t.Fatal("control blocked on discovery cleanup")
				}
			}
		})
	}
}

func closeIfRunning(action string, finish chan struct{}) {
	if action != "refresh" && action != "start" {
		close(finish)
	}
}

func TestSubscriptionIdleAndReconciliation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	srv := mcp.NewServer(app, &mcp.ServerOptions{SubscribeHandler: func(context.Context, *mcp.SubscribeRequest) error { return nil }, UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil }})
	srv.AddResource(&mcp.Resource{URI: "demo://news", Name: "news"}, nil)
	up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	defer up.Close()
	w := onlineWorker()
	defer w.clear(clearAll)
	w.cfg.URL = up.URL
	f := setup(t)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.url, "http")+"/ws/home", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + f.device}}})
	must(t, err)
	defer conn.CloseNow()
	p := peer(ctx, conn)
	w.agent.link.Store(p)
	events := make(chan string, 2)
	go p.run(w.agent.handle)
	must(t, p.send(Frame{Kind: "catalog", Service: "demo", Data: encode(&Catalog{Status: "online", Resources: []*mcp.Resource{{URI: "demo://news", Name: "news"}}})}))
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d := f.r.devices["home"]
		return d != nil && d.catalogs["demo"] != nil
	})
	client := mcp.NewClient(app, &mcp.ClientOptions{ResourceUpdatedHandler: func(_ context.Context, q *mcp.ResourceUpdatedNotificationRequest) { events <- q.Params.URI }})
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp/home/demo", HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	must(t, err)
	defer cs.Close()
	uri := "gateway://home/demo/demo://news"
	must(t, cs.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
	expire := func() {
		w.mu.Lock()
		for _, s := range w.sessions {
			s.last = time.Now().Add(-21 * time.Minute)
		}
		w.mu.Unlock()
		w.clear(clearIdle)
	}
	expire()
	w.checkSessions(p, false)
	must(t, srv.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: "demo://news"}))
	select {
	case u := <-events:
		if u != uri {
			t.Fatal(u)
		}
	case <-ctx.Done():
		t.Fatal("idle subscriber lost")
	}
	must(t, cs.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: uri}))
	expire()
	empty := func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.sessions) == 0 }
	if !empty() {
		t.Fatal("unsubscribed session still pinned")
	}
	// Simulate a release lost while offline. No downstream binding exists.
	_, err = w.agent.handle(ctx, Frame{Kind: "call", Session: "orphan", Service: w.name, Method: "resources/subscribe", Data: encode(mcp.SubscribeParams{URI: "demo://news"})})
	must(t, err)
	w.checkSessions(p, false)
	waitFor(t, empty)

	// The upstream can disappear while the Agent has no tunnel to report it on.
	must(t, cs.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
	w.agent.link.Store(nil)
	w.mu.Lock()
	var upstream *mcp.ClientSession
	var key subscriptionKey
	for id, session := range w.sessions {
		key = subscriptionKey{w.name, id}
		upstream = session.client
	}
	w.mu.Unlock()
	if upstream == nil {
		t.Fatal("missing subscribed session")
	}
	must(t, upstream.Close())
	waitFor(t, func() bool {
		_, ok := w.agent.lostSubs.Load(key)
		return ok
	})
	w.agent.link.Store(p)
	w.agent.replayLosses(p)
	waitFor(t, func() bool {
		found := false
		f.r.bindings.Range(func(_, _ any) bool { found = true; return false })
		return !found
	})
}

// A fresh Relay has no bindings and cannot send releases for old clients.
// TestGateway covers reconnecting to the same Relay with bindings intact.
func TestRelayRestartReleasesOrdinarySession(t *testing.T) {
	srv := demoServer()
	up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	t.Cleanup(up.Close)
	f := setup(t)
	next, err := newRelay(t.Context(), f.r.path)
	must(t, err)
	t.Cleanup(func() {
		next.mu.Lock()
		defer next.mu.Unlock()
		views := maps.Clone(next.views)
		next.invalidate()
		for _, v := range views {
			select {
			case <-v.done:
			default:
				t.Error("second Relay did not signal its view watcher to stop")
			}
		}
	})
	before, after := f.r.handler(), next.handler()
	var restarted atomic.Bool
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if restarted.Load() {
			after.ServeHTTP(w, r)
		} else {
			before.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(endpoint.Close)
	f.url = endpoint.URL
	f.start(t, Service{URL: up.URL, Timeout: 4 * time.Second, Concurrency: 2})
	call := func() {
		result, err := f.client(t, "/home/demo").CallTool(t.Context(), &mcp.CallToolParams{Name: "greet"})
		must(t, err)
		if result.IsError {
			t.Fatal(result)
		}
	}
	call()
	count := func() int {
		n := 0
		for range srv.Sessions() {
			n++
		}
		return n
	}
	if count() != 2 {
		t.Fatal("expected discovery and ordinary sessions")
	}
	restarted.Store(true)
	f.r.mu.Lock()
	f.r.devices["home"].link.stop()
	f.r.mu.Unlock()
	waitFor(t, func() bool {
		next.mu.Lock()
		defer next.mu.Unlock()
		d := next.devices["home"]
		return d != nil && d.catalogReady
	})
	// Only discovery should remain, even with the old client still open.
	waitFor(t, func() bool { return count() == 1 })
	call()
}
