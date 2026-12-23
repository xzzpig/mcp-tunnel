package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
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
	args := os.Args[1:]
	modeDefault := "relay"
	if standalone != "" {
		modeDefault = standalone
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			args = append([]string{standalone}, args...)
		}
	}
	if len(args) == 0 {
		return errors.New("mcp-tunnel init|relay|agent|validate|demo|key|version")
	}
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	path := fs.String("config", "mcp-tunnel.yaml", "YAML or JSON file")
	mode := fs.String("mode", modeDefault, "role to validate")
	var dir string
	if standalone == "" {
		fs.StringVar(&dir, "dir", "mcp-tunnel.local", "new private demo directory")
	}
	fs.Parse(args[1:])
	switch cmd {
	case "version":
		if standalone != "" {
			fmt.Printf("%s %s %s/%s\n", app.Version, standalone, runtime.GOOS, runtime.GOARCH)
			return nil
		}
		fmt.Println(app.Version)
		return nil
	case "key":
		fmt.Println(secret())
		return nil
	case "validate":
		if standalone != "" && *mode != standalone {
			return fmt.Errorf("this build only validates %s configurations", standalone)
		}
		_, e := load(*path, *mode)
		if e == nil {
			fmt.Println("OK")
		}
		return e
	}
	if standalone != "" && cmd != standalone {
		return fmt.Errorf("expected %s, validate, key or version", standalone)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return start(ctx, cmd, *path, dir)
}
