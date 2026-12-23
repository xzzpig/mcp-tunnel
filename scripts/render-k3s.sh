#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
echo '# Generated from deploy/chart by scripts/render-k3s.sh. Do not edit directly.'
helm template mcp-tunnel deploy/chart --set existingSecret=mcp-tunnel-config,ingress.enabled=true,ingress.host=mcp.example.com
