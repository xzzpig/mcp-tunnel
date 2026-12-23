//go:build !agentonly && !relayonly

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type countedTransport struct {
	headers
	posts atomic.Int64
}

func (c *countedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost {
		c.posts.Add(1)
	}
	return c.headers.RoundTrip(r)
}

func TestSubscriptionAcrossIdleLimits(t *testing.T) {
	realTime := os.Getenv("MCP_TEST_REAL_IDLE") == "1"
	ctx := t.Context()
	upstream := make(chan *mcp.ServerSession, 1)
	srv := mcp.NewServer(app, &mcp.ServerOptions{
		SubscribeHandler:   func(_ context.Context, q *mcp.SubscribeRequest) error { upstream <- q.Session; return nil },
		UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil },
	})
	srv.AddResource(&mcp.Resource{URI: "demo://news", Name: "news"}, nil)
	f := serveUpstream(t, srv)
	path := "/home/demo"
	ordinary := f.client(t, path)
	events := make(chan string, 2)
	transport := &countedTransport{headers: headers{"Authorization": "Bearer " + f.key}}
	c := mcp.NewClient(app, &mcp.ClientOptions{ResourceUpdatedHandler: func(_ context.Context, q *mcp.ResourceUpdatedNotificationRequest) { events <- q.Params.URI }})
	cs, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp" + path, HTTPClient: &http.Client{Transport: transport}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	must(t, err)
	defer cs.Close()
	const uri = "gateway://home/demo/demo://news"
	must(t, cs.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}))
	original := <-upstream
	f.r.mu.Lock()
	var v *view
	for _, v = range f.r.views {
		break
	}
	f.r.mu.Unlock()
	active := func(id string) bool {
		v.activity.mu.Lock()
		defer v.activity.mu.Unlock()
		s := v.activity.entries[id]
		return s != nil && s.streams > 0 && s.subscriptions[uri]
	}
	waitFor(t, func() bool { return active(cs.ID()) })
	posts := transport.posts.Load()
	exists := func(id string) bool {
		for s := range v.server.Sessions() {
			if s.ID() == id {
				return true
			}
		}
		return false
	}
	if realTime {
		start := time.Now()
		t.Log("begin real idle", start)
		time.Sleep(idleTimeout + time.Minute)
		if exists(ordinary.ID()) || !active(cs.ID()) {
			t.Fatal("wrong Relay session survived")
		}
		t.Log("ordinary session expired, subscription still connected", time.Since(start))
		time.Sleep(time.Until(start.Add(21*time.Minute + 15*time.Second)))
		t.Log("crossed Agent maintenance interval", time.Since(start))
	} else {
		v.activity.reap(v.server, time.Now().Add(idleTimeout+time.Minute))
	}
	if exists(ordinary.ID()) || !active(cs.ID()) || posts != transport.posts.Load() {
		t.Fatal("expected only subscribed session without POST keepalive")
	}
	must(t, srv.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: "demo://news"}))
	select {
	case u := <-events:
		if u != uri {
			t.Fatal(u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("notification lost")
	}
	must(t, cs.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: uri}))
	if active(cs.ID()) {
		t.Fatal("subscription not removed")
	}
	if realTime {
		must(t, cs.Close())
	} else {
		v.activity.reap(v.server, time.Now().Add(idleTimeout+time.Minute))
	}
	waitFor(t, func() bool {
		if exists(cs.ID()) {
			return false
		}
		for s := range srv.Sessions() {
			if s == original {
				return false
			}
		}
		return true
	})
	t.Log("notification delivered, unsubscribed and released upstream")
}

// Keep the client session alive but cut the GET stream at the reverse proxy.
// The Relay must give a subscriber time to reconnect, then reap the orphan.
func TestSubscriptionStreamLoss(t *testing.T) {
	srv := mcp.NewServer(app, &mcp.ServerOptions{UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil }, SubscribeHandler: func(context.Context, *mcp.SubscribeRequest) error { return nil }})
	srv.AddResource(&mcp.Resource{URI: "demo://news", Name: "news"}, nil)
	f := serveUpstream(t, srv)
	stream, drop := context.WithCancel(t.Context())
	defer drop()
	handler := f.r.handler()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if stream.Err() != nil {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			stop := context.AfterFunc(stream, cancel)
			defer stop()
			r = r.WithContext(ctx)
		}
		handler.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	f.url = proxy.URL
	cs := f.client(t, "/home/demo")
	defer cs.Close()
	must(t, cs.Subscribe(t.Context(), &mcp.SubscribeParams{URI: "gateway://home/demo/demo://news"}))
	f.r.mu.Lock()
	var v *view
	for _, v = range f.r.views {
		break
	}
	f.r.mu.Unlock()
	state := func() (int, time.Time) {
		v.activity.mu.Lock()
		defer v.activity.mu.Unlock()
		a := v.activity.entries[cs.ID()]
		return a.streams, a.last
	}
	waitFor(t, func() bool { n, _ := state(); return n > 0 })
	lost := time.Now()
	drop()
	waitFor(t, func() bool { n, last := state(); return n == 0 && !last.Before(lost) })
	_, last := state()
	// Invalid reconnects must not renew the grace period.
	for range 2 {
		req := httptest.NewRequest(http.MethodGet, "/mcp/home/demo", nil)
		req.Header.Set("Authorization", "Bearer "+f.key)
		req.Header.Set("Mcp-Session-Id", cs.ID())
		req.Header.Set("Accept", "application/json")
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != http.StatusBadRequest {
			t.Fatal(out.Code)
		}
		if n, after := state(); n != 0 || !last.Equal(after) {
			t.Fatal("failed GET renewed subscription")
		}
	}
	v.activity.reap(v.server, last.Add(idleTimeout-time.Second))
	if len(slices.Collect(v.server.Sessions())) != 1 {
		t.Fatal("no reconnection grace period")
	}
	v.activity.reap(v.server, last.Add(idleTimeout+time.Second))
	if len(slices.Collect(v.server.Sessions())) != 0 {
		t.Fatal("orphan still pinned")
	}
}
