package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func TestBaseURLs(t *testing.T) {
	for _, raw := range []string{"https:gateway.example.org", "https://example.org/a%ZZ", "http://127.1", "https://example.org:", "https://example.org:65536", "https://example.org:0", "https://example.org/a b", "https://@gateway.example.org"} {
		if endpoint(raw) {
			t.Fatalf("accepted invalid URL %q", raw)
		}
	}
	for _, raw := range []string{"https://example.org/path", "http://localhost:3000", "http://LOCALHOST:3000", "http://[::1]:3000", "https://example.org/a%3Fb", "https://example.org/a%23b"} {
		if !endpoint(raw) {
			t.Fatal(raw)
		}
		for _, suffix := range []string{"?", "?x=1", "#", "#part"} {
			if endpoint(raw + suffix) {
				t.Fatal(raw + suffix)
			}
		}
	}
}

func TestSchemaAndRuntime(t *testing.T) {
	data, err := os.ReadFile("examples/config.schema.json")
	must(t, err)
	var schema jsonschema.Schema
	must(t, json.Unmarshal(data, &schema))
	resolved, err := schema.Resolve(nil)
	must(t, err)
	path := filepath.Join(t.TempDir(), "config.json")
	check := func(mode string, doc map[string]any, valid bool) {
		t.Helper()
		b := encode(doc)
		var instance any
		must(t, json.Unmarshal(b, &instance))
		must(t, os.WriteFile(path, b, 0600))
		c, loadErr := load(path, mode)
		schemaErr := resolved.Validate(instance)
		if (loadErr == nil) != valid || (schemaErr == nil) != valid {
			t.Fatalf("expected valid=%v: load=%v schema=%v", valid, loadErr, schemaErr)
		}
		if valid && mode == "agent" && c.Servers["demo"].Concurrency != 8 {
			t.Fatal("zero concurrency should use default")
		}
		if valid && mode == "relay" && len(c.Clients["me"].Allow) != 0 {
			t.Fatal("omitted grants must deny")
		}
	}
	relay := map[string]any{"admin": secret(), "clients": map[string]any{"me": map[string]any{"token": secret()}}}
	check("relay", relay, true)
	client := relay["clients"].(map[string]any)["me"].(map[string]any)
	for _, flag := range []any{true, false, "true", 1} {
		client["pathAuth"] = flag
		_, ok := flag.(bool)
		check("relay", relay, ok)
	}
	client["token"] = "${CLIENT_TOKEN}"
	for _, token := range []string{secret(), secret() + "/", secret() + "?", strings.Repeat("a", 129)} {
		t.Setenv("CLIENT_TOKEN", token)
		client["pathAuth"] = false
		check("relay", relay, true)
		client["pathAuth"] = true
		must(t, os.WriteFile(path, encode(relay), 0600))
		if _, err := load(path, "relay"); (err == nil) != pathTokenRE.MatchString(token) || (err != nil && strings.Contains(err.Error(), token)) {
			t.Fatal("unexpected path token validation")
		}
	}
	client["token"] = secret()
	delete(client, "pathAuth")
	for _, k := range []string{"home/demo/*", "home/demo/@resources", "home/demo/@prompts", "*/demo/tool", "home/*/tool", "groups/demo/tool", "home/web_api/hello"} {
		relay["aliases"] = map[string]string{k: "greet"}
		check("relay", relay, k == "home/web_api/hello")
	}
	for _, n := range []int{-1, 0, 4097} {
		check("agent", map[string]any{"name": "home", "token": secret(), "relay": "https://example.org", "mcpServers": map[string]any{"demo": map[string]any{"command": "demo", "tunnel": map[string]int{"concurrency": n}}}}, n == 0)
	}
}

func TestReleaseMetadata(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash required")
	}
	const pre = "--prerelease --latest=false"
	for _, tc := range []struct{ ref, tag, flags string }{
		{"dev", "dev-0123456789ab", ""},
		{"v1.0.0", "v1.0.0", ""},
		{"v1.0.0-rc.1", "v1.0.0-rc.1", pre},
		{"v1.2.3-beta.2", "v1.2.3-beta.2", pre},
		{"v1.0.0-alpha.1", "v1.0.0-alpha.1", pre},
		{"v1.0.0+build-42", "v1.0.0_build-42", ""},
		{"v1.0.0-rc.1+build.3", "v1.0.0-rc.1_build.3", pre},
		{"v0.0.0-dev.88", "", ""}, {"vbad/name", "", ""}, {strings.Repeat("v", 129), "", ""},
	} {
		cmd := exec.Command(bash, "scripts/release-meta.sh")
		cmd.Env = []string{"GITHUB_REF_NAME=" + tc.ref, "GITHUB_REPOSITORY=Xzzpig/mcp-tunnel", "GITHUB_RUN_NUMBER=123", "GITHUB_SHA=0123456789abcdef0123456789abcdef01234567"}
		out, err := cmd.Output()
		if tc.tag == "" {
			if err == nil {
				t.Fatal("invalid tag accepted", tc.ref)
			}
			continue
		}
		must(t, err)
		version := strings.TrimPrefix(tc.ref, "v")
		app, rolling := version, ""
		if tc.ref == "dev" {
			version, app, rolling = "0.0.0-dev.123", tc.tag, "ghcr.io/xzzpig/mcp-tunnel:dev"
		}
		want := "image=ghcr.io/xzzpig/mcp-tunnel:" + tc.tag + "\nrolling=" + rolling + "\nchart_version=" + version + "\napp_version=" + app + "\nchart_root=oci://ghcr.io/xzzpig/charts\nrelease_flags=" + tc.flags + "\n"
		if string(out) != want {
			t.Fatal(tc.ref, string(out))
		}
	}
}

func TestURLConfigurationMatrix(t *testing.T) {
	data, err := os.ReadFile("testdata/urls.json")
	must(t, err)
	var cases []struct {
		URL, RelayOutput string
		Relay, Upstream  bool
	}
	must(t, json.Unmarshal(data, &cases))
	if len(cases) == 0 {
		t.Fatal("empty URL matrix")
	}
	path := filepath.Join(t.TempDir(), "agent.json")
	for _, tc := range cases {
		for _, role := range []string{"relay", "http", "sse"} {
			t.Run(role+"/"+tc.URL, func(t *testing.T) {
				relay, upstream, mode, want := "https://example.org", tc.URL, role, tc.Upstream
				if role == "relay" {
					relay, upstream, mode, want = tc.URL, "http://nas:8080/mcp", "http", tc.Relay
				}
				cfg := map[string]any{"relay": relay, "token": secret(), "name": "home", "mcpServers": map[string]any{"demo": map[string]string{"type": mode, "url": upstream}}}
				must(t, os.WriteFile(path, encode(cfg), 0600))
				got, err := load(path, "agent")
				if (err == nil) != want {
					t.Fatalf("want valid=%v, got %v", want, err)
				}
				if want && (got.Relay != relay || got.Servers["demo"].URL != upstream) {
					t.Fatal("unexpected address rewrite")
				}
			})
		}
	}
}
