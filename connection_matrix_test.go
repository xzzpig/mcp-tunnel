//go:build !agentonly && !relayonly

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Stall the first handshake at either network boundary. Later attempts use
// the real SDK handler so restart must complete a new handshake and discovery.
func TestConnectionLifecycleMatrix(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		for _, action := range []string{"stop", "restart", "reload", "timeout"} {
			t.Run(method+"/"+action, func(t *testing.T) {
				srv := demoServer()
				real := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
				entered, aborted, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
				var once atomic.Bool
				up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == method && once.CompareAndSwap(false, true) {
						io.Copy(io.Discard, r.Body)
						close(entered)
						select {
						case <-release:
						case <-r.Context().Done():
							close(aborted)
						}
						return
					}
					real.ServeHTTP(w, r)
				}))
				defer up.Close()
				ctx, cancel := context.WithCancel(t.Context())
				w := onlineWorker()
				w.cfg.URL = up.URL
				w.control = make(chan string, 1)
				w.dirty = make(chan struct{}, 1)
				w.publish(&Catalog{Status: "starting"})
				if action == "timeout" {
					w.cfg.Timeout = 300 * time.Millisecond
				}
				done := make(chan struct{})
				go func() { defer close(done); w.run(ctx) }()
				defer func() { close(release); cancel(); <-done }()
				select {
				case <-entered:
				case <-time.After(2 * time.Second):
					t.Fatal("handshake did not start")
				}
				want := "offline"
				switch action {
				case "reload":
					cancel() // runAgent cancels the previous generation on reload.
				case "stop", "restart":
					want = "stopped"
					if action == "restart" {
						want = "online"
					}
					_, err := w.agent.handle(ctx, Frame{Kind: "control", Service: w.name, Method: action})
					must(t, err)
				}
				deadline := time.After(2 * time.Second)
				select {
				case <-aborted:
				case <-deadline:
					t.Fatal("HTTP request survived cancellation")
				}
				if action == "reload" {
					select {
					case <-done:
					case <-deadline:
						t.Fatal("old worker blocked reload")
					}
					return
				}
				for w.info.Load().Status != want {
					select {
					case <-deadline:
						t.Fatalf("want %s, got %s", want, w.info.Load().Status)
					case <-time.After(10 * time.Millisecond):
					}
				}
			})
		}
	}
}

func TestAgentReloadDuringSSEHandshake(t *testing.T) {
	f := setup(t)
	srv := demoServer()
	real := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stuck" && (r.Method == "GET" || r.Method == "DELETE") {
			if r.Method == "GET" {
				close(entered)
			}
			select {
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		real.ServeHTTP(w, r)
	}))
	defer up.Close()
	path := filepath.Join(t.TempDir(), "agent.json")
	update := func(suffix string) {
		data := encode(map[string]any{"relay": f.url, "token": f.device, "name": "home", "mcpServers": map[string]any{"demo": map[string]string{"type": "http", "url": up.URL + suffix}}})
		must(t, os.WriteFile(path+".new", data, 0600))
		must(t, os.Rename(path+".new", path))
	}
	update("/stuck")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- watchAgent(ctx, path, 25*time.Millisecond) }()
	defer func() { close(release); cancel(); must(t, <-done) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("SSE not attempted")
	}
	update("/healthy")
	deadline := time.After(3 * time.Second)
	for {
		f.r.mu.Lock()
		d := f.r.devices["home"]
		online := d != nil && d.catalogReady && d.catalogs["demo"] != nil && d.catalogs["demo"].Status == "online"
		f.r.mu.Unlock()
		if online {
			return
		}
		select {
		case <-deadline:
			t.Fatal("blocked GET prevented hot reload")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestAgentReloadSubscriptions(t *testing.T) {
	for _, change := range []string{"other-service", "remove-subscribed-service", "offline-reload"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t)
			server := mcp.NewServer(app, &mcp.ServerOptions{
				SubscribeHandler:   func(context.Context, *mcp.SubscribeRequest) error { return nil },
				UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil },
			})
			server.AddResource(&mcp.Resource{URI: "demo://news", Name: "news"}, nil)
			up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
			defer up.Close()
			path := filepath.Join(t.TempDir(), "agent.json")
			services := map[string]any{"demo": map[string]any{"url": up.URL, "type": "http"}, "other": map[string]any{"url": up.URL, "type": "http"}}
			token := f.device
			write := func() {
				data := encode(map[string]any{"relay": f.url, "name": "home", "token": token, "mcpServers": services})
				must(t, os.WriteFile(path+".new", data, 0600))
				must(t, os.Rename(path+".new", path))
			}
			write()
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- watchAgent(ctx, path, 25*time.Millisecond) }()
			defer func() { cancel(); must(t, <-done) }()
			ready := func(joins int64) {
				waitFor(t, func() bool {
					f.r.mu.Lock()
					defer f.r.mu.Unlock()
					d := f.r.devices["home"]
					if f.r.joins.Load() < joins || d == nil || !d.catalogReady || len(d.catalogs) != len(services) {
						return false
					}
					for name := range services {
						if c := d.catalogs[name]; c == nil || c.Status != "online" {
							return false
						}
					}
					return true
				})
			}
			ready(1)
			const uri = "gateway://home/demo/demo://news"
			other := f.client(t, "/home/demo")
			must(t, other.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
			must(t, other.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: uri}))
			sub := f.client(t, "/home/demo")
			must(t, sub.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
			if change == "other-service" {
				services["other"].(map[string]any)["tunnel"] = map[string]int{"concurrency": 2}
			} else {
				delete(services, "demo")
			}
			if change == "offline-reload" {
				// An intermediate configuration cannot connect. No worker for demo
				// remains to retry the notification after credentials recover.
				token = secret()
				write()
				waitFor(t, func() bool {
					f.r.mu.Lock()
					defer f.r.mu.Unlock()
					return f.r.devices["home"] == nil
				})
				token = f.device
			}
			write()
			ready(2)
			closed := make(chan struct{})
			go func() { sub.Wait(); close(closed) }()
			select {
			case <-closed:
			case <-time.After(7 * time.Second):
				t.Fatal("subscribed downstream survived Agent reload")
			}
			_, err := other.ListResources(ctx, nil)
			must(t, err)
			if change == "other-service" {
				must(t, f.client(t, "/home/demo").Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
			}
		})
	}
}

type handshakeRecorder struct {
	*httptest.ResponseRecorder
	beforeReply func()
}

func (r handshakeRecorder) WriteHeader(status int) {
	r.beforeReply()
	r.ResponseRecorder.WriteHeader(status)
}

func TestDuplicateDevice(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dial := func(key string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.url, "http")+"/ws/home",
			&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + key}}})
	}
	expectRejection := func(key string, status int) {
		t.Helper()
		conn, res, err := dial(key)
		if conn != nil {
			conn.CloseNow()
		}
		if err == nil || res == nil || res.StatusCode != status {
			t.Fatalf("expected HTTP %d, got %v", status, err)
		}
	}
	// Probe while Accept is still writing a failed handshake. Once it returns,
	// the name must be free for the concurrent valid attempts below.
	req := httptest.NewRequest("GET", "/ws/home", nil)
	req.Header.Set("Authorization", "Bearer "+f.device)
	rec := handshakeRecorder{httptest.NewRecorder(), func() {
		expectRejection(f.device, http.StatusConflict)
		expectRejection(secret(), http.StatusUnauthorized)
	}}
	f.r.handler().ServeHTTP(rec, req)
	if rec.Code < 400 || rec.Code == http.StatusConflict {
		t.Fatal("expected malformed handshake rejection", rec.Code)
	}

	const attempts = 8
	results := make(chan int, attempts)
	start := make(chan struct{})
	for range attempts {
		go func() {
			<-start
			conn, res, err := dial(f.device)
			if err == nil {
				defer conn.CloseNow()
				results <- http.StatusSwitchingProtocols
				<-ctx.Done()
			} else if res != nil {
				results <- res.StatusCode
			} else {
				results <- 0
			}
		}()
	}
	close(start)
	status := map[int]int{}
	for range attempts {
		status[<-results]++
	}
	if status[101] != 1 || status[409] != attempts-1 {
		t.Fatal(status)
	}
	expectRejection(f.device, http.StatusConflict)
	expectRejection(secret(), http.StatusUnauthorized)
}

func TestDuplicateAgentRetry(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.url, "http")+"/ws/home",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + f.device}}})
	must(t, err)
	defer conn.CloseNow()

	// Count completed rejections on the second Agent's route to the same Relay.
	handler := f.r.handler()
	var rejected atomic.Int32
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
		rejected.Add(1)
	}))
	defer relay.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		new(agentTunnel).run(ctx, Config{Name: "home", Token: f.device, Relay: relay.URL})
	}()
	defer func() { cancel(); <-done }()
	waitFor(t, func() bool { return rejected.Load() > 0 })
	// The original tunnel can still publish after the rejected attempt.
	must(t, wsjson.Write(ctx, conn, Frame{Kind: "catalog-ready"}))
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d := f.r.devices["home"]
		return d != nil && d.catalogReady && f.r.joins.Load() == 1
	})
	conn.CloseNow()
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d := f.r.devices["home"]
		return d != nil && d.catalogReady && f.r.joins.Load() == 2
	})
}
