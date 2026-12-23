package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"go.yaml.in/yaml/v3"
)

func TestBaseURLs(t *testing.T) {
	for _, raw := range []string{"https://example.org/path", "http://localhost:3000", "https://example.org/a%3Fb", "https://example.org/a%23b"} {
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
	for _, k := range []string{"home/demo/*", "home/demo/@resources", "home/demo/@prompts", "*/demo/tool", "home/*/tool", "groups/demo/tool", "home/web_api/hello"} {
		relay["aliases"] = map[string]string{k: "greet"}
		check("relay", relay, k == "home/web_api/hello")
	}
	for _, n := range []int{-1, 0, 4097} {
		check("agent", map[string]any{"name": "home", "token": secret(), "relay": "https://example.org", "mcpServers": map[string]any{"demo": map[string]any{"command": "demo", "tunnel": map[string]int{"concurrency": n}}}}, n == 0)
	}
}

// Execute the workflow's actual release step against a shell function, never GitHub.
func TestReleaseFlags(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash required")
	}
	data, err := os.ReadFile(".github/workflows/ci.yaml")
	must(t, err)
	var workflow struct {
		Jobs map[string]struct{ Steps []struct{ Name, Run string } }
	}
	must(t, yaml.Unmarshal(data, &workflow))
	var script string
	for _, step := range workflow.Jobs["release"].Steps {
		if step.Name == "Publish tagged release" {
			script = step.Run
		}
	}
	if script == "" {
		t.Fatal("missing release step")
	}
	for _, tag := range []string{"v1.0.0", "v1.0.0-rc.1", "v1.2.3-beta.2", "v1.0.0-alpha.1", "v1.0.0+build-42"} {
		cmd := exec.Command(bash, "-eu", "-c", "gh() { printf '%s\\n' \"$@\"; }\n"+script)
		cmd.Env = []string{"GITHUB_REF_NAME=" + tag, "PATH="}
		cmd.Dir = t.TempDir()
		out, err := cmd.CombinedOutput()
		must(t, err)
		pre := strings.Contains(strings.Split(tag, "+")[0], "-")
		if !strings.HasPrefix(string(out), "release\ncreate\n"+tag+"\n") || strings.Contains(string(out), "--prerelease") != pre || strings.Contains(string(out), "--latest=false") != pre {
			t.Fatal(tag, string(out))
		}
	}
}
