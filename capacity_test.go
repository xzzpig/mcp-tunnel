package main

import (
	"context"
	"fmt"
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
	waitFor(t, func() bool { f.r.mu.Lock(); defer f.r.mu.Unlock(); return f.r.devices["home"].catalogs["demo"] != nil })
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
