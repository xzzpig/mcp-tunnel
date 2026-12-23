//go:build relayonly && !agentonly

package main

import "context"

const standalone = "relay"

func start(ctx context.Context, _ string, path, _ string) error { return runRelay(ctx, path) }
