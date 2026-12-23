#!/usr/bin/env bash
set -euo pipefail
# Stage the defaults without changing the source chart or standalone K3s manifest.
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cp -R deploy/chart "$stage/chart"
: "${IMAGE:?}"
sed -i "s|^  repository: .*|  repository: ${IMAGE%:*}|; s|^  tag: .*|  tag: \"${IMAGE##*:}\"|" "$stage/chart/values.yaml"
helm package "$stage/chart" --version "${CHART_VERSION:?}" --app-version "${APP_VERSION:?}" -d "${1:-dist}"
