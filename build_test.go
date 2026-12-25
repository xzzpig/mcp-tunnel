//go:build !agentonly && !relayonly

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise the actual release binaries, including their command-line parsers.
func TestBuildModes(t *testing.T) {
	dir := os.Getenv("MCP_TUNNEL_BIN_DIR")
	if dir == "" {
		t.Skip("set MCP_TUNNEL_BIN_DIR to the output of scripts/build.sh all")
	}
	binary := func(role string) string {
		if role != "" {
			role = "-" + role
		}
		return filepath.Join(dir, "mcp-tunnel"+role+"-"+runtime.GOOS+"-"+runtime.GOARCH)
	}
	check := func(role string, success bool, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, binary(role), args...).CombinedOutput()
		if (err == nil) != success || ctx.Err() != nil {
			t.Fatalf("%s %v: %v %s", role, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if check("", true, "version") != app.Version {
		t.Fatal("full version format changed")
	}
	for role, other := range map[string]string{"agent": "relay", "relay": "agent"} {
		if !strings.Contains(check(role, true, "version"), app.Version+" "+role+" ") || len(check(role, true, "key")) != len(secret()) {
			t.Fatal(role)
		}
		check(role, false, other)
		check(role, false, "demo")
		check(role, false, "init", "-dir", filepath.Join(t.TempDir(), "unused"))
	}
	for _, relay := range []string{"", "relay"} {
		for _, agent := range []string{"", "agent"} {
			t.Run(filepath.Base(binary(relay))+"+"+filepath.Base(binary(agent)), func(t *testing.T) {
				root := filepath.Join(t.TempDir(), "demo")
				check("", true, "init", "-dir", root)
				l, err := net.Listen("tcp", "127.0.0.1:0")
				must(t, err)
				addr := l.Addr().String()
				must(t, l.Close())
				url := "http://" + addr
				var cfg struct {
					Admin   string
					Clients map[string]Client
				}
				launch := func(role, variant string, implicit bool) {
					t.Helper()
					path := filepath.Join(root, role+".json")
					data, err := os.ReadFile(path)
					must(t, err)
					data = bytes.ReplaceAll(data, []byte("127.0.0.1:3000"), []byte(addr))
					must(t, os.WriteFile(path, data, 0600))
					if role == "relay" {
						must(t, json.Unmarshal(data, &cfg))
					}
					check(variant, true, "validate", "-mode", role, "-config", path)
					if variant != "" {
						check(variant, true, "validate", "-config", path)
						other := map[string]string{"agent": "relay", "relay": "agent"}[role]
						check(other, false, "validate", "-mode", role, "-config", path)
					}
					args := []string{"-config", path}
					if variant == "" || !implicit {
						args = append([]string{role}, args...)
					}
					cmd := exec.Command(binary(variant), args...)
					cmd.Stderr = os.Stderr
					must(t, cmd.Start())
					t.Cleanup(func() {
						cmd.Process.Signal(os.Interrupt)
						timeout := time.AfterFunc(8*time.Second, func() { cmd.Process.Kill() })
						defer timeout.Stop()
						if err := cmd.Wait(); err != nil {
							t.Error(role, err)
						}
					})
				}
				launch("relay", relay, agent != "")
				get := func(path string) string {
					req, err := http.NewRequest("GET", url+path, nil)
					must(t, err)
					req.Header.Set("Authorization", "Bearer "+cfg.Admin)
					resp, err := (&http.Client{Timeout: time.Second}).Do(req)
					if err != nil {
						return ""
					}
					defer resp.Body.Close()
					data, err := io.ReadAll(resp.Body)
					must(t, err)
					if resp.StatusCode != 200 {
						return ""
					}
					return string(data)
				}
				waitFor(t, func() bool { return get("/readyz") != "" })
				for _, path := range []string{"/", "/center.js", "/center.css"} {
					if get(path) == "" {
						t.Fatal(path)
					}
				}
				launch("agent", agent, relay != "")
				waitFor(t, func() bool { return strings.Contains(get("/api/servers"), `"pending"`) })
				if !strings.Contains(get("/metrics"), "tunnel_tools 0\n") {
					t.Fatal("discovery ran before first list")
				}
				cs := fixture{url: url, key: cfg.Clients["assistant"].Token}.client(t, "/home/demo")
				tools, err := cs.ListTools(t.Context(), nil)
				must(t, err)
				if len(tools.Tools) != 1 || tools.Tools[0].Name != "hello" {
					t.Fatal(tools)
				}
				if !strings.Contains(get("/metrics"), "tunnel_tools 1\n") {
					t.Fatal("missing cached tool")
				}
				result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "hello"})
				must(t, err)
				if result.IsError || !strings.Contains(string(encode(result.Content)), "Hello from the private network") {
					t.Fatal(result)
				}
			})
		}
	}
}
