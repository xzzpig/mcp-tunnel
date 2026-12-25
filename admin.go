//go:build !agentonly

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

//go:embed admin.html
var page []byte

//go:generate npm --prefix web ci --no-audit --no-fund
//go:generate npm --prefix web run build

//go:embed web/dist/center.js
var centerJS []byte

//go:embed web/dist/center.css
var centerCSS []byte

func newRelay(ctx context.Context, path string) (*Relay, error) {
	r := &Relay{path: path, devices: map[string]*device{}, connecting: map[string]bool{}, views: map[string]*view{}}
	if e := r.reload(ctx); e != nil {
		return nil, e
	}
	return r, nil
}

func (r *Relay) invalidate() {
	for k, v := range r.views {
		close(v.done)
		delete(r.views, k)
	}
}

func (r *Relay) watchConfig(ctx context.Context, hup <-chan os.Signal, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	sweep := time.NewTicker(time.Minute)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-sweep.C:
			r.mu.Lock()
			r.reapViewsLocked(now)
			r.mu.Unlock()
			continue
		case <-tick.C:
		case <-hup:
		}
		if e := r.reload(ctx); e != nil && ctx.Err() == nil {
			slog.Warn("relay reload rejected, keeping current settings")
		}
	}
}

func (r *Relay) reload(ctx context.Context) error {
	r.reloadMu.Lock()
	defer r.reloadMu.Unlock()
	c, e := load(r.path, "relay")
	if e != nil {
		return e
	}
	// Published configurations are immutable. Serialize reloads without blocking requests during discovery.
	old := r.cfg
	if reflect.DeepEqual(old, c) {
		return nil
	}
	if old.Listen != "" && old.Listen != c.Listen {
		return errors.New("restart required for listen changes")
	}
	verifier := r.verifier
	authChanged := old.OIDC.Issuer != c.OIDC.Issuer || old.OIDC.Audience != c.OIDC.Audience
	if c.OIDC.Issuer == "" {
		verifier = nil
	} else if authChanged {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		provider, e := oidc.NewProvider(ctx, c.OIDC.Issuer)
		if e != nil {
			return e
		}
		verifier = provider.Verifier(&oidc.Config{ClientID: c.OIDC.Audience})
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	refresh := !reflect.DeepEqual(old.Aliases, c.Aliases)
	for n, d := range r.devices {
		if old.Agents[n] != c.Agents[n] {
			delete(r.devices, n)
			d.link.stop()
			refresh = true
		}
	}
	for k, v := range r.views {
		changed := v.group != "" && !reflect.DeepEqual(old.Groups[v.group], c.Groups[v.group])
		kind, n, _ := strings.Cut(v.principal, ":")
		if kind == "key" || kind == "path" {
			before, after := old.Clients[n], c.Clients[n]
			changed = changed || before.credential(kind) != after.credential(kind) || !reflect.DeepEqual(before.Allow, after.Allow)
		} else {
			sub := strings.TrimPrefix(v.principal, "oidc:")
			_, exists := c.OIDC.Users[sub]
			changed = changed || authChanged || !exists || !reflect.DeepEqual(old.OIDC.Users[sub], c.OIDC.Users[sub])
		}
		if changed {
			close(v.done)
			delete(r.views, k)
		}
	}
	r.cfg = c
	r.verifier = verifier
	if refresh {
		r.notifyLocked()
	}
	if old.Listen != "" {
		slog.Info("relay configuration reloaded")
	}
	return nil
}

func reply(w http.ResponseWriter, x any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(x)
}

func (r *Relay) dashboard() map[string]any {
	agents := map[string]any{}
	clients := map[string]any{}
	groups := map[string]any{}
	for n := range r.cfg.Agents {
		agents[n] = map[string]any{"online": false}
		if d := r.devices[n]; d != nil {
			agents[n] = map[string]any{"online": true, "syncing": !d.catalogReady, "since": d.since, "services": maps.Clone(d.catalogs)}
		}
	}
	for n, c := range r.cfg.Clients {
		clients[n] = map[string]any{"allow": c.Allow, "pathAuth": c.PathAuth}
	}
	for n, g := range r.cfg.Groups {
		groups[n] = map[string]any{"allow": g}
	}
	// Explicit projection only. Never serialize Config or credential digests.
	return map[string]any{
		"listen": r.cfg.Listen,
		"oidc":   map[string]string{"issuer": r.cfg.OIDC.Issuer, "public": r.cfg.OIDC.Public, "audience": r.cfg.OIDC.Audience},
		"users":  r.cfg.OIDC.Users, "aliases": r.cfg.Aliases,
		"agents": agents, "clients": clients, "groups": groups,
		"calls": r.calls.Load(), "failed": r.failed.Load(),
		"inflight": r.inflight.Load(), "logs": slices.Clone(r.audit),
	}
}

func (r *Relay) api(w http.ResponseWriter, q *http.Request) {
	r.mu.Lock()
	if !equal(r.cfg.Admin, bearer(q)) {
		r.mu.Unlock()
		w.WriteHeader(401)
		return
	}
	if q.URL.Path == "/metrics" {
		online, tools := 0, 0
		for _, d := range r.devices {
			for _, c := range d.catalogs {
				if c.Status == "online" {
					online++
					tools += len(c.Tools)
				}
			}
		}
		count := len(r.devices)
		r.mu.Unlock()
		fmt.Fprintf(w, "tunnel_tools %d\ntunnel_duration_seconds_sum %f\ntunnel_agents %d\ntunnel_services %d\ntunnel_connections_total %d\ntunnel_calls_total %d\ntunnel_failures_total %d\ntunnel_inflight %d\n", tools, float64(r.elapsed.Load())/1e9, count, online, r.joins.Load(), r.calls.Load(), r.failed.Load(), r.inflight.Load())
		return
	}
	if q.Method == "GET" {
		data := r.dashboard()
		switch q.URL.Path {
		case "/api":
			r.mu.Unlock()
			reply(w, data)
		case "/api/servers", "/api/tools":
			items := map[string]any{}
			for d, a := range r.devices {
				for n, c := range a.catalogs {
					if q.URL.Path == "/api/tools" {
						items[d+"/"+n] = c.Tools
					} else {
						items[d+"/"+n] = c.Status
					}
				}
			}
			r.mu.Unlock()
			reply(w, items)

		default:
			r.mu.Unlock()
			k := strings.TrimPrefix(q.URL.Path, "/api/")
			if n, ok := strings.CutPrefix(k, "agents/"); ok {
				if a, ok := data["agents"].(map[string]any)[n]; ok {
					reply(w, a)
					return
				}
			}
			if v, ok := data[k]; ok {
				reply(w, v)
			} else {
				w.WriteHeader(404)
			}
		}
		return
	}
	r.mu.Unlock()
	if q.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	if q.URL.Path == "/api/config/reload" {
		if e := r.reload(q.Context()); e != nil {
			http.Error(w, "reload refused", 400)
			return
		}
		reply(w, true)
		return
	}
	agent, service, op := q.PathValue("agent"), q.PathValue("service"), q.PathValue("op")
	if agent == "" || (op != "start" && op != "restart" && op != "stop" && op != "refresh") {
		w.WriteHeader(404)
		return
	}
	r.mu.Lock()

	if !equal(r.cfg.Admin, bearer(q)) {
		r.mu.Unlock()
		w.WriteHeader(401)
		return
	}
	d := r.devices[agent]
	if d == nil {
		r.mu.Unlock()
		http.Error(w, "offline", 400)
		return
	}
	if service == "" && !d.catalogReady {
		r.mu.Unlock()
		http.Error(w, "agent catalog still syncing", http.StatusConflict)
		return
	}
	if service != "" && d.catalogs[service] == nil {
		r.mu.Unlock()
		http.Error(w, "unknown service", 400)
		return
	}
	if op == "refresh" && (service == "" || !d.catalogs[service].Cached) {
		r.mu.Unlock()
		http.Error(w, "refresh requires a cached catalog", 400)
		return
	}
	var names []string
	for n := range d.catalogs {
		if service == "" || service == n {
			names = append(names, n)
		}
	}
	r.mu.Unlock()
	if len(names) == 0 {
		http.Error(w, "no services", 400)
		return
	}
	ctx, cancel := context.WithTimeout(q.Context(), 10*time.Second)
	defer cancel()
	report := d.control(ctx, names, op)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if !report.Success {
		w.WriteHeader(http.StatusBadGateway)
	}
	json.NewEncoder(w).Encode(report)
}

type controlResult struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}
type controlReport struct {
	Action  string                   `json:"action"`
	Success bool                     `json:"success"`
	Results map[string]controlResult `json:"results"`
}

// All device commands share a deadline and run in deterministic order.
// Rejections are definitive. A lost acknowledgement must not trigger a retry.
func (d *device) control(ctx context.Context, names []string, op string) controlReport {
	report := controlReport{Action: op, Results: make(map[string]controlResult, len(names))}
	slices.Sort(names)
	for _, n := range names {
		report.Results[n] = controlResult{Status: "not_sent"}
	}
	select {
	case d.controls <- struct{}{}:
		defer func() { <-d.controls }()
	case <-ctx.Done():
		return report
	}
	accepted := 0
	for _, n := range names {
		if ctx.Err() != nil || d.link.ctx.Err() != nil {
			break
		}
		err := d.link.request(ctx, Frame{Kind: "control", Method: op, Service: n}, nil)
		var rejected *controlRejected
		switch {
		case err == nil:
			report.Results[n] = controlResult{Status: "accepted"}
			accepted++
		case errors.As(err, &rejected):
			report.Results[n] = controlResult{Status: "rejected", Error: err.Error()}
		default:
			report.Results[n] = controlResult{Status: "unknown", Error: err.Error()}
		}
	}
	report.Success = accepted == len(names)
	return report
}

// The SDK sets its own cache policy after authentication, including for SSE.
type pathResponse struct {
	http.ResponseWriter
	sent bool
}

func (w *pathResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *pathResponse) WriteHeader(status int) {
	if !w.sent {
		w.Header().Set("Cache-Control", "no-store, no-transform")
		w.sent = true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *pathResponse) Write(p []byte) (int, error) {
	if !w.sent {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (r *Relay) handler() http.Handler {
	m := http.NewServeMux()
	for _, path := range []string{"/mcp", "/mcp/{device}", "/mcp/{device}/{service}"} {
		m.HandleFunc(path, r.serveMCP)
	}
	m.HandleFunc("GET /ws/{name}", r.socket)
	for _, path := range []string{"/api", "/api/", "/metrics", "POST /api/agents/{agent}/{op}", "POST /api/agents/{agent}/servers/{service}/{op}"} {
		m.HandleFunc(path, r.api)
	}
	for _, path := range []string{"GET /healthz", "GET /readyz"} {
		m.HandleFunc(path, func(w http.ResponseWriter, q *http.Request) { reply(w, true) })
	}
	m.HandleFunc("GET /.well-known/oauth-protected-resource", func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		o := r.cfg.OIDC
		r.mu.Unlock()
		if o.Issuer == "" {
			w.WriteHeader(404)
			return
		}
		reply(w, map[string]any{"resource": strings.TrimSuffix(o.Public, "/") + "/mcp", "authorization_servers": []string{o.Issuer}})
	})
	m.HandleFunc("GET /center.js", func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(centerJS)
	})
	m.HandleFunc("GET /center.css", func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Write(centerCSS)
	})
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
		w.Write(page)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if rest, ok := strings.CutPrefix(q.URL.Path, "/access/"); ok {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			// Strip credentials before ServeMux can redirect or the SDK can log a URL.
			raw, route, _ := strings.Cut(rest, "/")
			if !pathTokenRE.MatchString(raw) || q.URL.RawPath != "" || (route != "mcp" && !strings.HasPrefix(route, "mcp/")) || path.Clean(route) != route {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if len(q.Header.Values("Authorization")) != 0 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			q = q.Clone(q.Context())
			q.URL.Path = "/" + route
			q.RequestURI = q.URL.RequestURI()
			q.SetPathValue("pathDigest", digest(raw))
			w = &pathResponse{ResponseWriter: w}
		}
		m.ServeHTTP(w, q)
	})
}
