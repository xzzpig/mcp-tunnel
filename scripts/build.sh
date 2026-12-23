#!/bin/sh
set -eu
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
