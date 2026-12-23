package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	Listen  string
	Admin   string
	State   string
	Agents  map[string]string
	Clients map[string]Client
	Groups  map[string][]string
	Aliases map[string]string
	OIDC    struct {
		Issuer, Audience, Public string
		Users                    map[string][]string
	}
	Name, Relay, Token string
	Servers            map[string]Service
}
type Client struct {
	Token string
	Allow []string
}
type Service struct {
	Command      []string
	URL, Dir     string
	SSE          bool
	Headers, Env map[string]string
	Timeout      time.Duration
	Concurrency  int
	Callbacks    bool
}

var idRE = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9.-]{0,47}$")
var nameRE = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,128}$")
var variable = regexp.MustCompile("[$][{]([A-Za-z_][A-Za-z0-9_]*)[}]")

func secret() string         { b := make([]byte, 32); rand.Read(b); return hex.EncodeToString(b) }
func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func equal(a, b string) bool { return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
func endpoint(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")))
}

func rules(rs []string) error {
	for _, r := range rs {
		p := strings.Split(r, "/")
		if len(p) != 3 {
			return errors.New("expected device/service/tool rule")
		}
		for i, n := range p {
			if n != "*" && !(i < 2 && idRE.MatchString(n) || i == 2 && (nameRE.MatchString(n) || n == "@resources" || n == "@prompts")) {
				return errors.New("invalid rule segment")
			}
		}
	}
	return nil
}

func allowed(rs []string, d, s, t string) bool {
	for _, rule := range rs {
		p := strings.Split(rule, "/")
		if len(p) != 3 || p[0] != "*" && p[0] != d || p[1] != "*" && p[1] != s {
			continue
		}
		if p[2] == t || p[2] == "*" && !strings.HasPrefix(t, "@") {
			return true
		}
	}
	return false
}

func load(path, mode string) (Config, error) {
	var c Config
	b, e := os.ReadFile(path)
	if e != nil {
		return c, e
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if dec.Decode(&c) != nil {
		return c, errors.New("invalid YAML or unknown field")
	}
	expand := func(s string) string {
		return variable.ReplaceAllStringFunc(s, func(m string) string {
			k := m[2 : len(m)-1]
			v := os.Getenv(k)
			if v == "" {
				e = fmt.Errorf("missing environment variable %s", k)
			}
			return v
		})
	}
	c.State = expand(c.State)
	c.Listen = expand(c.Listen)
	c.Relay = expand(c.Relay)
	c.OIDC.Public = expand(c.OIDC.Public)
	c.OIDC.Audience = expand(c.OIDC.Audience)
	c.OIDC.Issuer = expand(c.OIDC.Issuer)
	if mode == "agent" {
		c.Token = expand(c.Token)
		if !idRE.MatchString(c.Name) || c.Name == "groups" || !endpoint(c.Relay) || len(c.Token) < 32 {
			return c, errors.New("invalid name, relay URL or device token")
		}
		for n, v := range c.Servers {
			v.URL = expand(v.URL)
			v.Dir = expand(v.Dir)
			for i, x := range v.Command {
				v.Command[i] = expand(x)
			}
			if len(v.Command) > 0 && (v.Command[0] == "" || v.SSE || len(v.Headers) > 0) {
				return c, errors.New("invalid stdio service")
			}
			if !idRE.MatchString(n) || (v.URL == "") == (len(v.Command) == 0) || v.Timeout < 0 || v.Concurrency < 0 || v.Concurrency > 4096 {
				return c, fmt.Errorf("invalid service %s", n)
			}
			if v.URL != "" {
				u, err := url.Parse(v.URL)
				if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
					return c, errors.New("invalid upstream URL")
				}
			}
			if v.Timeout == 0 {
				v.Timeout = 2 * time.Minute
			}
			if v.Concurrency == 0 {
				v.Concurrency = 8
			}
			for k, x := range v.Headers {
				v.Headers[k] = expand(x)
			}
			for k, x := range v.Env {
				v.Env[k] = expand(x)
			}
			c.Servers[n] = v
		}
		return c, e
	}
	if mode != "relay" {
		return c, errors.New("expected relay or agent")
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:3000"
	}
	if c.State == "" {
		c.State = path + ".state.json"
	}
	seen := map[string]bool{}
	check := func(s string) string {
		s = expand(s)
		if len(s) < 32 || seen[s] {
			e = errors.New("each key must be unique and at least 32 characters")
		}
		seen[s] = true
		return digest(s)
	}
	c.Admin = check(c.Admin)
	for n, v := range c.Agents {
		if !idRE.MatchString(n) || n == "groups" {
			return c, errors.New("invalid agent id")
		}
		c.Agents[n] = check(v)
	}
	for n, v := range c.Clients {
		if !idRE.MatchString(n) || rules(v.Allow) != nil {
			return c, errors.New("invalid client or grant")
		}
		v.Token = check(v.Token)
		c.Clients[n] = v
	}
	for n, rs := range c.Groups {
		if !idRE.MatchString(n) || rules(rs) != nil {
			return c, errors.New("invalid group")
		}
	}
	for k, v := range c.Aliases {
		if rules([]string{k}) != nil || !nameRE.MatchString(v) {
			return c, errors.New("invalid alias")
		}
	}
	if c.OIDC.Issuer != "" && (!endpoint(c.OIDC.Issuer) || !endpoint(c.OIDC.Public) || c.OIDC.Audience == "") {
		return c, errors.New("OIDC requires issuer, public URL and audience")
	}
	for _, rs := range c.OIDC.Users {
		if rules(rs) != nil {
			return c, errors.New("invalid OIDC grants")
		}
	}
	return c, e
}

func save(path string, value any) error {
	b, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".mcp-tunnel-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}
