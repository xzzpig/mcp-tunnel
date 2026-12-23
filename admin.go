package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

//go:embed admin.html
var page []byte

func newRelay(ctx context.Context, path string) (*Relay, error) {
	r := &Relay{path: path, devices: map[string]*device{}, views: map[string]*view{}, codes: map[string]pairing{}}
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
	for n, d := range r.devices {
		if r.agentKey(n) == "" {
			d.link.stop()
		}
	}
}

func (r *Relay) reload(ctx context.Context) error {
	c, e := load(r.path, "relay")
	if e != nil {
		return e
	}
	var verifier *oidc.IDTokenVerifier
	if c.OIDC.Issuer != "" {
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
	if r.cfg.Listen != "" && (r.cfg.Listen != c.Listen || r.cfg.State != c.State) {
		return errors.New("restart required for listen or state changes")
	}
	s := State{map[string]string{}, map[string]Client{}, map[string][]string{}}
	b, e := os.ReadFile(c.State)
	if e == nil {
		if json.Unmarshal(b, &s) != nil || s.Agents == nil || s.Clients == nil || s.Groups == nil {
			return errors.New("invalid state")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	for n := range s.Agents {
		if _, ok := c.Agents[n]; ok {
			return errors.New("duplicate agent")
		}
	}
	for n, a := range s.Clients {
		if _, ok := c.Clients[n]; ok || rules(a.Allow) != nil {
			return errors.New("invalid persisted client")
		}
	}
	for n, g := range s.Groups {
		if _, ok := c.Groups[n]; ok || rules(g) != nil {
			return errors.New("invalid persisted group")
		}
	}
	r.invalidate()
	for _, d := range r.devices {
		d.link.stop()
	}
	r.cfg = c
	r.state = s
	r.verifier = verifier
	r.codes = map[string]pairing{}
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
	for _, set := range []map[string]string{r.cfg.Agents, r.state.Agents} {
		for n := range set {
			_, fixed := r.cfg.Agents[n]
			agents[n] = map[string]any{"fixed": fixed, "online": false}
			if d := r.devices[n]; d != nil {
				agents[n] = map[string]any{"fixed": fixed, "online": true, "since": d.since, "services": d.catalogs}
			}
		}
	}
	for _, set := range []map[string]Client{r.cfg.Clients, r.state.Clients} {
		for n, c := range set {
			_, fixed := r.cfg.Clients[n]
			clients[n] = map[string]any{"fixed": fixed, "allow": c.Allow}
		}
	}
	for _, set := range []map[string][]string{r.cfg.Groups, r.state.Groups} {
		for n, g := range set {
			_, fixed := r.cfg.Groups[n]
			groups[n] = map[string]any{"fixed": fixed, "allow": g}
		}
	}
	return map[string]any{"aliases": r.cfg.Aliases, "agents": agents, "clients": clients, "groups": groups, "calls": r.calls.Load(), "failed": r.failed.Load(), "inflight": r.inflight.Load(), "logs": r.audit}
}

type change struct {
	Action, Name, Service string
	Allow                 []string
	Code                  string
}

func (r *Relay) modify(x change) (any, error) {
	n := x.Name
	if !idRE.MatchString(n) || rules(x.Allow) != nil {
		return nil, errors.New("invalid name or rules")
	}
	key := secret()
	out := map[string]string{"status": "ok"}
	s := State{maps.Clone(r.state.Agents), maps.Clone(r.state.Clients), maps.Clone(r.state.Groups)}
	switch x.Action {
	case "pair":
		if n == "groups" || r.agentKey(n) != "" {
			return nil, errors.New("device already exists or reserved")
		}
		for k, p := range r.codes {
			if time.Now().After(p.Expires) || p.Name == n {
				delete(r.codes, k)
			}
		}
		r.codes[digest(key)] = pairing{n, time.Now().Add(5 * time.Minute)}
		return map[string]string{"code": key}, nil
	case "redeem":
		p, ok := r.codes[digest(x.Code)]
		if !ok || p.Name != n || time.Now().After(p.Expires) || r.agentKey(n) != "" {
			return nil, denied
		}
		delete(r.codes, digest(x.Code))
		s.Agents[n] = digest(key)
		out["token"] = key
	case "remove-agent":
		if _, ok := s.Agents[n]; !ok {
			return nil, denied
		}
		delete(s.Agents, n)
	case "issue", "policy", "remove-client", "rotate":
		if _, ok := r.cfg.Clients[n]; ok {
			return nil, denied
		}
		c, ok := s.Clients[n]
		if ok == (x.Action == "issue") {
			return nil, errors.New("client name conflict")
		}
		if x.Action == "remove-client" {
			delete(s.Clients, n)
		} else {
			if x.Action != "rotate" {
				c.Allow = x.Allow
			}
			if x.Action != "policy" {
				c.Token = digest(key)
				out["token"] = key
			}
			s.Clients[n] = c
		}
	case "group", "remove-group":
		if _, ok := r.cfg.Groups[n]; ok {
			return nil, denied
		}
		if x.Action == "group" {
			s.Groups[n] = x.Allow
		} else {
			delete(s.Groups, n)
		}
	case "start", "restart", "stop":
		d := r.devices[n]
		if d == nil {
			return nil, errors.New("offline")
		}
		if x.Service != "" && d.catalogs[x.Service] == nil {
			return nil, errors.New("unknown service")
		}
		for service := range d.catalogs {
			if x.Service == "" || x.Service == service {
				go d.link.send(Frame{Kind: "control", Method: x.Action, Service: service})
			}
		}
		return out, nil
	default:
		return nil, errors.New("unknown action")
	}
	if e := save(r.cfg.State, s); e != nil {
		return nil, errors.New("cannot persist state")
	}
	r.state = s
	if x.Action != "redeem" && x.Action != "issue" {
		r.invalidate()
	}
	return out, nil
}

func (r *Relay) api(w http.ResponseWriter, q *http.Request) {
	r.mu.Lock()
	redeem := q.URL.Path == "/pair"
	if !redeem && !equal(r.cfg.Admin, bearer(q)) {
		r.mu.Unlock()
		w.WriteHeader(401)
		return
	}
	if q.URL.Path == "/metrics" {
		defer r.mu.Unlock()
		online, tools := 0, 0
		for _, d := range r.devices {
			for _, c := range d.catalogs {
				if c.Status == "online" {
					online++
					tools += len(c.Tools)
				}
			}
		}
		fmt.Fprintf(w, "tunnel_tools %d\ntunnel_duration_seconds_sum %f\ntunnel_agents %d\ntunnel_services %d\ntunnel_connections_total %d\ntunnel_calls_total %d\ntunnel_failures_total %d\ntunnel_inflight %d\n", tools, float64(r.elapsed.Load())/1e9, len(r.devices), online, r.joins.Load(), r.calls.Load(), r.failed.Load(), r.inflight.Load())
		return
	}
	if q.Method == "GET" && !redeem {
		defer r.mu.Unlock()
		data := r.dashboard()
		switch q.URL.Path {
		case "/api":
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
			reply(w, items)

		default:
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
	var x change
	if agent := q.PathValue("agent"); agent != "" {
		x = change{Action: q.PathValue("op"), Name: agent, Service: q.PathValue("service")}
		if x.Action != "start" && x.Action != "stop" && x.Action != "restart" {
			w.WriteHeader(404)
			return
		}
	} else if q.URL.Path != "/api" && !redeem {
		w.WriteHeader(404)
		return
	} else if json.NewDecoder(http.MaxBytesReader(w, q.Body, 65536)).Decode(&x) != nil {
		w.WriteHeader(400)
		return
	}
	if redeem {
		x.Action = "redeem"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !redeem && !equal(r.cfg.Admin, bearer(q)) {
		w.WriteHeader(401)
		return
	}
	out, e := r.modify(x)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	reply(w, out)
}

func (r *Relay) handler() http.Handler {
	m := http.NewServeMux()
	for _, path := range []string{"/mcp", "/mcp/{device}", "/mcp/{device}/{service}"} {
		m.HandleFunc(path, r.serveMCP)
	}
	m.HandleFunc("GET /ws/{name}", r.socket)
	for _, path := range []string{"/api", "/api/", "/metrics", "POST /pair", "POST /api/agents/{agent}/{op}", "POST /api/agents/{agent}/servers/{service}/{op}"} {
		m.HandleFunc(path, r.api)
	}
	for _, path := range []string{"GET /healthz", "GET /readyz"} {
		m.HandleFunc(path, func(w http.ResponseWriter, q *http.Request) { reply(w, true) })
	}
	m.HandleFunc("GET /.well-known/oauth-protected-resource", func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		o := r.cfg.OIDC
		if o.Issuer == "" {
			w.WriteHeader(404)
			return
		}
		reply(w, map[string]any{"resource": strings.TrimSuffix(o.Public, "/") + "/mcp", "authorization_servers": []string{o.Issuer}})
	})
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
		w.Write(page)
	})
	return m
}
