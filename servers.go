package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/net/http/httpguts"
)

// Decode the public format separately from the effective worker settings.
type serverConfig struct {
	Type, Command, Cwd, URL string
	Args                    []string
	Headers, Env            map[string]string
	Tunnel                  struct {
		Startup     string
		IdleTimeout time.Duration `yaml:"idleTimeout"`
		Timeout     time.Duration
		Concurrency int
		Callbacks   bool
	}
}

type includeConfig struct {
	Path, Prefix  string
	Only, Exclude []string
}

func (c *Config) loadServers(path string, expand func(string) string) error {
	if c.MCPServers == nil && len(c.Include) == 0 {
		return errors.New("agent requires mcpServers or include")
	}
	c.Servers = make(map[string]Service)
	for name, s := range c.MCPServers {
		if err := c.addServer(name, s, expand); err != nil {
			return err
		}
	}
	for i, inc := range c.Include {
		if err := c.importServers(filepath.Dir(path), inc, expand); err != nil {
			return fmt.Errorf("include[%d]: %w", i, err)
		}
	}
	c.MCPServers = nil
	c.Include = nil
	return nil
}

func (c *Config) importServers(base string, inc includeConfig, expand func(string) string) error {
	if inc.Path == "" || len(inc.Only) == 0 {
		return errors.New("path and non-empty only are required")
	}
	path := expand(inc.Path)
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		path = filepath.Join(home, path[2:])
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Decode only selected entries. Other client transports may use unrelated fields.
	var doc struct {
		Servers map[string]yaml.Node `yaml:"mcpServers"`
	}
	if !json.Valid(b) || yaml.Unmarshal(b, &doc) != nil || doc.Servers == nil {
		return errors.New("expected a JSON object with mcpServers")
	}
	all := slices.Contains(inc.Only, "*")
	if all && len(inc.Only) != 1 {
		return errors.New("use the wildcard alone or list exact service names")
	}
	for _, name := range inc.Only {
		if _, ok := doc.Servers[name]; !all && !ok {
			return fmt.Errorf("missing service %q", name)
		}
	}
	for name, node := range doc.Servers {
		if (!all && !slices.Contains(inc.Only, name)) || slices.Contains(inc.Exclude, name) {
			continue
		}
		var cfg serverConfig
		data, err := yaml.Marshal(&node)
		if err != nil {
			return errors.New("invalid service definition")
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if dec.Decode(&cfg) != nil {
			return fmt.Errorf("invalid or unsupported fields in service %q", name)
		}
		if err := c.addServer(inc.Prefix+name, cfg, expand); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) addServer(name string, s serverConfig, expand func(string) string) error {
	if !serviceRE.MatchString(name) {
		return fmt.Errorf("invalid service ID %q", name)
	}
	if _, ok := c.Servers[name]; ok {
		return fmt.Errorf("duplicate service %q", name)
	}
	v := Service{Startup: s.Tunnel.Startup, IdleTimeout: s.Tunnel.IdleTimeout, Timeout: s.Tunnel.Timeout, Concurrency: s.Tunnel.Concurrency, Callbacks: s.Tunnel.Callbacks}
	if v.IdleTimeout < 0 || v.Timeout < 0 || v.Concurrency < 0 || v.Concurrency > 4096 {
		return fmt.Errorf("invalid tunnel limits for %s", name)
	}
	if v.Timeout == 0 {
		v.Timeout = 2 * time.Minute
	}
	if v.Concurrency == 0 {
		v.Concurrency = 8
	}
	if s.Type == "" {
		if s.Command != "" {
			s.Type = "stdio"
		} else {
			s.Type = "http"
		}
	}
	switch s.Type {
	case "stdio":
		switch v.Startup {
		case "":
			v.Startup = "lazy"
		case "lazy", "eager", "manual":
		default:
			return fmt.Errorf("invalid tunnel.startup for %s", name)
		}
		cmd := expand(s.Command)
		if cmd == "" || s.URL != "" || s.Headers != nil {
			return fmt.Errorf("invalid stdio service %s", name)
		}
		v.Command = []string{cmd}
		for _, arg := range s.Args {
			v.Command = append(v.Command, expand(arg))
		}
		v.Dir = expand(s.Cwd)
		v.Env = s.Env
		for k, x := range v.Env {
			v.Env[k] = expand(x)
		}
	case "http", "sse":
		if v.Startup != "" || v.IdleTimeout != 0 {
			return fmt.Errorf("startup and idleTimeout require stdio for %s", name)
		}
		v.URL = expand(s.URL)
		_, valid := parseHTTPAddress(v.URL)
		if s.Command != "" || s.Args != nil || s.Cwd != "" || s.Env != nil || !valid {
			return fmt.Errorf("invalid HTTP or SSE service %s", name)
		}
		v.SSE = s.Type == "sse"
		v.Headers = s.Headers
		for k, x := range v.Headers {
			v.Headers[k] = expand(x)
			if !httpguts.ValidHeaderFieldName(k) || !httpguts.ValidHeaderFieldValue(v.Headers[k]) {
				return fmt.Errorf("invalid upstream HTTP header for service %q", name)
			}
		}
	default:
		return fmt.Errorf("unsupported transport for %s", name)
	}
	c.Servers[name] = v
	return nil
}
