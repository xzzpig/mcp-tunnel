package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestImportServers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("ARG", "hello world")
	path := filepath.Join(dir, "agent.yaml")
	ext := filepath.Join(dir, ".mcp.json")
	write := func(name, s string) { t.Helper(); must(t, os.WriteFile(name, []byte(s), 0600)) }
	base := "name: home\nrelay: https://example.org\ntoken: " + secret() + "\n"
	source := `{"mcpServers":{"some_tool":{"command":"tool","args":["${ARG}"],"cwd":"work","env":{"X":"${ARG}"},"tunnel":{"concurrency":1,"timeout":"30s","startup":"manual","idleTimeout":"5m","callbacks":true}},"private":{"type":"unsupported","extra":true},"web":{"type":"sse","url":"http://localhost/sse","headers":{"X":"${ARG}"}}}}`
	write(ext, source)
	write(path, base+`mcpServers:
  local: {command: demo}
  inline: {url: "https://example.org/mcp"}
include:
  - path: .mcp.json
    only: [some_tool]
    prefix: work-
  - path: ~/.mcp.json
    only: ["*"]
    exclude: [private, some_tool]
`)
	c, err := load(path, "agent")
	must(t, err)
	a := c.Servers["work-some_tool"]
	if c.Servers["local"].Startup != "lazy" || len(c.Servers) != 4 || !reflect.DeepEqual(a.Command, []string{"tool", "hello world"}) || a.Dir != "work" || a.Env["X"] != "hello world" || a.Timeout != 30*time.Second || a.Concurrency != 1 || !a.Callbacks || a.Startup != "manual" || a.IdleTimeout != 5*time.Minute {
		t.Fatal("stdio settings")
	}
	if !c.Servers["web"].SSE || c.Servers["web"].Headers["X"] != "hello world" || c.Servers["inline"].Concurrency != 8 || c.Servers["inline"].Timeout != 2*time.Minute {
		t.Fatal("http settings")
	}
	write(ext, `{"mcpServers":{}}`)
	if _, err = load(path, "agent"); err == nil {
		t.Fatal("missing selection accepted")
	}
	write(ext, source)
	for _, bad := range []string{
		"mcpServers: {s: {command: tool, tunnel: {startup: unknown}}}",
		"mcpServers: {s: {command: tool, tunnel: {idleTimeout: -2s}}}",
		"mcpServers: {s: {url: https://example.org, tunnel: {startup: lazy}}}",
		"mcpServers: {s: {url: https://example.org, tunnel: {idleTimeout: 3m}}}",
		"servers: {}", "mcpServers: {s: {command: [tool]}}", "mcpServers: {s: {command: tool, timeout: 3s}}",
		"mcpServers: {s: {type: stdio, url: https://example.org}}", "mcpServers: {s: {type: http, command: tool}}",
		"mcpServers: {s: {url: https://example.org, sse: true}}", "mcpServers: {s: {command: tool, dir: /}}",
		"include: [{path: .mcp.json}]", "include: [{path: .mcp.json, only: []}]", "include: [{path: .mcp.json, only: [private]}]",
		"include: [{path: .mcp.json, only: [web]}, {path: .mcp.json, only: [web]}]",
		"mcpServers: {web: {command: tool}}\ninclude: [{path: .mcp.json, only: [web]}]",
		"include: [{path: absent, only: [web]}]",
	} {
		write(path, base+bad)
		if _, err := load(path, "agent"); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestInvalidUpstreamHeaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.yaml")
	t.Setenv("TEST_HEADER", "example\n")
	base := "name: home\nrelay: https://example.org\ntoken: " + secret() + "\nmcpServers:\n  demo:\n    url: http://localhost/mcp\n    headers:\n"
	for _, header := range []string{"      Invalid Name: value", "      Authorization: |\n        Bearer example", "      X-Test: ${TEST_HEADER}"} {
		must(t, os.WriteFile(path, []byte(base+header+"\n"), 0600))
		_, err := load(path, "agent")
		if err == nil || !strings.Contains(err.Error(), "HTTP header") || strings.Contains(err.Error(), "example") {
			t.Errorf("expected a header error without values, got %v", err)
		}
	}
	must(t, os.WriteFile(path, []byte(base+"      Authorization: |-\n        Bearer example\n"), 0600))
	_, err := load(path, "agent")
	must(t, err)
}
