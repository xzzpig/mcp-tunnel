//go:build !relayonly

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"iter"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The SDK sends notifications/cancelled asynchronously using a detached
// copy of the original context. Keep HTTP sessions open until that POST
// returns (or a short grace period elapses) during explicit shutdown.
type cancelTrace struct {
	call context.Context
	sent chan struct{}
}
type cancelTraceKey struct{}

func traceCancellation(ctx context.Context) (context.Context, func()) {
	trace := &cancelTrace{ctx, make(chan struct{}, 1)}
	return context.WithValue(ctx, cancelTraceKey{}, trace), func() {
		if ctx.Err() != nil {
			select {
			case <-trace.sent:
			case <-time.After(time.Second):
			}
		}
	}
}

type headers map[string]string

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	if trace, ok := r.Context().Value(cancelTraceKey{}).(*cancelTrace); ok && r.Method == http.MethodPost && trace.call.Err() != nil && r.Context().Err() == nil {
		defer func() {
			select {
			case trace.sent <- struct{}{}:
			default:
			}
		}()
	}
	q := r.Clone(r.Context())
	for k, v := range h {
		q.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(q)
}

// Keep unacknowledged losses across worker replacement, even for removed services.
type agentTunnel struct {
	link     atomic.Pointer[Peer]
	lostSubs sync.Map // subscriptionKey -> struct{}
}

type subscriptionKey struct{ service, id string }

type Agent struct {
	*agentTunnel
	services map[string]*worker
}
type worker struct {
	announcedTools atomic.Bool
	agent          *Agent
	name           string
	cfg            Service
	slots          chan struct{}
	dirty          chan struct{}
	control        chan string
	info           atomic.Pointer[Catalog]
	publishMu      sync.Mutex
	cycle          context.Context
	cancelCycle    context.CancelFunc
	mu             sync.Mutex
	sessions       map[string]*localSession
}
type localSession struct {
	// Discovery can reconnect without ending the lifetime of a business session.
	life          context.Context
	subscriptions map[string]bool
	subGate       chan struct{}
	ready         chan struct{}
	cancel        context.CancelFunc
	client        *mcp.ClientSession
	last          time.Time
	active        int
	calls         sync.WaitGroup
}

func (w *worker) publish(cat *Catalog) {
	w.publishIfActive(context.Background(), cat)
}

func (w *worker) publishIfActive(ctx context.Context, cat *Catalog) {
	w.publishMu.Lock()
	defer w.publishMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	w.mu.Lock()
	if cat.Status == "online" && w.cycle == nil {
		w.cycle, w.cancelCycle = context.WithCancel(context.Background())
	} else if cat.Status != "online" && w.cycle != nil {
		w.cancelCycle()
		w.cycle = nil
	}
	w.info.Store(cat)
	w.mu.Unlock()
	w.sendSnapshot()
}

// The reconnect snapshot and normal publications share the same ordering.
func (w *worker) replay() {
	w.publishMu.Lock()
	defer w.publishMu.Unlock()
	w.sendSnapshot()
}

func (w *worker) sendSnapshot() {
	cat := w.info.Load()
	if p := w.agent.link.Load(); p != nil {
		p.send(Frame{Kind: "catalog", Service: w.name, Data: encode(cat)})
	}
}

func (w *worker) changed() {
	select {
	case w.dirty <- struct{}{}:
	default:
	}
}

// The SDK detaches the standalone GET from Connect's context and retries
// transport errors. Close the underlying connection on cancellation to
// interrupt both a pending handshake and its retry loop.
type initializingTransport struct {
	mcp.Transport
	stop    func() bool
	headers headers
	ready   atomic.Bool
}

// Close sends DELETE before canceling outstanding I/O. Bound that cleanup
// on an unfinished handshake, even if the upstream stopped answering entirely.
func (t *initializingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodDelete && !t.ready.Load() {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		return t.headers.RoundTrip(r.WithContext(ctx))
	}
	return t.headers.RoundTrip(r)
}

func (t *initializingTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.Transport.Connect(ctx)
	if err == nil {
		t.stop = context.AfterFunc(ctx, func() { conn.Close() })
	}
	return conn, err
}

func (w *worker) connect(ctx context.Context, id string) (*mcp.ClientSession, error) {
	cfg := w.cfg
	var transport mcp.Transport
	init := &initializingTransport{headers: headers(cfg.Headers)}
	if cfg.URL != "" {
		hc := &http.Client{Transport: init, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		if cfg.SSE {
			transport = &mcp.SSEClientTransport{Endpoint: cfg.URL, HTTPClient: hc, MaxEventSize: 64 << 20}
		} else {
			transport = &mcp.StreamableClientTransport{Endpoint: cfg.URL, HTTPClient: hc}
		}
	} else {
		cmd := exec.Command(cfg.Command[0], cfg.Command[1:]...)
		cmd.Dir = cfg.Dir
		cmd.Env = []string{}
		for _, key := range []string{"PATH", "HOME", "USERPROFILE", "SystemRoot", "TEMP", "TMP", "LANG"} {
			if x := os.Getenv(key); x != "" {
				cmd.Env = append(cmd.Env, key+"="+x)
			}
		}
		for k, v := range cfg.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		transport = &mcp.CommandTransport{Command: cmd, TerminateDuration: 2 * time.Second, MaxLineLength: 64 << 20}
	}
	emit := func(kind string, data any) {
		if p := w.agent.link.Load(); p != nil && id != "" {
			p.send(Frame{Kind: kind, Session: id, Service: w.name, Data: encode(data)})
		}
	}
	opts := &mcp.ClientOptions{
		ToolListChangedHandler:      func(context.Context, *mcp.ToolListChangedRequest) { w.announcedTools.Store(true); w.changed() },
		ResourceListChangedHandler:  func(context.Context, *mcp.ResourceListChangedRequest) { w.changed() },
		PromptListChangedHandler:    func(context.Context, *mcp.PromptListChangedRequest) { w.changed() },
		ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) { emit("progress", r.Params) },
		ResourceUpdatedHandler:      func(_ context.Context, r *mcp.ResourceUpdatedNotificationRequest) { emit("updated", r.Params) },
	}
	if cfg.Callbacks && id != "" {
		callback := func(ctx context.Context, m string, params, out any) error {
			p := w.agent.link.Load()
			if p == nil {
				return errors.New("disconnected")
			}
			return p.call(ctx, Frame{Session: id, Service: w.name, Method: m, Data: encode(params)}, out)
		}
		opts.CreateMessageHandler = func(ctx context.Context, r *mcp.CreateMessageRequest) (*mcp.CreateMessageResult, error) {
			out := new(mcp.CreateMessageResult)
			return out, callback(ctx, "sampling", r.Params, out)
		}
		opts.ElicitationHandler = func(ctx context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			out := new(mcp.ElicitResult)
			return out, callback(ctx, "elicit", r.Params, out)
		}
	}
	client := mcp.NewClient(app, opts)
	options := &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"}
	if cfg.URL == "" {
		return client.Connect(ctx, transport, options)
	}
	init.Transport = transport
	cs, err := client.Connect(ctx, init, options)
	if init.stop != nil && !init.stop() {
		if cs != nil {
			cs.Close()
		}
		return nil, ctx.Err()
	}
	init.ready.Store(err == nil)
	return cs, err
}

func collect[T any](seq iter.Seq2[T, error]) ([]T, error) {
	var result []T
	for item, e := range seq {
		if e != nil {
			return nil, e
		}
		result = append(result, item)
		if len(result) > 10000 {
			return nil, errors.New("catalog too large")
		}
	}
	return result, nil
}

func (w *worker) refresh(cycle context.Context, cs *mcp.ClientSession) error {
	ctx, cancel := context.WithTimeout(cycle, w.cfg.Timeout)
	defer cancel()
	if w.cfg.URL != "" {
		var drain func()
		ctx, drain = traceCancellation(ctx)
		defer drain()
	}
	caps := cs.InitializeResult().Capabilities
	cat := &Catalog{Status: "online"}
	var err error
	if caps == nil {
		return errors.New("no capabilities")
	}
	if caps.Tools != nil || w.announcedTools.Load() {
		if cat.Tools, err = collect(cs.Tools(ctx, nil)); err != nil {
			return err
		}
	}
	if caps.Prompts != nil {
		if cat.Prompts, err = collect(cs.Prompts(ctx, nil)); err != nil {
			return err
		}
	}
	if caps.Resources != nil {
		if cat.Resources, err = collect(cs.Resources(ctx, nil)); err != nil {
			return err
		}
		cat.Templates, err = collect(cs.ResourceTemplates(ctx, nil))
		var rpcErr *jsonrpc.Error
		if err != nil && !(errors.As(err, &rpcErr) && rpcErr.Code == jsonrpc.CodeMethodNotFound) {
			slog.Warn("resource template discovery failed", "service", w.name, "error", err)
			previous := w.info.Load()
			if previous == nil || previous.Status != "online" {
				return err
			}
			// Keep the last complete listing until the next notification or periodic refresh.
			cat.Templates = previous.Templates
		}
	}
	if string(encode(cat)) != string(encode(w.info.Load())) {
		// A template timeout can leave a usable catalog. A stopped cycle cannot.
		w.publishIfActive(cycle, cat)
	}
	return nil
}

// Once removed under w.mu no new calls can attach. Let the SDK send
// cancellation notifications before closing the transport.
func (s *localSession) close() {
	s.calls.Wait()
	s.client.Close()
}

type clearReason int

const (
	clearIdle clearReason = iota
	clearAll
)

func (w *worker) clear(reason clearReason) {
	var closing sync.WaitGroup
	w.mu.Lock()
	for id, s := range w.sessions {
		if reason != clearIdle || s.ready == nil && s.active == 0 && len(s.subscriptions) == 0 && time.Since(s.last) > 20*time.Minute {
			delete(w.sessions, id)
			s.cancel()
			if s.ready == nil {
				if reason == clearAll && (len(s.subscriptions) > 0 || s.active > 0) {
					// A subscribe may still be completing. Don't block cleanup on the Relay ack.
					go w.notifyLostSubscriptions(id, s)
				}
				closing.Go(s.close)
			}
		}
	}
	w.mu.Unlock()
	closing.Wait()
}

// discover owns one discovery connection. Only run consumes control messages.
func (w *worker) discover(ctx context.Context) (healthy bool) {
	init, cancel := context.WithTimeout(ctx, w.cfg.Timeout)
	cs, err := w.connect(init, "")
	cancel()
	if err != nil {
		return false
	}
	defer cs.Close()
	done := make(chan struct{})
	go func() { cs.Wait(); close(done) }()
	tick := time.NewTicker(45 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil && w.refresh(ctx, cs) == nil {
		healthy = true
		select {
		case <-ctx.Done():
			return healthy
		case <-done:
			return healthy
		case <-w.dirty:
		case <-tick.C:
		}
	}
	return healthy
}

// Session lifetimes span discovery retries, including prolonged outages.
func (w *worker) maintain(ctx context.Context) {
	tick := time.NewTicker(45 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			w.clear(clearIdle)
			if p := w.agent.link.Load(); p != nil {
				w.checkSessions(p, false)
			}
		}
	}
}

func (w *worker) run(ctx context.Context) {
	defer w.clear(clearAll)
	var maintenance sync.WaitGroup
	maintenance.Go(func() { w.maintain(ctx) })
	defer maintenance.Wait()
	delay := time.Second
	for ctx.Err() == nil {
		w.announcedTools.Store(false)
		w.publish(&Catalog{Status: "connecting"})
		cycle, cancel := context.WithCancel(ctx)
		done := make(chan bool, 1)
		go func() { done <- w.discover(cycle) }()
		interrupted := true
		var action string
		for {
			select {
			case <-ctx.Done():
			case action = <-w.control:
				if action == "start" {
					continue // Discovery is already connecting or online.
				}
			case healthy := <-done:
				interrupted = false
				if healthy {
					delay = time.Second
				}
			}
			break
		}
		cancel()
		w.publish(&Catalog{Status: "offline"})
		if interrupted {
			// Cancel admitted calls before waiting for discovery transport cleanup.
			w.clear(clearAll)
			<-done
			delay = time.Second
		} else {
			select {
			case <-ctx.Done():
				return
			case action = <-w.control:
				if action != "start" {
					w.clear(clearAll)
				}
			case <-time.After(delay):
				delay = min(delay*2, 30*time.Second)
			}
		}
		for action == "stop" {
			w.publish(&Catalog{Status: "stopped"})
			select {
			case <-ctx.Done():
				return
			case action = <-w.control:
			}
		}
	}
}

// A pending entry reserves capacity while allowing unrelated sessions to proceed.
func (w *worker) acquire(ctx, cycle context.Context, id string) (*localSession, func(), error) {
	for {
		w.mu.Lock()
		if w.cycle != cycle || ctx.Err() != nil || cycle.Err() != nil {
			w.mu.Unlock()
			return nil, nil, context.Canceled
		}
		s := w.sessions[id]
		if s != nil && s.ready != nil {
			ready := s.ready
			w.mu.Unlock()
			select {
			case <-ready:
				continue
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}
		if s == nil {
			if len(w.sessions) >= 64 {
				w.mu.Unlock()
				return nil, nil, errors.New("session capacity reached")
			}
			init, cancel := context.WithCancel(ctx)
			s = &localSession{ready: make(chan struct{}), cancel: cancel}
			w.sessions[id] = s
			w.mu.Unlock()
			cs, err := w.connect(init, id)
			w.mu.Lock()
			valid := err == nil && w.sessions[id] == s && w.cycle == cycle && init.Err() == nil
			cancel()
			close(s.ready)
			s.ready = nil
			if !valid {
				if w.sessions[id] == s {
					delete(w.sessions, id)
				}
				w.mu.Unlock()
				if cs != nil {
					cs.Close()
				}
				return nil, nil, errors.New("upstream unavailable")
			}
			s.client = cs
			s.life, s.cancel = context.WithCancel(context.Background())
			s.subscriptions = make(map[string]bool)
			s.subGate = make(chan struct{}, 1)
			go w.watchSession(id, s)
		}
		s.active++
		s.calls.Add(1)
		w.mu.Unlock()
		return s, func() { defer s.calls.Done(); w.mu.Lock(); s.active--; s.last = time.Now(); w.mu.Unlock() }, nil
	}
}

func (w *worker) watchSession(id string, s *localSession) {
	s.client.Wait()
	w.mu.Lock()
	if w.sessions[id] != s {
		w.mu.Unlock()
		return // Already released or deliberately stopped.
	}
	delete(w.sessions, id)
	s.cancel()
	w.mu.Unlock()

	w.notifyLostSubscriptions(id, s)
}

func (w *worker) notifyLostSubscriptions(id string, s *localSession) {
	// Let admitted subscribe/unsubscribe calls record their final result.
	s.calls.Wait()
	if len(s.subscriptions) == 0 {
		return
	}
	key := subscriptionKey{w.name, id}
	a := w.agent
	a.lostSubs.Store(key, struct{}{})
	if p := a.link.Load(); p != nil && p.ctx.Err() == nil {
		a.reportLoss(p, key)
	}
}

func (a *agentTunnel) replayLosses(p *Peer) {
	a.lostSubs.Range(func(k, _ any) bool {
		go a.reportLoss(p, k.(subscriptionKey))
		return true
	})
}

func (a *agentTunnel) reportLoss(p *Peer, key subscriptionKey) {
	ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
	defer cancel()
	if p.request(ctx, Frame{Kind: "subscription-lost", Service: key.service, Session: key.id}, nil) == nil {
		a.lostSubs.Delete(key)
	} else if p.ctx.Err() == nil {
		// Legacy Relays can confirm a missing binding via release.
		p.send(Frame{Kind: "check-session", Service: key.service, Session: key.id})
	}
}

func (a *Agent) handle(ctx context.Context, f Frame) (any, error) {
	if f.Kind == "release" {
		a.lostSubs.Delete(subscriptionKey{f.Service, f.Session})
	}
	w := a.services[f.Service]
	if w == nil {
		return nil, errors.New("unknown service")
	}
	if f.Kind == "control" {
		select {
		case w.control <- f.Method:
			return nil, nil
		default:
			return nil, errors.New("service control queue full")
		}
	}
	if f.Kind == "release" {
		w.mu.Lock()
		s := w.sessions[f.Session]
		delete(w.sessions, f.Session)
		if s != nil {
			s.cancel()
			if s.ready == nil {
				go s.close()
			}
		}
		w.mu.Unlock()
		return nil, nil
	}
	w.mu.Lock()
	cycle := w.cycle
	w.mu.Unlock()
	if f.Kind != "call" || cycle == nil {
		return nil, errors.New("service unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, w.cfg.Timeout)
	defer cancel()
	stop := context.AfterFunc(cycle, cancel)
	defer stop()
	select {
	case w.slots <- struct{}{}:
		defer func() { <-w.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	session, release, e := w.acquire(ctx, cycle, f.Session)
	if e != nil {
		return nil, e
	}
	defer release()
	// The discovery cycle governs admission only. After admission, cancellation
	// comes from the caller, the request timeout or explicit session teardown.
	if !stop() {
		return nil, context.Canceled
	}
	end := context.AfterFunc(session.life, cancel)
	defer end()
	if session.life.Err() != nil {
		return nil, context.Canceled
	}
	cs := session.client
	if w.cfg.URL != "" {
		var drain func()
		ctx, drain = traceCancellation(ctx)
		defer func() {
			if session.life.Err() != nil {
				drain()
			}
		}()
	}
	switch f.Method {
	case "tools/call":
		return invoke(ctx, f.Data, cs.CallTool)
	case "prompts/get":
		return invoke(ctx, f.Data, cs.GetPrompt)
	case "resources/read":
		return invoke(ctx, f.Data, cs.ReadResource)
	case "resources/subscribe", "resources/unsubscribe":
		// Serialize subscription changes per session, without holding the worker lock over I/O.
		select {
		case session.subGate <- struct{}{}:
			defer func() { <-session.subGate }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		var uri string
		if f.Method == "resources/subscribe" {
			var p mcp.SubscribeParams
			if err := json.Unmarshal(f.Data, &p); err != nil {
				return nil, err
			}
			uri = p.URI
			e = cs.Subscribe(ctx, &p)
		} else {
			var p mcp.UnsubscribeParams
			if err := json.Unmarshal(f.Data, &p); err != nil {
				return nil, err
			}
			uri = p.URI
			e = cs.Unsubscribe(ctx, &p)
		}
		if e == nil {
			w.mu.Lock()
			if f.Method == "resources/subscribe" {
				session.subscriptions[uri] = true
			} else {
				delete(session.subscriptions, uri)
			}
			w.mu.Unlock()
		}
		return nil, e
	}
	return nil, errors.New("unsupported method")
}

// A release may have been lost while disconnected. Only the Relay knows
// which downstream bindings survived; check them again after reconnect.
// Periodic checks cover subscribed sessions.
func (w *worker) checkSessions(p *Peer, reconnect bool) {
	w.mu.Lock()
	var ids []string
	for id, s := range w.sessions {
		if reconnect || len(s.subscriptions) > 0 {
			ids = append(ids, id)
		}
	}
	w.mu.Unlock()
	for _, id := range ids {
		if p.send(Frame{Kind: "check-session", Service: w.name, Session: id}) != nil {
			return
		}
	}
}

func (c Config) tunnelURL() string {
	return strings.TrimSuffix(c.Relay, "/") + "/ws/" + c.Name
}

func (t *agentTunnel) run(ctx context.Context, c Config) {
	a := &Agent{agentTunnel: t, services: map[string]*worker{}}
	var wg sync.WaitGroup
	for name, v := range c.Servers {
		w := &worker{agent: a, name: name, cfg: v, control: make(chan string, 8), dirty: make(chan struct{}, 1), slots: make(chan struct{}, v.Concurrency), sessions: map[string]*localSession{}}
		w.info.Store(&Catalog{Status: "starting"})
		a.services[name] = w
		wg.Go(func() { w.run(ctx) })
	}
	defer wg.Wait()
	delay := time.Second
	for ctx.Err() == nil {
		dial, cancel := context.WithTimeout(ctx, 12*time.Second)
		ws, resp, e := websocket.Dial(dial, c.tunnelURL(), &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token}}})
		cancel()
		if e == nil {
			p := peer(ctx, ws)
			a.link.Store(p)
			delay = time.Second
			slog.Info("connected", "device", c.Name)
			for _, w := range a.services {
				w.replay()
			}
			// The Relay processes catalog frames in wire order. Only this
			// connection's completed replay can enable batch operations.
			p.send(Frame{Kind: "catalog-ready"})
			go func() {
				a.replayLosses(p)
				for _, w := range a.services {
					w.checkSessions(p, true)
				}
			}()
			p.run(a.handle)
			a.link.Store(nil)
		} else if resp != nil {
			if resp.StatusCode == http.StatusConflict {
				slog.Warn("device name already in use", "device", c.Name, "status", resp.StatusCode, "retry", delay)
			} else {
				slog.Warn("connection rejected", "status", resp.StatusCode)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
			delay = min(delay*2, 30*time.Second)
		}
	}
}

func watchAgent(ctx context.Context, path string, interval time.Duration) error {
	c, e := load(path, "agent")
	if e != nil {
		return e
	}
	tunnel := new(agentTunnel)
	for ctx.Err() == nil {
		child, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func(t *agentTunnel, c Config) { defer close(done); t.run(child, c) }(tunnel, c)
		tick := time.NewTicker(interval)
	loop:
		for {
			select {
			case <-ctx.Done():
				break loop
			case <-tick.C:
				next, e := load(path, "agent")
				if e != nil {
					slog.Warn("invalid agent config, keeping current settings")
					continue
				}
				if !bytes.Equal(encode(c), encode(next)) {
					if c.tunnelURL() != next.tunnelURL() {
						tunnel = new(agentTunnel)
					}
					c = next
					break loop
				}
			}
		}
		tick.Stop()
		cancel()
		<-done
	}
	return nil
}
