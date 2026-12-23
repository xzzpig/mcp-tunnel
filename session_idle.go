package main

import (
	"context"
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

func (a *sessionActivity) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			a.mu.Lock()
			state := a.entries[r.Header.Get("Mcp-Session-Id")]
			if state != nil {
				state.streams++
			}
			a.mu.Unlock()
			if state != nil {
				defer func() {
					a.mu.Lock()
					state.streams--
					if state.streams == 0 && len(state.subscriptions) > 0 {
						state.last = time.Now()
					}
					a.mu.Unlock()
				}()
			}
		}
		h.ServeHTTP(w, r)
	})
}

func (a *sessionActivity) reap(server *mcp.Server, now time.Time) {
	var expired []*mcp.ServerSession
	a.mu.Lock()
	live := make(map[string]*activity)
	for s := range server.Sessions() {
		id := s.ID()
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
