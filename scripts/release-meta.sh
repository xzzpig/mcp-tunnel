#!/usr/bin/env bash
set -euo pipefail
tag="${GITHUB_REF_NAME//+/_}"
if [[ ! "$tag" =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$ ]]; then
  echo "Invalid image tag" >&2
  exit 1
fi
echo "image=ghcr.io/${GITHUB_REPOSITORY,,}:$tag"
flags=""
if [[ "${GITHUB_REF_NAME%%+*}" == *-* ]]; then
  flags="--prerelease --latest=false"
fi
echo "release_flags=$flags"
