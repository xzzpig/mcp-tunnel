#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

# CI already generated the embedded assets before running Go tests.
case "${1:-}" in
  "") go generate ./... ;;
  --skip-generate) ;;
  *) echo "Usage: $0 [--skip-generate]" >&2; exit 2 ;;
esac

mkdir -p bin
cp "${SSL_CERT_FILE:-/etc/ssl/certs/ca-certificates.crt}" bin/ca-certificates.crt
export CGO_ENABLED=0
for os in linux windows darwin
do
  ext=''
  if [ "$os" = windows ]; then ext=.exe; fi
  for arch in amd64 arm64
  do
    echo "$os/$arch"
    GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "bin/mcp-tunnel-$os-$arch$ext" .
  done
done
(cd bin && sha256sum mcp-tunnel-* > SHA256SUMS)
