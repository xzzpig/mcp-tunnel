#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
echo '# Generated from deploy/chart by scripts/render-k3s.sh. Do not edit directly.'
helm template mcp-tunnel deploy/chart \
  --set existingSecret=mcp-tunnel-config,ingress.enabled=true \
  --set 'ingress.hosts[0].host=mcp.example.com' \
  --set 'ingress.tls[0].hosts[0]=mcp.example.com,ingress.tls[0].secretName=mcp-tunnel-tls'
