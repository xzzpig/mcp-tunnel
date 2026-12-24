//go:build !agentonly

package main

import (
	"context"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The SDK's POST-only idle timeout would close subscriptions even while their
// SSE stream is open. Track activity per session, scoped to its authenticated view.
type sessionActivity struct {
	mu      sync.Mutex
	entries map[string]*activity
}

type activity struct {
	last           time.Time
	calls, streams int
	subscriptions  map[string]bool
	closing        bool
}

func (a *sessionActivity) entry(id string) *activity {
	if a.entries == nil {
		a.entries = make(map[string]*activity)
	}
	if a.entries[id] == nil {
		a.entries[id] = &activity{last: time.Now()}
	}
	return a.entries[id]
}

func (a *sessionActivity) receive(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (out mcp.Result, err error) {
		id := req.GetSession().ID()
		if id == "" {
			return next(ctx, method, req)
		}
		a.mu.Lock()
		state := a.entry(id)
		if state.closing {
			a.mu.Unlock()
			return nil, context.Canceled
		}
		state.calls++
		a.mu.Unlock()
		defer func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			state.calls--
			state.last = time.Now()
			if err == nil {
				switch q := req.(type) {
				case *mcp.SubscribeRequest:
					if state.subscriptions == nil {
						state.subscriptions = make(map[string]bool)
					}
					state.subscriptions[q.Params.URI] = true
				case *mcp.UnsubscribeRequest:
					delete(state.subscriptions, q.Params.URI)
				}
			}
		}()
		return next(ctx, method, req)
	}
}

// The SDK validates a GET before committing its SSE response. An error
// response must never count as a stream or renew the reconnect window.
type streamWriter struct {
	http.ResponseWriter
	onOpen func()
}

func (w *streamWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *streamWriter) WriteHeader(status int) {
	if status >= 200 && w.onOpen != nil {
		media, _, _ := mime.ParseMediaType(w.Header().Get("Content-Type"))
		if status == http.StatusOK && media == "text/event-stream" {
			w.onOpen()
		}
		w.onOpen = nil
	}
	w.ResponseWriter.WriteHeader(status)
}

func (a *sessionActivity) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			h.ServeHTTP(w, r)
			return
		}
		var state *activity
		sw := &streamWriter{ResponseWriter: w, onOpen: func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			state = a.entries[r.Header.Get("Mcp-Session-Id")]
			if state != nil {
				state.streams++
			}
		}}
		defer func() {
			if state == nil {
				return
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			state.streams--
			if state.streams == 0 && len(state.subscriptions) > 0 {
				state.last = time.Now()
			}
		}()
		h.ServeHTTP(sw, r)
	})
}

func (a *sessionActivity) reap(server *mcp.Server, now time.Time) {
	var expired []*mcp.ServerSession
	a.mu.Lock()
	live := make(map[string]*activity)
	for s := range server.Sessions() {
		id := s.ID()
		if id == "" {
			continue
		}
		state := a.entry(id)
		live[id] = state
		if !state.closing && state.calls == 0 && (state.streams == 0 || len(state.subscriptions) == 0) && now.Sub(state.last) >= idleTimeout {
			state.closing = true
			expired = append(expired, s)
		}
	}
	a.entries = live
	a.mu.Unlock()
	for _, s := range expired {
		s.Close()
	}
}
