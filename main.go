package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	var level slog.Level
	if raw := os.Getenv("TUNNEL_LOG_LEVEL"); raw != "" {
		if level.UnmarshalText([]byte(raw)) != nil {
			fmt.Fprintln(os.Stderr, "expected DEBUG, INFO, WARN or ERROR")
			os.Exit(2)
		}
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	if e := run(); e != nil {
		slog.Error("mcp-tunnel", "error", e)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return errors.New("mcp-tunnel init|relay|agent|validate|pair|demo|key|version")
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	path := fs.String("config", "mcp-tunnel.yaml", "YAML or JSON file")
	mode := fs.String("mode", "relay", "role to validate")
	relay := fs.String("relay", "", "public HTTPS URL")
	name := fs.String("name", "", "paired device ID")
	dir := fs.String("dir", "mcp-tunnel.local", "new private demo directory")
	fs.Parse(os.Args[2:])
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch cmd {
	case "init":
		return initDemo(*dir)
	case "demo":
		return demoServer().Run(ctx, &mcp.StdioTransport{})
	case "version":
		fmt.Println(app.Version)
		return nil
	case "key":
		fmt.Println(secret())
		return nil
	case "validate":
		_, e := load(*path, *mode)
		if e == nil {
			fmt.Println("OK")
		}
		return e
	case "pair":
		if !endpoint(*relay) || !idRE.MatchString(*name) {
			return errors.New("specify -relay and -name")
		}
		f, e := os.OpenFile(*path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		defer f.Close()
		fmt.Fprint(os.Stderr, "Pairing code: ")
		code, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		hc := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, e := hc.Post(strings.TrimSuffix(*relay, "/")+"/pair", "application/json", bytes.NewReader(encode(change{Name: *name, Code: strings.TrimSpace(code)})))
		if e != nil {
			f.Close()
			os.Remove(*path)
			return e
		}
		defer resp.Body.Close()
		var data map[string]string
		if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&data) != nil || len(data["token"]) < 32 {
			f.Close()
			os.Remove(*path)
			return errors.New("pairing rejected")
		}
		return json.NewEncoder(f).Encode(map[string]any{"name": *name, "relay": *relay, "token": data["token"], "servers": map[string]any{}})
	case "agent":
		c, e := load(*path, "agent")
		if e != nil {
			return e
		}
		for ctx.Err() == nil {
			child, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func(c Config) { defer close(done); runAgent(child, c) }(c)
			tick := time.NewTicker(3 * time.Second)
		loop:
			for {
				select {
				case <-ctx.Done():
					break loop
				case <-tick.C:
					next, e := load(*path, "agent")
					if e != nil {
						slog.Warn("invalid agent config, keeping current settings")
						continue
					}
					if !bytes.Equal(encode(c), encode(next)) {
						c = next
						break loop
					}
				}
			}
			tick.Stop()
			cancel()
			<-done
		}
		return nil
	case "relay":
		r, e := newRelay(ctx, *path)
		if e != nil {
			return e
		}
		srv := &http.Server{Addr: r.cfg.Listen, Handler: r.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			<-ctx.Done()
			r.mu.Lock()
			for _, d := range r.devices {
				d.link.stop()
			}
			r.invalidate()
			r.mu.Unlock()
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			srv.Shutdown(shutdown)
		}()
		slog.Info("listening", "addr", srv.Addr)
		if e := srv.ListenAndServe(); e != http.ErrServerClosed {
			return e
		}
		<-finished
		return nil
	}
	return errors.New("unknown subcommand")
}
