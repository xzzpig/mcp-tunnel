//go:build !agentonly && !relayonly

package main

import (
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type slowWriter struct {
	*httptest.ResponseRecorder
	entered, resume chan struct{}
}

func (w slowWriter) Write(b []byte) (int, error) {
	close(w.entered)
	<-w.resume
	return w.ResponseRecorder.Write(b)
}

func TestSlowAdminReader(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/api", "/api/tools", "/metrics"} {
		w := slowWriter{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+f.admin)
		done := make(chan struct{})
		go func() { defer close(done); f.r.api(w, req) }()
		<-w.entered
		free := f.r.mu.TryLock()
		if free {
			f.r.mu.Unlock()
		}
		close(w.resume)
		<-done
		if !free {
			t.Errorf("%s blocked Relay", path)
		}
	}
}

func TestExactArguments(t *testing.T) {
	server := demoServer()
	server.AddTool(&mcp.Tool{Name: "echo", InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, q *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(q.Params.Arguments)}}}, nil
	})
	up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	t.Cleanup(up.Close)
	f := setup(t)
	f.start(t, Service{URL: up.URL, Timeout: 4 * time.Second, Concurrency: 2})
	const args = `{"ids":[9007199254740993,18446744073709551615]}`
	result, err := f.client(t, "/home/demo").CallTool(t.Context(), &mcp.CallToolParams{Name: "echo", Arguments: json.RawMessage(args)})
	must(t, err)
	if got := result.Content[0].(*mcp.TextContent).Text; got != args {
		t.Fatal(got)
	}
}

func onlineWorker() *worker {
	a := &Agent{agentTunnel: new(agentTunnel), services: map[string]*worker{}}
	w := &worker{agent: a, name: "demo", sessions: map[string]*localSession{}, slots: make(chan struct{}, 1), cfg: Service{Timeout: time.Minute}}
	a.services[w.name] = w
	w.publish(&Catalog{Status: "online"})
	return w
}

func TestStopCancelsQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := onlineWorker()
		w.slots <- struct{}{}
		done := make(chan error, 1)
		go func() { _, err := w.agent.handle(t.Context(), Frame{Kind: "call", Service: w.name}); done <- err }()
		synctest.Wait()
		w.publish(&Catalog{Status: "stopped"})
		w.publish(&Catalog{Status: "online"})
		synctest.Wait()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("old call survived restart")
			}
		default:
			t.Fatal("queue not canceled")
		}
	})
}

func TestPendingSessionIsolation(t *testing.T) {
	entered, finish := make(chan struct{}), make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-finish; w.WriteHeader(500) }))
	defer up.Close()
	defer close(finish)
	w := onlineWorker()
	w.cfg.URL = up.URL
	cycle := w.cycle
	w.sessions["existing"] = &localSession{}
	done := make(chan error, 1)
	go func() { _, _, err := w.acquire(cycle, cycle, "slow"); done <- err }()
	<-entered
	if !w.mu.TryLock() {
		t.Fatal("session lock held during connect")
	}
	w.mu.Unlock()
	_, release, err := w.acquire(t.Context(), cycle, "existing")
	must(t, err)
	release()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, _, err := w.acquire(ctx, cycle, "slow"); err == nil {
		t.Fatal("waiter ignored timeout")
	}
	w.publish(&Catalog{Status: "stopped"})
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("pending dial did not stop")
	}
}

func TestReconnectPublicationOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	states := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(rw, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			var f Frame
			if wsjson.Read(ctx, conn, &f) != nil {
				return
			}
			var c Catalog
			if json.Unmarshal(f.Data, &c) != nil {
				return
			}
			states <- c.Status
		}
	}))
	defer srv.Close()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	must(t, err)
	defer conn.CloseNow()
	w := onlineWorker()
	w.agent.link.Store(peer(ctx, conn))
	for range 50 {
		w.publish(&Catalog{Status: "connecting"})
		done := make(chan struct{})
		go func() { w.replay(); close(done) }()
		w.publish(&Catalog{Status: "online"})
		<-done
		var last string
		for range 3 {
			select {
			case last = <-states:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		if last != "online" {
			t.Fatal(last)
		}
	}
}

func TestHealthProbes(t *testing.T) {
	f := setup(t)
	// Probes must remain available during configuration swaps.
	f.r.mu.Lock()
	defer f.r.mu.Unlock()
	client := &http.Client{Timeout: 2 * time.Second}
	for _, path := range []string{"/readyz", "/healthz", "/readyz"} {
		resp, err := client.Get(f.url + path)
		must(t, err)
		var ok bool
		err = json.NewDecoder(resp.Body).Decode(&ok)
		resp.Body.Close()
		must(t, err)
		if resp.StatusCode != http.StatusOK || !ok {
			t.Fatalf("%s: %d, %v", path, resp.StatusCode, ok)
		}
	}
}

func TestMaintenanceDuringDiscoveryFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		w := onlineWorker()
		w.cfg.URL = "http://%" // Fail every discovery attempt without any network I/O.
		for _, id := range []string{"idle", "active", "subscribed"} {
			a, b := mcp.NewInMemoryTransports()
			_, err := demoServer().Connect(ctx, a, nil)
			must(t, err)
			cs, err := mcp.NewClient(app, nil).Connect(ctx, b, nil)
			must(t, err)
			life, stop := context.WithCancel(ctx)
			w.sessions[id] = &localSession{client: cs, life: life, cancel: stop, last: time.Now()}
		}
		w.sessions["active"].active = 1
		w.sessions["subscribed"].subscriptions = map[string]bool{"demo://news": true}
		go w.run(ctx)
		time.Sleep(19 * time.Minute)
		synctest.Wait()
		w.mu.Lock()
		count := len(w.sessions)
		w.mu.Unlock()
		if w.info.Load().Status != "offline" || count != 3 {
			t.Fatal("expected offline service with all sessions retained before expiry")
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.sessions["idle"] != nil || w.sessions["active"] == nil || w.sessions["subscribed"] == nil {
			t.Fatalf("expected only the idle session to expire, got %v", w.sessions)
		}
	})
}

func TestLossRetryAfterUnconfirmedWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	received := make(chan Frame, 1)
	drop := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		conn, err := websocket.Accept(rw, req, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var frame Frame
		if wsjson.Read(ctx, conn, &frame) == nil {
			received <- frame
		}
		// Drop the tunnel before processing or acknowledging the frame.
	}))
	defer drop.Close()
	w := onlineWorker()
	key := subscriptionKey{w.name, "gone"}
	w.agent.lostSubs.Store(key, struct{}{})
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(drop.URL, "http"), nil)
	must(t, err)
	p := peer(ctx, conn)
	go p.run(w.agent.handle)
	w.agent.reportLoss(p, key)
	select {
	case f := <-received:
		if f.Kind != "subscription-lost" || f.Session != "gone" {
			t.Fatal(f)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, ok := w.agent.lostSubs.Load(key); !ok {
		t.Fatal("forgot loss before acknowledgement")
	}

	// A fresh Relay has no such binding. Replaying the loss must still succeed.
	f := setup(t)
	conn, _, err = websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.url, "http")+"/ws/home", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + f.device}}})
	must(t, err)
	defer conn.CloseNow()
	p = peer(ctx, conn)
	go p.run(w.agent.handle)
	w.agent.replayLosses(p)
	waitFor(t, func() bool { _, ok := w.agent.lostSubs.Load(key); return !ok })

	// A legacy release must still clear pending losses after service removal.
	key = subscriptionKey{"removed", "legacy"}
	w.agent.lostSubs.Store(key, struct{}{})
	must(t, p.send(Frame{Kind: "check-session", Service: key.service, Session: key.id}))
	waitFor(t, func() bool { _, ok := w.agent.lostSubs.Load(key); return !ok })
}
