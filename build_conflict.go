//go:build agentonly && relayonly

package main

// Give conflicting build tags an explicit compile-time diagnostic.
var _ = agentonly_and_relayonly_are_mutually_exclusive
