#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

usage() {
  echo "Usage: $0 [full|agent|relay|all] [--skip-generate]" >&2
  exit 2
}
mode=full
case "${1:-}" in
  full|agent|relay|all) mode=$1; shift ;;
  ""|--skip-generate) ;;
  *) usage ;;
esac
case "$#:${1:-}" in
  0:) if [ "$mode" != agent ]; then go generate ./...; fi ;;
  1:--skip-generate) ;;
  *) usage ;;
esac

mkdir -p bin
if [ "$mode" = full ] || [ "$mode" = all ]; then
  cp "${SSL_CERT_FILE:-/etc/ssl/certs/ca-certificates.crt}" bin/ca-certificates.crt
fi
export CGO_ENABLED=0
# Only checksum the targets selected for this invocation.
targets=
build() {
  role=$1
  shift
  for os in "$@"; do
    ext=''
    if [ "$os" = windows ]; then ext=.exe; fi
    for arch in amd64 arm64; do
      name="mcp-tunnel${role:+-$role}-$os-$arch$ext"
      echo "$name"
      GOOS="$os" GOARCH="$arch" go build -tags "${role:+${role}only}" -trimpath -ldflags="-s -w" -o "bin/$name" .
      targets="$targets $name"
    done
  done
}
case "$mode" in full|all) build '' linux windows darwin ;; esac
case "$mode" in agent|all) build agent linux windows darwin ;; esac
case "$mode" in relay|all) build relay linux ;; esac
(cd bin && sha256sum $targets > SHA256SUMS)
