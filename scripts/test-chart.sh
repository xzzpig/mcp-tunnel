#!/usr/bin/env bash
set -euo pipefail
tmp=$(mktemp -d)
registry=$(docker run --rm -d -p 127.0.0.1::5000 registry:2)
trap 'docker stop "$registry" >/dev/null; rm -rf "$tmp"' EXIT
addr=$(docker port "$registry" 5000/tcp)
curl -fsS --retry 5 --retry-connrefused "http://$addr/v2/" >/dev/null
root="oci://$addr/charts"
export GITHUB_REPOSITORY=xzzpig/mcp-tunnel GITHUB_SHA=0123456789abcdef0123456789abcdef01234567
for ref in v1.0.0 v1.1.0-rc.1 v1.0.1-rc.2+build.3 dev dev; do
  export GITHUB_REF_NAME=$ref GITHUB_RUN_NUMBER=${run:-9}
  ./scripts/release-meta.sh > "$tmp/meta"
  if [[ "$ref" == dev ]]; then run=123; fi
  value() { sed -n "s/^$1=//p" "$tmp/meta"; }
  export IMAGE="$(value image)" CHART_VERSION="$(value chart_version)" APP_VERSION="$(value app_version)"
  ./scripts/package-chart.sh "$tmp"
  helm push "$tmp/mcp-tunnel-$CHART_VERSION.tgz" "$root" --plain-http
  helm template test --set existingSecret=mcp-tunnel-config "$root/mcp-tunnel" --plain-http --version "$CHART_VERSION" | grep -F "image: \"$IMAGE\""
done
helm show chart "$root/mcp-tunnel" --plain-http | grep -Fx 'version: 1.0.0'
helm show chart "$root/mcp-tunnel" --plain-http --version '>=0.0.0-dev.0 <0.0.0-dev.z' | grep -Fx 'version: 0.0.0-dev.123'

# Include split pages, stable, RC, untagged and shared versions.
expired=$(jq -n 'def v($id; $tags): {id:$id,metadata:{container:{tags:$tags}}};
  [[v(99;["1.0.0"]),v(98;["1.1.0-rc.1"]),v(97;[]),v(96;["0.0.0-dev.1","keep"])],
   [range(1;33) as $i | v($i;["0.0.0-dev.\($i)"])]]' | ./scripts/prune-dev-charts.sh --select)
[[ "$expired" == $'2\n1' ]]
