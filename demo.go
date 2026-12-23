//go:build !agentonly && !relayonly

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func demoServer() *mcp.Server {
	s := mcp.NewServer(app, &mcp.ServerOptions{PageSize: 1})
	s.AddTool(&mcp.Tool{Name: "hello", Description: "Return a greeting", InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Hello from the private network"}}}, nil
	})
	s.AddResource(&mcp.Resource{URI: "demo://guide", Name: "guide"}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "demo://guide", Text: "Demo guide"}}}, nil
	})
	s.AddPrompt(&mcp.Prompt{Name: "welcome"}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "Say hello"}}}}, nil
	})
	return s
}

// initDemo creates a private, self-contained loopback installation. A new
// directory prevents partial overwrites of any existing configuration.
func initDemo(dir string) error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		return e
	}
	admin, device, client := secret(), secret(), secret()
	relay := map[string]any{"listen": "127.0.0.1:3000", "admin": admin, "agents": map[string]string{"home": device}, "clients": map[string]any{"assistant": map[string]any{"token": client, "allow": []string{"home/demo/hello", "home/demo/@resources", "home/demo/@prompts"}}}, "groups": map[string][]string{"desk": {"home/demo/hello"}}}
	agent := map[string]any{"relay": "http://127.0.0.1:3000", "name": "home", "token": device, "mcpServers": map[string]any{"demo": map[string]any{"type": "stdio", "command": exe, "args": []string{"demo"}}}}
	if e = save(filepath.Join(dir, "relay.json"), relay); e != nil {
		return e
	}
	if e = save(filepath.Join(dir, "agent.json"), agent); e != nil {
		return e
	}
	fmt.Println("Created private demo configs in", dir)
	return nil
}

const standalone = ""

func start(ctx context.Context, cmd, path, dir string) error {
	switch cmd {
	case "init":
		return initDemo(dir)
	case "demo":
		return demoServer().Run(ctx, &mcp.StdioTransport{})
	case "agent":
		return watchAgent(ctx, path, 3*time.Second)
	case "relay":
		return runRelay(ctx, path)
	}
	return errors.New("unknown subcommand")
}
