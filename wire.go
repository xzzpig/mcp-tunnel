package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var app = &mcp.Implementation{Name: "mcp-tunnel", Version: "1.0.0-rc.1"}

type Catalog struct {
	Tools     []*mcp.Tool
	Prompts   []*mcp.Prompt
	Resources []*mcp.Resource
	Templates []*mcp.ResourceTemplate
	Status    string
	Cached    bool `json:",omitempty"`
}
type Frame struct {
	ID, Kind, Method, Service, Session, Error string
	Data                                      json.RawMessage
}

func encode(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

type Peer struct {
	legacyRelay      bool // Older Relays cannot request a cold catalog.
	ws               *websocket.Conn
	ctx              context.Context
	stop             context.CancelFunc
	pending, running sync.Map
}

func peer(parent context.Context, ws *websocket.Conn) *Peer {
	ctx, cancel := context.WithCancel(parent)
	ws.SetReadLimit(64 << 20)
	return &Peer{ws: ws, ctx: ctx, stop: cancel}
}

func (p *Peer) send(f Frame) error {
	ctx, cancel := context.WithTimeout(p.ctx, 20*time.Second)
	defer cancel()
	err := wsjson.Write(ctx, p.ws, f)
	if err != nil {
		p.stop()
	}
	return err
}

func (p *Peer) call(ctx context.Context, f Frame, out any) error {
	f.Kind = "call"
	return p.request(ctx, f, out)
}

// A negative acknowledgement is distinct from a transport failure: only the
// former proves that the Agent rejected a control command.
type controlRejected struct{ reason string }

func (e *controlRejected) Error() string { return e.reason }

func (p *Peer) request(ctx context.Context, f Frame, out any) error {
	f.ID = secret()
	ch := make(chan Frame, 1)
	p.pending.Store(f.ID, ch)
	defer p.pending.Delete(f.ID)
	if f.Kind == "control" {
		// Include the write in the device-wide deadline. A failed WebSocket
		// write makes this connection unusable, so skip the remaining services.
		if err := wsjson.Write(ctx, p.ws, f); err != nil {
			p.stop()
			return err
		}
	} else if err := p.send(f); err != nil {
		return err
	}
	select {
	case <-p.ctx.Done():
		return errors.New("tunnel closed")
	case <-ctx.Done():
		if f.Kind != "control" {
			p.send(Frame{Kind: "cancel", ID: f.ID})
		}
		return ctx.Err()
	case reply := <-ch:
		if reply.Error != "" {
			if f.Kind == "control" {
				return &controlRejected{reply.Error}
			}
			return errors.New(reply.Error)
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(reply.Data, out)
	}
}

func (p *Peer) run(handle func(context.Context, Frame) (any, error)) {
	defer p.stop()
	defer p.ws.CloseNow()
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-p.ctx.Done():
				return
			case <-t.C:
				ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
				err := p.ws.Ping(ctx)
				cancel()
				if err != nil {
					p.stop()
					return
				}
			}
		}
	}()
	for {
		var f Frame
		if wsjson.Read(p.ctx, p.ws, &f) != nil {
			return
		}
		switch f.Kind {
		case "reply":
			if v, ok := p.pending.LoadAndDelete(f.ID); ok {
				v.(chan Frame) <- f
			}
		case "cancel":
			if v, ok := p.running.Load(f.ID); ok {
				v.(context.CancelFunc)()
			}
		case "control":
			// Enqueue in wire order. A control handler never waits for the worker.
			_, err := handle(p.ctx, f)
			if f.ID != "" {
				reply := Frame{Kind: "reply", ID: f.ID}
				if err != nil {
					reply.Error = err.Error()
				}
				p.send(reply)
			}
		case "call", "subscription-lost", "discover":
			// Older Agents sent one-way loss notifications. Closing a session
			// can wait on in-flight replies, so keep the read loop free.
			if f.Kind == "subscription-lost" && f.ID == "" {
				go handle(p.ctx, f)
				continue
			}
			ctx, cancel := context.WithCancel(p.ctx)
			p.running.Store(f.ID, cancel)
			go func() {
				defer cancel()
				defer p.running.Delete(f.ID)
				v, e := handle(ctx, f)
				r := Frame{Kind: "reply", ID: f.ID, Data: encode(v)}
				if e != nil {
					r.Error = e.Error()
				}
				p.send(r)
			}()
		default:
			handle(p.ctx, f)
		}
	}
}

func invoke[P, R any](ctx context.Context, data json.RawMessage, fn func(context.Context, *P) (*R, error)) (any, error) {
	var p P
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&p); err != nil {
		return nil, err
	}
	return fn(ctx, &p)
}
