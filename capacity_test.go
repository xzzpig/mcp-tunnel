//go:build !agentonly && !relayonly

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket/wsjson"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestReapViews(t *testing.T) {
	f := setup(t)
	cs := f.client(t, "/home")
	r := f.r
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	server := demoServer()
	for _, v := range r.views {
		v.last = now.Add(-time.Hour)
	}
	makeView := func(last time.Time) *view { return &view{server: server, last: last, done: make(chan struct{})} }
	busy := makeView(time.Time{})
	busy.active = 1
	r.views["busy"] = busy
	expired := makeView(time.Time{})
	r.views["expired"] = expired
	r.reapViewsLocked(now)
	if len(r.views) != 2 || r.views["busy"] != busy {
		t.Fatal("lost live request or session", cs.ID())
	}
	select {
	case <-expired.done:
	default:
		t.Fatal("watcher not closed")
	}
	for i := 0; len(r.views) < maxViews; i++ {
		r.views[fmt.Sprint(i)] = makeView(now.Add(time.Duration(i) * time.Nanosecond))
	}
	r.reapViewsLocked(now)
	if len(r.views) != maxViews-1 || r.views["0"] != nil {
		t.Fatal("LRU eviction failed")
	}
}

func TestControlAcknowledgements(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.url, "http")+"/ws/home", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + f.device}}})
	must(t, err)
	defer conn.CloseNow()
	p := peer(ctx, conn)
	w := onlineWorker()
	w.control = make(chan string, 2)
	go p.run(w.agent.handle)
	must(t, p.send(Frame{Kind: "catalog", Service: "demo", Data: encode(w.info.Load())}))
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d := f.r.devices["home"]
		return d != nil && d.catalogs["demo"] != nil
	})
	for i, op := range []string{"stop", "start", "restart"} {
		req, err := http.NewRequestWithContext(ctx, "POST", f.url+"/api/agents/home/servers/demo/"+op, nil)
		must(t, err)
		req.Header.Set("Authorization", "Bearer "+f.admin)
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		resp.Body.Close()
		if resp.StatusCode != []int{200, 200, 502}[i] {
			t.Fatal(op, resp.StatusCode)
		}
	}
	if <-w.control != "stop" || <-w.control != "start" {
		t.Fatal("unexpected order")
	}
}

func TestBatchControlResults(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.url, "http")+"/ws/home", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + f.device}}})
	must(t, err)
	defer conn.CloseNow()
	// A reconnect must not inherit readiness from the previous socket.
	must(t, wsjson.Write(ctx, conn, Frame{Kind: "catalog-ready"}))
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d := f.r.devices["home"]
		return d != nil && d.catalogReady
	})
	conn.CloseNow()
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		return f.r.devices["home"] == nil
	})
	conn, _, err = websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.url, "http")+"/ws/home", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + f.device}}})
	must(t, err)
	defer conn.CloseNow()
	must(t, wsjson.Write(ctx, conn, Frame{Kind: "catalog", Service: "c", Data: encode(Catalog{Status: "online"})}))
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d := f.r.devices["home"]
		return d != nil && d.catalogs["c"] != nil && !d.catalogReady
	})
	partial, err := http.NewRequestWithContext(ctx, "POST", f.url+"/api/agents/home/restart", nil)
	must(t, err)
	partial.Header.Set("Authorization", "Bearer "+f.admin)
	resPartial, err := http.DefaultClient.Do(partial)
	must(t, err)
	resPartial.Body.Close()
	if resPartial.StatusCode != http.StatusConflict {
		t.Fatal("partial replay accepted", resPartial.StatusCode)
	}
	for _, n := range []string{"a", "b"} {
		must(t, wsjson.Write(ctx, conn, Frame{Kind: "catalog", Service: n, Data: encode(Catalog{Status: "online"})}))
	}
	must(t, wsjson.Write(ctx, conn, Frame{Kind: "catalog-ready"}))
	var d *device
	waitFor(t, func() bool {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		d = f.r.devices["home"]
		return d != nil && d.catalogReady && len(d.catalogs) == 3
	})
	req, err := http.NewRequestWithContext(ctx, "POST", f.url+"/api/agents/home/restart", nil)
	must(t, err)
	req.Header.Set("Authorization", "Bearer "+f.admin)
	type response struct {
		status int
		report controlReport
		err    error
	}
	done := make(chan response, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- response{err: err}
			return
		}
		defer resp.Body.Close()
		var report controlReport
		err = json.NewDecoder(resp.Body).Decode(&report)
		done <- response{resp.StatusCode, report, err}
	}()
	for _, name := range []string{"a", "b", "c"} {
		var cmd Frame
		must(t, wsjson.Read(ctx, conn, &cmd))
		if cmd.Service != name || cmd.Method != "restart" {
			t.Fatal(cmd)
		}
		ack := Frame{Kind: "reply", ID: cmd.ID}
		if name == "b" {
			ack.Error = "queue full"
		}
		must(t, wsjson.Write(ctx, conn, ack))
	}
	res := <-done
	must(t, res.err)
	r := res.report
	if res.status != 502 || r.Success || r.Results["a"].Status != "accepted" || r.Results["b"].Status != "rejected" || r.Results["c"].Status != "accepted" {
		t.Fatal(res)
	}
	// A sent command with no reply has an unknown outcome. Never retry it.
	timed, stop := context.WithTimeout(ctx, 250*time.Millisecond)
	defer stop()
	ch := make(chan controlReport, 1)
	go func() { ch <- d.control(timed, []string{"c", "a", "b"}, "stop") }()
	var cmd Frame
	must(t, wsjson.Read(ctx, conn, &cmd))
	if cmd.Service != "a" {
		t.Fatal(cmd)
	}
	r = <-ch
	if r.Success || r.Results["a"].Status != "unknown" || r.Results["b"].Status != "not_sent" || r.Results["c"].Status != "not_sent" {
		t.Fatal(r)
	}
}
