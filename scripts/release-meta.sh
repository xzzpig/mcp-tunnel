#!/usr/bin/env bash
set -euo pipefail
repo="${GITHUB_REPOSITORY,,}"
image="ghcr.io/$repo"
rolling=""
flags=""
if [[ "$GITHUB_REF_NAME" == dev ]]; then
  [[ "$GITHUB_RUN_NUMBER" =~ ^[1-9][0-9]*$ && "$GITHUB_SHA" =~ ^[0-9a-f]{40}$ ]] || exit 1
  version="0.0.0-dev.$GITHUB_RUN_NUMBER"
  app="dev-${GITHUB_SHA:0:12}"
  tag="$app"
  rolling="$image:dev"
else
  version="${GITHUB_REF_NAME#v}"
  app="$version"
  tag="${GITHUB_REF_NAME//+/_}"
  if [[ ! "$GITHUB_REF_NAME" =~ ^v[0-9]+\.[0-9]+\.[0-9]+([-+][a-zA-Z0-9.+-]+)?$ || ${#tag} -gt 128 || "$version" == 0.0.0-dev.* ]]; then
    echo "Expected a v-prefixed release version outside the reserved dev range" >&2
    exit 1
  fi
  if [[ "${version%%+*}" == *-* ]]; then
    flags="--prerelease --latest=false"
  fi
fi
echo "image=$image:$tag"
echo "rolling=$rolling"
echo "chart_version=$version"
echo "app_version=$app"
echo "chart_root=oci://ghcr.io/${repo%%/*}/charts"
echo "release_flags=$flags"
