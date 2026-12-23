//go:build agentonly

package main

import (
	"context"
	"time"
)

const standalone = "agent"

func start(ctx context.Context, _ string, path, _ string) error {
	return watchAgent(ctx, path, 3*time.Second)
}
