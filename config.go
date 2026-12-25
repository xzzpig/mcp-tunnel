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
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"
	"golang.org/x/net/idna"
)

type Config struct {
	Listen  string
	Admin   string
	Agents  map[string]string
	Clients map[string]Client
	Groups  map[string][]string
	Aliases map[string]string
	OIDC    struct {
		Issuer, Audience, Public string
		Users                    map[string][]string
	}
	Name, Relay, Token string
	MCPServers         map[string]serverConfig `yaml:"mcpServers" json:"-"`
	Include            []includeConfig         `json:"-"`
	Servers            map[string]Service      `yaml:"-"`
}
type Client struct {
	PathAuth bool `yaml:"pathAuth,omitempty" json:"pathAuth,omitempty"`
	Token    string
	Allow    []string
}
type Service struct {
	Startup      string
	IdleTimeout  time.Duration
	Command      []string
	URL, Dir     string
	SSE          bool
	Headers, Env map[string]string
	Timeout      time.Duration
	Concurrency  int
	Callbacks    bool
}

var pathTokenRE = regexp.MustCompile("^[A-Za-z0-9_-]{32,128}$")
var idRE = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9.-]{0,47}$")
var serviceRE = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,47}$")
var nameRE = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,128}$")
var variable = regexp.MustCompile("[$][{]([A-Za-z_][A-Za-z0-9_]*)[}]")

func secret() string         { b := make([]byte, 32); rand.Read(b); return hex.EncodeToString(b) }
func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func equal(a, b string) bool { return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// Browsers treat hosts ending in a number as IPv4, even in octal, hex or
// shortened forms. Only a canonical dotted decimal address is unambiguous.
var numericHost = regexp.MustCompile(`(?i)(^|\.)([0-9]+|0x[0-9a-f]*)\.?$`)

// Like browser host parsing, apply UTS #46 mappings without imposing STD3
// restrictions on names such as mcp_host or hyphen checks on us--east.
var hostMapping = idna.New(idna.MapForLookup(), idna.StrictDomainName(false), idna.CheckHyphens(false))
var zoneID = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)

func parseHTTPAddress(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		strings.Contains(raw, "\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 ||
		strings.HasSuffix(u.Host, ":") {
		return nil, false
	}
	// url.Parse leaves the query unescaped and does not check port bounds.
	if _, err := url.PathUnescape(raw); err != nil {
		return nil, false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, false
		}
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		// net/url decodes the RFC 6874 %25 delimiter before netip sees it.
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || (ip.Zone() != "" && !zoneID.MatchString(ip.Zone())) {
			return nil, false
		}
	} else {
		mapped, err := hostMapping.ToASCII(host)
		if err != nil || mapped == "" || strings.ContainsAny(host, ":%") {
			return nil, false
		}
		if numericHost.MatchString(mapped) {
			// Parse the original spelling, not its mapped equivalent.
			if ip, err := netip.ParseAddr(host); err != nil || !ip.Is4() {
				return nil, false
			}
		}
	}
	return u, true
}

func endpoint(raw string) bool {
	u, ok := parseHTTPAddress(raw)
	if !ok || u.User != nil || strings.Contains(u.Host, "%") || strings.ContainsAny(raw, "?#") {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "https" || host == "127.0.0.1" || strings.EqualFold(host, "localhost") || host == "::1"
}

func rules(rs []string) error {
	for _, r := range rs {
		p := strings.Split(r, "/")
		if len(p) != 3 {
			return errors.New("expected device/service/tool rule")
		}
		for i, n := range p {
			if n != "*" && !(i == 0 && idRE.MatchString(n) || i == 1 && serviceRE.MatchString(n) || i == 2 && (nameRE.MatchString(n) || n == "@resources" || n == "@prompts")) {
				return errors.New("invalid rule segment")
			}
		}
	}
	return nil
}

func matchService(rule, d, s string) (string, bool) {
	p := strings.Split(rule, "/")
	if len(p) != 3 || p[0] != "*" && p[0] != d || p[1] != "*" && p[1] != s {
		return "", false
	}
	return p[2], true
}

func allowed(rs []string, d, s, t string) bool {
	for _, rule := range rs {
		tool, ok := matchService(rule, d, s)
		if !ok {
			continue
		}
		if tool == t || tool == "*" && !strings.HasPrefix(t, "@") {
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
	if dec.Decode(&c) != nil || dec.Decode(new(any)) != io.EOF {
		if mode == "agent" {
			return c, errors.New("invalid Agent config or unknown field: use mcpServers or include, with a string command and separate args")
		}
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
		if err := c.loadServers(path, expand); err != nil {
			return c, err
		}
		return c, e
	}
	if mode != "relay" {
		return c, errors.New("expected relay or agent")
	}
	if c.Include != nil || c.MCPServers != nil {
		return c, errors.New("mcpServers and include are Agent settings")
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:3000"
	}
	seen := map[string]bool{}
	check := func(s string) string {
		if len(s) < 32 || seen[s] {
			e = errors.New("each key must be unique and at least 32 characters")
		}
		seen[s] = true
		return digest(s)
	}
	c.Admin = check(expand(c.Admin))
	for n, v := range c.Agents {
		if !idRE.MatchString(n) || n == "groups" {
			return c, errors.New("invalid agent id")
		}
		c.Agents[n] = check(expand(v))
	}
	for n, v := range c.Clients {
		if !idRE.MatchString(n) || rules(v.Allow) != nil {
			return c, errors.New("invalid client or grant")
		}
		raw := expand(v.Token)
		if v.PathAuth && !pathTokenRE.MatchString(raw) {
			return c, errors.New("pathAuth requires a token of 32-128 letters, digits, underscores or hyphens")
		}
		v.Token = check(raw)
		c.Clients[n] = v
	}
	for n, rs := range c.Groups {
		if !idRE.MatchString(n) || rules(rs) != nil {
			return c, errors.New("invalid group")
		}
	}
	for k, v := range c.Aliases {
		parts := strings.Split(k, "/")
		if len(parts) != 3 || !idRE.MatchString(parts[0]) || parts[0] == "groups" || !serviceRE.MatchString(parts[1]) || !nameRE.MatchString(parts[2]) || !nameRE.MatchString(v) {
			return c, fmt.Errorf("invalid alias %q: expected exact device/service/tool and a valid tool name", k)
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
