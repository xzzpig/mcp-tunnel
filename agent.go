package main

import (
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
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type headers map[string]string

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	q := r.Clone(r.Context())
	for k, v := range h {
		q.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(q)
}

type Agent struct {
	link     atomic.Pointer[Peer]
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
	mu             sync.Mutex
	sessions       map[string]*localSession
}
type localSession struct {
	client *mcp.ClientSession
	last   time.Time
	active int
}

func (w *worker) publish(cat *Catalog) {
	w.info.Store(cat)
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

func (w *worker) connect(ctx context.Context, id string) (*mcp.ClientSession, error) {
	cfg := w.cfg
	var transport mcp.Transport
	if cfg.URL != "" {
		hc := &http.Client{Transport: headers(cfg.Headers), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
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
	return mcp.NewClient(app, opts).Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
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

func (w *worker) refresh(ctx context.Context, cs *mcp.ClientSession) error {
	ctx, cancel := context.WithTimeout(ctx, w.cfg.Timeout)
	defer cancel()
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
		cat.Templates, _ = collect(cs.ResourceTemplates(ctx, nil))
	}
	if string(encode(cat)) != string(encode(w.info.Load())) {
		w.publish(cat)
	}
	return nil
}

func (w *worker) clear(all bool) {
	var closing sync.WaitGroup
	w.mu.Lock()
	for id, s := range w.sessions {
		if all || s.active == 0 && time.Since(s.last) > 20*time.Minute {
			delete(w.sessions, id)
			closing.Go(func() { s.client.Close() })
		}
	}
	w.mu.Unlock()
	closing.Wait()
}

func (w *worker) run(ctx context.Context) {
	defer w.clear(true)
	delay := time.Second
	for ctx.Err() == nil {
		w.announcedTools.Store(false)
		w.publish(&Catalog{Status: "connecting"})
		init, cancel := context.WithTimeout(ctx, w.cfg.Timeout)
		cs, e := w.connect(init, "")
		cancel()
		var action string
		if e == nil {
			done := make(chan struct{})
			go func() { cs.Wait(); close(done) }()
			tick := time.NewTicker(45 * time.Second)
		monitor:
			for {
				if w.refresh(ctx, cs) != nil {
					break
				}
				delay = time.Second
				select {
				case <-ctx.Done():
					break monitor
				case action = <-w.control:
					break monitor
				case <-done:
					break monitor
				case <-w.dirty:
				case <-tick.C:
					w.clear(false)
				}
			}
			tick.Stop()
			cs.Close()
		}
		w.publish(&Catalog{Status: "offline"})
		if action == "" {
			select {
			case <-ctx.Done():
				return
			case action = <-w.control:
			case <-time.After(delay):
				delay = min(delay*2, 30*time.Second)
			}
		}
		if action != "" {
			w.clear(true)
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

func (w *worker) acquire(ctx context.Context, id string) (*mcp.ClientSession, func(), error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.sessions[id]
	if s == nil {
		if len(w.sessions) >= 64 {
			return nil, nil, errors.New("session capacity reached")
		}
		cs, e := w.connect(ctx, id)
		if e != nil {
			return nil, nil, errors.New("upstream unavailable")
		}
		s = &localSession{client: cs}
		w.sessions[id] = s
		go func() {
			cs.Wait()
			w.mu.Lock()
			if w.sessions[id] == s {
				delete(w.sessions, id)
			}
			w.mu.Unlock()
		}()
	}
	s.active++
	return s.client, func() { w.mu.Lock(); s.active--; s.last = time.Now(); w.mu.Unlock() }, nil
}

func invoke[P, R any](ctx context.Context, data json.RawMessage, fn func(context.Context, *P) (*R, error)) (any, error) {
	var p P
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	return fn(ctx, &p)
}

func (a *Agent) handle(ctx context.Context, f Frame) (any, error) {
	w := a.services[f.Service]
	if w == nil {
		return nil, errors.New("unknown service")
	}
	if f.Kind == "control" {
		select {
		case w.control <- f.Method:
		default:
		}
		return nil, nil
	}
	if f.Kind == "release" {
		go func() {
			w.mu.Lock()
			s := w.sessions[f.Session]
			delete(w.sessions, f.Session)
			w.mu.Unlock()
			if s != nil {
				s.client.Close()
			}
		}()
		return nil, nil
	}
	if f.Kind != "call" || w.info.Load().Status != "online" {
		return nil, errors.New("service unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, w.cfg.Timeout)
	defer cancel()
	select {
	case w.slots <- struct{}{}:
		defer func() { <-w.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	cs, release, e := w.acquire(ctx, f.Session)
	if e != nil {
		return nil, e
	}
	defer release()
	switch f.Method {
	case "tools/call":
		return invoke(ctx, f.Data, cs.CallTool)
	case "prompts/get":
		return invoke(ctx, f.Data, cs.GetPrompt)
	case "resources/read":
		return invoke(ctx, f.Data, cs.ReadResource)
	case "resources/subscribe":
		var p mcp.SubscribeParams
		if json.Unmarshal(f.Data, &p) == nil {
			return nil, cs.Subscribe(ctx, &p)
		}
	case "resources/unsubscribe":
		var p mcp.UnsubscribeParams
		if json.Unmarshal(f.Data, &p) == nil {
			return nil, cs.Unsubscribe(ctx, &p)
		}
	}
	return nil, errors.New("unsupported method")
}

func runAgent(ctx context.Context, c Config) {
	a := &Agent{services: map[string]*worker{}}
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
		ws, resp, e := websocket.Dial(dial, strings.TrimSuffix(c.Relay, "/")+"/ws/"+c.Name, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token}}})
		cancel()
		if e == nil {
			p := peer(ctx, ws)
			a.link.Store(p)
			delay = time.Second
			slog.Info("connected", "device", c.Name)
			for n, w := range a.services {
				p.send(Frame{Kind: "catalog", Service: n, Data: encode(w.info.Load())})
			}
			p.run(a.handle)
			a.link.Store(nil)
		} else if resp != nil {
			slog.Warn("connection rejected", "status", resp.StatusCode)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
			delay = min(delay*2, 30*time.Second)
		}
	}
}
