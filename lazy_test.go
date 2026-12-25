//go:build !agentonly && !relayonly

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Run the real SDK over pipes. A unique marker survives each process exit.
func TestStdioChild(t *testing.T) {
	dir := os.Getenv("TEST_STDIO_DIR")
	if dir == "" {
		return
	}
	f, err := os.CreateTemp(dir, "start-")
	must(t, err)
	must(t, f.Close())
	for {
		if _, err := os.Stat(filepath.Join(dir, "hold")); os.IsNotExist(err) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dir, "fail")); err == nil {
		os.Exit(1)
	}
	if err := demoServer().Run(t.Context(), &mcp.StdioTransport{}); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func stdioService(t *testing.T, mode string) (Service, func() int) {
	dir := t.TempDir()
	exe, err := os.Executable()
	must(t, err)
	return Service{Startup: mode, Command: []string{exe, "-test.run=^TestStdioChild$"}, Env: map[string]string{"TEST_STDIO_DIR": dir, "GORACE": "atexit_sleep_ms=0"}, Timeout: 8 * time.Second, Concurrency: 4}, func() int {
		files, err := filepath.Glob(filepath.Join(dir, "start-*"))
		must(t, err)
		return len(files)
	}
}

func (f fixture) startStdio(t *testing.T, services map[string]Service) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		new(agentTunnel).run(ctx, Config{Name: "home", Token: f.device, Relay: f.url, Servers: services})
	}()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d := f.r.devices["home"]
		return d != nil && d.catalogReady && len(d.catalogs) == len(services)
	})
}

func (f fixture) command(t *testing.T, action, status string) {
	req, err := http.NewRequest("POST", f.url+"/api/agents/home/servers/demo/"+action, nil)
	must(t, err)
	req.Header.Set("Authorization", "Bearer "+f.admin)
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		return f.r.devices["home"].catalogs["demo"].Status == status
	})
}

func TestStdioLazy(t *testing.T) {
	f := setup(t)
	svc, starts := stdioService(t, "lazy")
	svc.IdleTimeout = 100 * time.Millisecond
	other, hidden := stdioService(t, "lazy")
	f.startStdio(t, map[string]Service{"demo": svc, "private": other})
	c := f.client(t, "")
	if starts() != 0 {
		t.Fatal("initialization started a process")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			l, err := c.ListTools(t.Context(), nil)
			if err != nil || len(l.Tools) != 1 || l.Tools[0].Name != "home__demo__greet" {
				t.Errorf("list %v %v", l, err)
			}
		})
	}
	wg.Wait()
	p, err := c.ListPrompts(t.Context(), nil)
	must(t, err)
	r, err := c.ListResources(t.Context(), nil)
	must(t, err)
	if len(p.Prompts) != 1 || len(r.Resources) != 1 || starts() != 1 || hidden() != 0 {
		t.Fatal("discovery not shared or unauthorized launch")
	}
	call := func() {
		res, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "home__demo__greet"})
		must(t, err)
		if res.IsError || len(res.Content) != 1 {
			t.Fatal("unexpected tool result")
		}
	}
	call()
	call()
	if starts() != 2 {
		t.Fatal("business session not reused")
	}
	f.command(t, "refresh", "online")
	waitFor(t, func() bool { return starts() == 3 })
	time.Sleep(1300 * time.Millisecond)
	call()
	if starts() != 4 {
		t.Fatal("idle session not reaped or catalog lost")
	}
	f.command(t, "stop", "stopped")
	l, err := c.ListTools(t.Context(), nil)
	must(t, err)
	if len(l.Tools) != 0 || starts() != 4 {
		t.Fatal("stop undone by list")
	}
	f.command(t, "start", "online")
	if starts() != 5 {
		t.Fatal("start should rebuild the catalog")
	}
}

func TestStdioDiscoveryLimit(t *testing.T) {
	f := setup(t)
	svc, starts := stdioService(t, "lazy")
	hold := filepath.Join(svc.Env["TEST_STDIO_DIR"], "hold")
	must(t, os.WriteFile(hold, nil, 0600))
	defer os.Remove(hold)
	services := map[string]Service{}
	for i := range 5 {
		services[fmt.Sprintf("s%d", i)] = svc
	}
	f.r.mu.Lock()
	cl := f.r.cfg.Clients["me"]
	cl.Allow = []string{"home/*/*"}
	f.r.cfg.Clients["me"] = cl
	f.r.mu.Unlock()
	f.startStdio(t, services)
	c := f.client(t, "")
	done := make(chan error, 1)
	go func() {
		l, e := c.ListTools(t.Context(), nil)
		if e == nil && len(l.Tools) != 5 {
			e = fmt.Errorf("partial list: %d", len(l.Tools))
		}
		done <- e
	}()
	waitFor(t, func() bool { return starts() >= 2 })
	time.Sleep(100 * time.Millisecond)
	count := starts()
	must(t, os.Remove(hold))
	must(t, <-done)
	if count != 2 || starts() != 5 {
		t.Fatalf("blocked %d, total %d", count, starts())
	}
}

func TestStdioManualAndDirectCall(t *testing.T) {
	for _, mode := range []string{"lazy", "manual", "eager"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			svc, starts := stdioService(t, mode)
			f.startStdio(t, map[string]Service{"demo": svc})
			c := f.client(t, "/home/demo")
			if mode == "manual" {
				l, err := c.ListTools(t.Context(), nil)
				must(t, err)
				if starts() != 0 || len(l.Tools) != 0 {
					t.Fatal("manual service woke")
				}
				f.command(t, "start", "online")
			}
			if mode == "eager" {
				waitFor(t, func() bool {
					f.r.mu.Lock()
					defer f.r.mu.Unlock()
					return f.r.devices["home"].catalogs["demo"].Status == "online"
				})
				if starts() != 1 {
					t.Fatal("missing eager discovery")
				}
			}
			_, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "greet"})
			must(t, err)
			if starts() != 2 {
				t.Fatal("direct call did not use distinct session")
			}
		})
	}
}

func TestDiscoveryScope(t *testing.T) {
	v := view{r: &Relay{}, grants: []string{"home/demo/*", "home/db/read", "home/files/@resources"}, group: "g", filter: []string{"home/demo/hello", "home/db/write", "home/files/@resources"}}
	for _, tc := range []struct {
		service, method, name string
		want                  bool
	}{
		{"demo", "tools/list", "", true}, {"demo", "tools/call", "home__db__read", false},
		{"demo", "prompts/list", "", false}, {"db", "tools/list", "", false},
		{"files", "resources/read", "gateway://home/files/a", true}, {"files", "tools/list", "", false},
	} {
		if v.needsCatalog("home", tc.service, tc.method, tc.name) != tc.want {
			t.Errorf("%+v", tc)
		}
	}
}

func TestLazyStopAfterFailedRefresh(t *testing.T) {
	f := setup(t)
	svc, starts := stdioService(t, "lazy")
	f.startStdio(t, map[string]Service{"demo": svc})
	c := f.client(t, "/home/demo")
	call := func() { _, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "greet"}); must(t, err) }
	call()
	fail := filepath.Join(svc.Env["TEST_STDIO_DIR"], "fail")
	must(t, os.WriteFile(fail, nil, 0600))
	f.command(t, "refresh", "pending")
	f.command(t, "stop", "stopped")
	must(t, os.Remove(fail))
	f.command(t, "start", "online")
	call()
	if starts() != 5 {
		t.Fatalf("expected a fresh business process, got %d launches", starts())
	}
}

func TestLateStdioRegistration(t *testing.T) {
	f := setup(t)
	updates := make(chan struct{}, 2)
	client := mcp.NewClient(app, &mcp.ClientOptions{ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { updates <- struct{}{} }})
	c, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: f.url + "/mcp", HTTPClient: &http.Client{Transport: headers{"Authorization": "Bearer " + f.key}}}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	must(t, err)
	defer c.Close()
	l, err := c.ListTools(t.Context(), nil)
	must(t, err)
	if len(l.Tools) != 0 {
		t.Fatal("unexpected initial tools")
	}
	svc, starts := stdioService(t, "lazy")
	f.startStdio(t, map[string]Service{"demo": svc})
	select {
	case <-updates:
	case <-time.After(5 * time.Second):
		t.Fatal("no list_changed on late registration")
	}
	l, err = c.ListTools(t.Context(), nil)
	must(t, err)
	if len(l.Tools) != 1 || starts() != 1 {
		t.Fatal("missing late service")
	}
}

func TestLazyToolGrant(t *testing.T) {
	f := setup(t)
	svc, starts := stdioService(t, "lazy")
	f.startStdio(t, map[string]Service{"demo": svc})
	c := f.client(t, "/groups/public")
	for _, name := range []string{"home__demo__write", "home__demo__hello"} {
		if _, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: name}); err == nil || starts() != 0 {
			t.Fatal("denied tool triggered discovery", name)
		}
	}
	_, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "home__demo__greet"})
	must(t, err)
}
