package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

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
