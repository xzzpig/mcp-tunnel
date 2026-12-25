//go:build !agentonly

package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/yosida95/uritemplate/v3"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type device struct {
	catalogReady bool
	controls     chan struct{}
	link         *Peer
	catalogs     map[string]*Catalog
	since        time.Time
}
type logEntry struct {
	At                         time.Time
	ID, Client, Method, Target string
	Millis                     int64
	Failed                     bool
}
type Relay struct {
	mu                                      sync.Mutex
	path                                    string
	cfg                                     Config
	reloadMu                                sync.Mutex
	verifier                                *oidc.IDTokenVerifier
	devices                                 map[string]*device
	connecting                              map[string]bool
	views                                   map[string]*view
	bindings                                sync.Map
	audit                                   []logEntry
	calls, failed, joins, inflight, elapsed atomic.Int64
}

func bearer(q *http.Request) string {
	v, ok := strings.CutPrefix(q.Header.Get("Authorization"), "Bearer ")
	if !ok || v == "" {
		return ""
	}
	return digest(v)
}

func (r *Relay) notify() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notifyLocked()
}
func (r *Relay) notifyLocked() {
	for _, v := range r.views {
		v.index = nil
		select {
		case v.dirty <- struct{}{}:
		default:
		}
	}
}

func (r *Relay) socket(w http.ResponseWriter, q *http.Request) {
	name := q.PathValue("name")
	token := bearer(q)
	r.mu.Lock()
	key := r.cfg.Agents[name]
	if !equal(key, token) {
		r.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.devices[name] != nil || r.connecting[name] {
		r.mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		return
	}
	// Reserve the name before the upgrade without holding the Relay lock during I/O.
	r.connecting[name] = true
	r.mu.Unlock()

	w.Header().Set("Mcp-Tunnel-Discovery", "1")
	ws, e := websocket.Accept(w, q, nil)
	r.mu.Lock()
	delete(r.connecting, name)
	if e != nil {
		r.mu.Unlock()
		return
	}
	if key != r.cfg.Agents[name] {
		r.mu.Unlock()
		ws.CloseNow()
		return
	}
	p := peer(q.Context(), ws)
	d := &device{link: p, catalogs: map[string]*Catalog{}, since: time.Now(), controls: make(chan struct{}, 1)}
	r.devices[name] = d
	r.joins.Add(1)
	r.mu.Unlock()
	r.notify()
	p.run(func(ctx context.Context, f Frame) (any, error) {
		if f.Kind == "catalog-ready" {
			r.mu.Lock()
			d.catalogReady = true
			r.mu.Unlock()
			return nil, nil
		}
		if !serviceRE.MatchString(f.Service) {
			return nil, errors.New("invalid service")
		}
		if f.Kind == "check-session" {
			b, ok := r.bindings.Load(f.Session)
			if !ok || b.(*binding).target.device != name || b.(*binding).target.service != f.Service {
				return nil, p.send(Frame{Kind: "release", Session: f.Session, Service: f.Service})
			}
			return nil, nil
		}
		if f.Kind == "catalog" {
			var c Catalog
			if json.Unmarshal(f.Data, &c) != nil || slices.Contains(c.Tools, nil) || slices.Contains(c.Prompts, nil) || slices.Contains(c.Resources, nil) || slices.Contains(c.Templates, nil) {
				p.stop()
				return nil, nil
			}
			r.mu.Lock()
			// A client may already have listed an empty catalog before this
			// Agent joined. Complete that demand so watch can emit list_changed.
			if c.Status == "pending" && d.catalogs[f.Service] == nil && r.awaitingCatalog(name, f.Service) {
				go p.request(p.ctx, Frame{Kind: "discover", Service: f.Service}, nil)
			}
			d.catalogs[f.Service] = &c
			r.notifyLocked()
			r.mu.Unlock()
			return nil, nil
		}
		return r.callback(ctx, name, p, f)
	})
	r.mu.Lock()
	if r.devices[name] == d {
		delete(r.devices, name)
	}
	r.mu.Unlock()
	r.notify()
}

func (c Client) credential(kind string) string {
	if kind == "path" && !c.PathAuth {
		return ""
	}
	return c.Token
}

func (r *Relay) identity(q *http.Request, kind, key string) (string, []string, bool) {
	if key == "" {
		return "", nil, false
	}
	r.mu.Lock()
	for n, c := range r.cfg.Clients {
		if equal(c.credential(kind), key) {
			r.mu.Unlock()
			return kind + ":" + n, c.Allow, true
		}
	}
	v := r.verifier
	r.mu.Unlock()
	if kind == "key" && v != nil {
		token, e := v.Verify(q.Context(), strings.TrimPrefix(q.Header.Get("Authorization"), "Bearer "))
		if e == nil && token.Subject != "" {
			r.mu.Lock()
			defer r.mu.Unlock()
			rules, ok := r.cfg.OIDC.Users[token.Subject]
			return "oidc:" + token.Subject, rules, ok && v == r.verifier
		}
	}
	return "", nil, false
}

type view struct {
	activity sessionActivity
	active   int
	last     time.Time
	// The relay mutex guards the index. Invalidate it on each catalog change.
	requested map[string]bool
	index     map[string]target
	listed    *mcp.ListToolsResult

	r                                 *Relay
	principal, device, service, group string
	grants, filter                    []string
	server                            *mcp.Server
	http                              http.Handler
	dirty                             chan struct{}
	done                              chan struct{}
}

func (v *view) permit(d, s, t string) bool {
	return (v.device == "" || d == v.device) && (v.service == "" || s == v.service) && allowed(v.grants, d, s, t) && (v.group == "" || allowed(v.filter, d, s, t))
}

func (r *Relay) serveMCP(w http.ResponseWriter, q *http.Request) {
	kind, credential := "key", bearer(q)
	if pathDigest := q.PathValue("pathDigest"); pathDigest != "" {
		kind, credential = "path", pathDigest
	}
	user, grants, ok := r.identity(q, kind, credential)
	if !ok {
		if kind == "path" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		r.mu.Lock()
		public := r.cfg.OIDC.Public
		r.mu.Unlock()
		challenge := "Bearer"
		if public != "" {
			challenge += " resource_metadata=\"" + strings.TrimSuffix(public, "/") + "/.well-known/oauth-protected-resource\""
		}
		w.Header().Set("WWW-Authenticate", challenge)
		w.WriteHeader(401)
		return
	}
	d, s := q.PathValue("device"), q.PathValue("service")
	if d != "" && !idRE.MatchString(d) || s != "" && !serviceRE.MatchString(s) {
		w.WriteHeader(404)
		return
	}
	key := user + "\x00" + q.URL.Path
	r.mu.Lock()
	if !r.valid(user, credential, grants) {
		r.mu.Unlock()
		w.WriteHeader(403)
		return
	}
	v := r.views[key]
	if v == nil {
		v = &view{r: r, principal: user, grants: grants, dirty: make(chan struct{}, 1), done: make(chan struct{})}
		if d == "groups" {
			v.group = s
			v.filter, ok = r.cfg.Groups[s]
			if !ok {
				r.mu.Unlock()
				w.WriteHeader(404)
				return
			}
		} else {
			v.device = d
			v.service = s
			if d != "" {
				match := false
				for _, rule := range grants {
					a := strings.Split(rule, "/")
					if (a[0] == "*" || a[0] == d) && (s == "" || a[1] == "*" || a[1] == s) {
						match = true
						break
					}
				}
				if !match {
					r.mu.Unlock()
					w.WriteHeader(403)
					return
				}
			}
		}
		if len(r.views) >= maxViews {
			r.reapViewsLocked(time.Now())
		}
		if len(r.views) >= maxViews {
			r.mu.Unlock()
			w.WriteHeader(503)
			return
		}
		v.init()
		r.views[key] = v
	}
	v.active++
	r.mu.Unlock()
	defer func() { r.mu.Lock(); v.active--; v.last = time.Now(); r.mu.Unlock() }()
	v.http.ServeHTTP(w, q)
}

const maxViews = 2048
const idleTimeout = 15 * time.Minute

// Never evict an in-flight HTTP request or a live SDK session, even under pressure.
func (r *Relay) reapViewsLocked(now time.Time) {
	var oldest *view
	var key string
	for k, v := range r.views {
		if v.active != 0 {
			continue
		}
		live := false
		for range v.server.Sessions() {
			live = true
			break
		}
		if live {
			continue
		}
		if now.Sub(v.last) >= idleTimeout {
			delete(r.views, k)
			close(v.done)
		} else if oldest == nil || v.last.Before(oldest.last) {
			oldest, key = v, k
		}
	}
	if len(r.views) >= maxViews && oldest != nil {
		delete(r.views, key)
		close(oldest.done)
	}
}

func (r *Relay) valid(user, key string, rs []string) bool {
	kind, n, _ := strings.Cut(user, ":")
	if kind == "key" || kind == "path" {
		c, found := r.cfg.Clients[n]
		return found && equal(c.credential(kind), key) && slices.Equal(c.Allow, rs)
	}
	a, ok := r.cfg.OIDC.Users[strings.TrimPrefix(user, "oidc:")]
	return ok && slices.Equal(a, rs)
}

func (v *view) init() {
	caps := &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: true}, Prompts: &mcp.PromptCapabilities{ListChanged: true}, Resources: &mcp.ResourceCapabilities{ListChanged: true, Subscribe: true}}
	v.server = mcp.NewServer(app, &mcp.ServerOptions{Capabilities: caps,
		SubscribeHandler: func(ctx context.Context, q *mcp.SubscribeRequest) error {
			_, e := v.route(ctx, "resources/subscribe", q)
			return e
		},
		UnsubscribeHandler: func(ctx context.Context, q *mcp.UnsubscribeRequest) error {
			// A stateless listen ends with its HTTP request. bind releases
			// all its upstream sessions when the SDK closes that request.
			if q.Session.ID() == "" {
				return nil
			}
			_, e := v.route(ctx, "resources/unsubscribe", q)
			return e
		},
	})
	v.server.AddSendingMiddleware(filterResourceUpdates)
	v.server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, m string, req mcp.Request) (mcp.Result, error) {
			switch m {
			case "tools/list", "resources/list", "resources/templates/list", "prompts/list", "tools/call", "prompts/get", "resources/read":
				return v.route(ctx, m, req)
			}
			return next(ctx, m, req)
		}
	})
	v.server.AddReceivingMiddleware(v.activity.receive)
	// Both transports share the authenticated catalog and subscription handlers.
	getServer := func(*http.Request) *mcp.Server { return v.server }
	classic := v.activity.wrap(mcp.NewStreamableHTTPHandler(getServer, nil))
	modern := mcp.NewStreamableHTTPHandler(getServer, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	v.http = http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get("Mcp-Protocol-Version") >= "2026-07-28" {
			modern.ServeHTTP(w, q)
			return
		}
		classic.ServeHTTP(w, q)
	})
	v.dirty <- struct{}{}
	go v.watch()
}

// Mirror authorized catalog keys in the SDK so both legacy SSE and modern
// subscription listeners receive change events. Middleware serves the original
// schemas and rechecks access on every call.
func (v *view) watch() {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	previous := map[string]string{}
	for {
		select {
		case now := <-tick.C:
			v.activity.reap(v.server, now)
		case <-v.done:
			for s := range v.server.Sessions() {
				s.Close()
			}
			return
		case <-v.dirty:
			current := map[string]string{}
			changed := func(k string, item any) bool {
				current[k] = digest(string(encode(item)))
				return previous[k] != current[k]
			}
			if list, _, e := v.resolve("tools/list", ""); e == nil {
				for _, x := range list.(*mcp.ListToolsResult).Tools {
					if changed("t"+x.Name, x) {
						v.server.AddTool(&mcp.Tool{Name: x.Name, InputSchema: map[string]any{"type": "object"}}, nil)
					}
				}
			}
			if list, _, e := v.resolve("prompts/list", ""); e == nil {
				for _, x := range list.(*mcp.ListPromptsResult).Prompts {
					if changed("p"+x.Name, x) {
						v.server.AddPrompt(x, nil)
					}
				}
			}
			if list, _, e := v.resolve("resources/list", ""); e == nil {
				for _, x := range list.(*mcp.ListResourcesResult).Resources {
					if _, e := url.Parse(x.URI); e == nil && changed("r"+x.URI, x) {
						v.server.AddResource(x, nil)
					}
				}
			}
			if list, _, e := v.resolve("resources/templates/list", ""); e == nil {
				for _, x := range list.(*mcp.ListResourceTemplatesResult).ResourceTemplates {
					if _, err := uritemplate.New(x.URITemplate); err == nil && changed("u"+x.URITemplate, x) {
						v.server.AddResourceTemplate(x, nil)
					}
				}
			}
			for k := range previous {
				if _, ok := current[k]; !ok {
					switch k[0] {
					case 't':
						v.server.RemoveTools(k[1:])
					case 'p':
						v.server.RemovePrompts(k[1:])
					case 'u':
						v.server.RemoveResourceTemplates(k[1:])
					case 'r':
						v.server.RemoveResources(k[1:])
					}
				}
			}
			previous = current
		}
	}
}

type target struct {
	device, service, original string
	link                      *Peer
}

func (t target) prefix() string { return "gateway://" + t.device + "/" + t.service + "/" }
func (v *view) name(d, s, n string) string {
	if v.service != "" {
		return n
	}
	if v.device != "" {
		return s + "__" + n
	}
	return d + "__" + s + "__" + n
}

var denied = errors.New("unknown or unauthorized item")

func (v *view) resolve(m, name string) (mcp.Result, target, error) {
	r := v.r
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-v.done:
		return nil, target{}, denied
	default:
	}
	if v.index != nil {
		if m == "tools/list" {
			return v.listed, target{}, nil
		}
		if m == "tools/call" {
			t, ok := v.index[name]
			if !ok {
				return nil, target{}, denied
			}
			return nil, t, nil
		}
	}
	tools := &mcp.ListToolsResult{Tools: []*mcp.Tool{}}
	prompts := &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{}}
	resources := &mcp.ListResourcesResult{Resources: []*mcp.Resource{}}
	templates := &mcp.ListResourceTemplatesResult{ResourceTemplates: []*mcp.ResourceTemplate{}}
	var hit target
	seen := map[string]target{}
	for d, dev := range r.devices {
		for s, c := range dev.catalogs {
			if c.Status != "online" {
				continue
			}
			t := target{d, s, "", dev.link}
			switch m {
			case "tools/list", "tools/call":
				for _, tool := range c.Tools {
					n := tool.Name
					if !nameRE.MatchString(n) || !v.permit(d, s, n) {
						continue
					}
					a := r.cfg.Aliases[d+"/"+s+"/"+n]
					if a == "" {
						a = n
					}
					exposed := v.name(d, s, a)
					if len(exposed) > 128 {
						continue
					}
					if _, exists := seen[exposed]; exists {
						return nil, hit, errors.New("tool alias collision")
					}
					entry := t
					entry.original = n
					seen[exposed] = entry
					if name == exposed {
						hit = entry
					}
					x := *tool
					x.Name = exposed
					tools.Tools = append(tools.Tools, &x)
				}
			case "prompts/list", "prompts/get":
				if !v.permit(d, s, "@prompts") {
					continue
				}
				for _, p := range c.Prompts {
					x := *p
					x.Name = v.name(d, s, x.Name)
					if _, ok := seen[x.Name]; ok {
						return nil, hit, errors.New("prompt name collision: " + x.Name)
					}
					seen[x.Name] = t
					prompts.Prompts = append(prompts.Prompts, &x)
					if name == x.Name {
						hit = t
						hit.original = p.Name
					}
				}
			default:
				if !v.permit(d, s, "@resources") {
					continue
				}
				prefix := t.prefix()
				switch m {
				case "resources/list":
					for _, p := range c.Resources {
						x := *p
						x.URI = prefix + p.URI
						resources.Resources = append(resources.Resources, &x)
					}
				case "resources/templates/list":
					for _, p := range c.Templates {
						x := *p
						x.URITemplate = prefix + p.URITemplate
						templates.ResourceTemplates = append(templates.ResourceTemplates, &x)
					}
				default:
					// Expanded template URIs need not appear in the static catalog.
					if suffix, ok := strings.CutPrefix(name, prefix); ok && suffix != "" && t.link != nil {
						t.original = suffix
						return nil, t, nil
					}
				}
			}
		}
	}
	if m == "tools/list" || m == "tools/call" {
		v.index = seen
		v.listed = tools
		slices.SortFunc(tools.Tools, func(a, b *mcp.Tool) int { return strings.Compare(a.Name, b.Name) })
	}
	switch m {
	case "tools/list":
		return tools, hit, nil
	case "prompts/list":
		return prompts, hit, nil
	case "resources/list":
		return resources, hit, nil
	case "resources/templates/list":
		return templates, hit, nil
	}
	if hit.link == nil {
		return nil, hit, denied
	}
	return nil, hit, nil
}

// Bind each downstream session to a distinct upstream session per service.
type binding struct {
	session *mcp.ServerSession
	target  target
	view    *view
}

func (v *view) bind(s *mcp.ServerSession, t target) string {
	r := v.r
	id := digest(v.principal + "\x00" + s.ID() + "\x00" + t.prefix())
	if s.ID() == "" {
		id = secret()
	}
	b := &binding{s, t, v}
	if _, loaded := r.bindings.LoadOrStore(id, b); !loaded {
		go func() {
			s.Wait()
			r.bindings.Delete(id)
			r.mu.Lock()
			d := r.devices[t.device]
			r.mu.Unlock()
			if d != nil {
				d.link.send(Frame{Kind: "release", Session: id, Service: t.service})
			}
		}()
	}
	return id
}

// Called under r.mu on first registration only, never on failed-scan retries.
func (r *Relay) awaitingCatalog(d, s string) bool {
	for _, v := range r.views {
		for method := range v.requested {
			if v.needsCatalog(d, s, method, "") {
				for range v.server.Sessions() {
					return true
				}
				break
			}
		}
	}
	return false
}

// Before discovery only the service and the caller's grants are known.
// Intersect exact tool names with both policies, including wildcard rules.
func (v *view) needsCatalog(d, s, method, name string) bool {
	if strings.HasPrefix(method, "resources/") {
		return v.permit(d, s, "@resources") && (strings.HasSuffix(method, "/list") || strings.HasPrefix(name, "gateway://"+d+"/"+s+"/"))
	}
	if !strings.HasSuffix(method, "/list") && !strings.HasPrefix(name, v.name(d, s, "")) {
		return false
	}
	if strings.HasPrefix(method, "prompts/") {
		return v.permit(d, s, "@prompts")
	}
	if method == "tools/call" {
		tool := strings.TrimPrefix(name, v.name(d, s, ""))
		prefix := d + "/" + s + "/"
		if nameRE.MatchString(tool) && v.r.cfg.Aliases[prefix+tool] == "" && v.permit(d, s, tool) {
			return true
		}
		for path, alias := range v.r.cfg.Aliases {
			if alias == tool && strings.HasPrefix(path, prefix) && v.permit(d, s, strings.TrimPrefix(path, prefix)) {
				return true
			}
		}
		return false
	}
	if v.device != "" && v.device != d || v.service != "" && v.service != s {
		return false
	}
	for _, rule := range v.grants {
		tool, ok := matchService(rule, d, s)
		if !ok || strings.HasPrefix(tool, "@") {
			continue
		}
		if v.group == "" || allowed(v.filter, d, s, tool) {
			return true
		}
		if tool == "*" {
			return slices.ContainsFunc(v.filter, func(rule string) bool {
				n, ok := matchService(rule, d, s)
				return ok && !strings.HasPrefix(n, "@")
			})
		}
	}
	return false
}

// Only downstream requests may wake a service. Dashboard reads and SDK
// list-change bookkeeping use resolve directly and never start processes.
func (v *view) discover(ctx context.Context, method, name string) error {
	r := v.r
	r.mu.Lock()
	select {
	case <-v.done:
		r.mu.Unlock()
		return denied
	default:
	}
	if strings.HasSuffix(method, "/list") {
		if v.requested == nil {
			v.requested = map[string]bool{}
		}
		v.requested[method] = true
	}
	var cold []target
	for d, dev := range r.devices {
		for s, c := range dev.catalogs {
			if (c.Status == "pending" || c.Status == "discovering") && v.needsCatalog(d, s, method, name) {
				cold = append(cold, target{device: d, service: s, link: dev.link})
			}
		}
	}
	r.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range cold {
		wg.Go(func() {
			// Like eager discovery, a failed service does not hide healthy peers.
			_ = t.link.request(ctx, Frame{Kind: "discover", Service: t.service}, nil)
		})
	}
	wg.Wait()
	return ctx.Err()
}

func (v *view) route(ctx context.Context, m string, req mcp.Request) (out mcp.Result, err error) {
	var p map[string]json.RawMessage
	if e := json.Unmarshal(encode(req.GetParams()), &p); e != nil {
		return nil, e
	}
	field := "name"
	if strings.HasPrefix(m, "resources/") {
		field = "uri"
	}
	var name string
	json.Unmarshal(p[field], &name)
	if err := v.discover(ctx, m, name); err != nil {
		return nil, err
	}
	list, t, e := v.resolve(m, name)
	// The SDK annotates 2026 results in place. Keep the cached list immutable.
	if tools, ok := list.(*mcp.ListToolsResult); ok {
		result := *tools
		return &result, nil
	}
	if e != nil || list != nil {
		return list, e
	}
	r := v.r
	start := time.Now()
	r.inflight.Add(1)
	defer func() {
		r.inflight.Add(-1)
		r.calls.Add(1)
		r.elapsed.Add(time.Since(start).Nanoseconds())
		failed := err != nil
		if res, ok := out.(*mcp.CallToolResult); ok && res.IsError {
			failed = true
		}
		if failed {
			r.failed.Add(1)
		}
		entry := logEntry{start, secret()[:16], v.principal, m, t.device + "/" + t.service, time.Since(start).Milliseconds(), failed}
		if field == "name" && nameRE.MatchString(t.original) {
			entry.Target += "/" + t.original
		}
		slog.Info("request", "event", entry)
		r.mu.Lock()
		r.audit = append(r.audit, entry)
		if len(r.audit) > 200 {
			r.audit = r.audit[1:]
		}
		r.mu.Unlock()
	}()
	// The Agent negotiates its own upstream protocol. Preserve application
	// metadata, but do not forward downstream negotiation to a legacy server.
	if raw := p["_meta"]; raw != nil && req.GetSession().ID() == "" {
		var meta map[string]json.RawMessage
		if e := json.Unmarshal(raw, &meta); e != nil {
			return nil, e
		}
		delete(meta, mcp.MetaKeyProtocolVersion)
		delete(meta, mcp.MetaKeyClientInfo)
		delete(meta, mcp.MetaKeyClientCapabilities)
		p["_meta"] = encode(meta)
	}
	p[field] = encode(t.original)
	switch m {
	case "tools/call":
		out = new(mcp.CallToolResult)
	case "prompts/get":
		out = new(mcp.GetPromptResult)
	case "resources/read":
		out = new(mcp.ReadResourceResult)
	default:
		out = new(mcp.ResultBase)
	}
	id := v.bind(req.GetSession().(*mcp.ServerSession), t)
	e = t.link.call(ctx, Frame{Session: id, Service: t.service, Method: m, Data: encode(p)}, out)
	if e != nil {
		return nil, e
	}
	t.rewriteResources(out)
	return out, nil
}

func (t target) rewriteResources(out mcp.Result) {
	rewrite := func(content mcp.Content) {
		switch c := content.(type) {
		case *mcp.ResourceLink:
			c.URI = t.prefix() + c.URI
		case *mcp.EmbeddedResource:
			if c.Resource != nil {
				c.Resource.URI = t.prefix() + c.Resource.URI
			}
		}
	}
	switch data := out.(type) {
	case *mcp.CallToolResult:
		for _, c := range data.Content {
			rewrite(c)
		}
	case *mcp.GetPromptResult:
		for _, m := range data.Messages {
			if m != nil {
				rewrite(m.Content)
			}
		}
	case *mcp.ReadResourceResult:
		for _, item := range data.Contents {
			if item != nil {
				item.URI = t.prefix() + item.URI
			}
		}
	}
}

// Server.ResourceUpdated supports legacy subscriptions and modern listen IDs,
// but broadcasts across the view. Carry a private recipient through the SDK's
// per-listen metadata copies and strip it before writing to the transport.
const recipientKey = "mcp-tunnel/internal-recipient"

func filterResourceUpdates(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "notifications/resources/updated" {
			return next(ctx, method, req)
		}
		params := req.GetParams().(*mcp.ResourceUpdatedNotificationParams)
		recipient, ok := params.Meta[recipientKey].(*mcp.ServerSession)
		if !ok || req.GetSession() != recipient {
			return nil, nil
		}
		clean := *params
		clean.Meta = maps.Clone(params.Meta)
		delete(clean.Meta, recipientKey)
		return next(ctx, method, &mcp.ServerRequest[*mcp.ResourceUpdatedNotificationParams]{Session: recipient, Params: &clean})
	}
}

func (r *Relay) callback(ctx context.Context, d string, p *Peer, f Frame) (any, error) {
	value, ok := r.bindings.Load(f.Session)
	if !ok {
		if f.Kind == "subscription-lost" {
			return nil, nil // Already released, including after a Relay restart.
		}
		return nil, denied
	}
	b := value.(*binding)
	t := b.target
	if t.device != d || t.service != f.Service {
		return nil, denied
	}
	r.mu.Lock()
	current := r.devices[d]
	r.mu.Unlock()
	if current == nil || current.link != p {
		return nil, denied
	}
	s := b.session
	switch f.Kind {
	case "subscription-lost":
		return nil, s.Close()
	case "progress":
		var q mcp.ProgressNotificationParams
		if json.Unmarshal(f.Data, &q) == nil {
			return nil, s.NotifyProgress(ctx, &q)
		}
	case "updated":
		var q mcp.ResourceUpdatedNotificationParams
		if b.view.permit(d, t.service, "@resources") && json.Unmarshal(f.Data, &q) == nil {
			q.URI = t.prefix() + q.URI
			if q.Meta == nil {
				q.Meta = mcp.Meta{}
			}
			q.Meta[recipientKey] = s
			return nil, b.view.server.ResourceUpdated(ctx, &q)
		}
	case "call":
		if f.Method == "sampling" {
			return invoke(ctx, f.Data, s.CreateMessage)
		}
		if f.Method == "elicit" {
			return invoke(ctx, f.Data, s.Elicit)
		}
	}
	return nil, denied
}

func runRelay(ctx context.Context, path string) error {
	r, e := newRelay(ctx, path)
	if e != nil {
		return e
	}
	srv := &http.Server{Addr: r.cfg.Listen, Handler: r.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	go r.watchConfig(ctx, hup, 3*time.Second)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		<-ctx.Done()
		r.mu.Lock()
		for _, d := range r.devices {
			d.link.stop()
		}
		r.invalidate()
		r.mu.Unlock()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	slog.Info("listening", "addr", srv.Addr)
	if e := srv.ListenAndServe(); e != http.ErrServerClosed {
		return e
	}
	<-finished
	return nil
}
