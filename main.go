package main

import (
	"bytes"
	"context"

	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"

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
		return errors.New("mcp-tunnel init|relay|agent|validate|demo|key|version")
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	path := fs.String("config", "mcp-tunnel.yaml", "YAML or JSON file")
	mode := fs.String("mode", "relay", "role to validate")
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
	case "agent":
		return watchAgent(ctx, *path, 3*time.Second)
	case "relay":
		r, e := newRelay(ctx, *path)
		if e != nil {
			return e
		}
		srv := &http.Server{Addr: r.cfg.Listen, Handler: r.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
		hup := make(chan os.Signal, 1)
		signal.Notify(hup, syscall.SIGHUP)
		defer signal.Stop(hup)
		go r.watchConfig(ctx, hup, 3*time.Second)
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

func watchAgent(ctx context.Context, path string, interval time.Duration) error {
	c, e := load(path, "agent")
	if e != nil {
		return e
	}
	tunnel := new(agentTunnel)
	for ctx.Err() == nil {
		child, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func(t *agentTunnel, c Config) { defer close(done); t.run(child, c) }(tunnel, c)
		tick := time.NewTicker(interval)
	loop:
		for {
			select {
			case <-ctx.Done():
				break loop
			case <-tick.C:
				next, e := load(path, "agent")
				if e != nil {
					slog.Warn("invalid agent config, keeping current settings")
					continue
				}
				if !bytes.Equal(encode(c), encode(next)) {
					if c.tunnelURL() != next.tunnelURL() {
						tunnel = new(agentTunnel)
					}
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
}
