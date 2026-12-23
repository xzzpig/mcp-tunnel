#!/usr/bin/env bash
set -euo pipefail
# Stage the defaults without changing the source chart or standalone K3s manifest.
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cp -R deploy/chart "$stage/chart"
sed -i "s|^image: .*|image: ${IMAGE:?}|" "$stage/chart/values.yaml"
helm package "$stage/chart" --version "${CHART_VERSION:?}" --app-version "${APP_VERSION:?}" -d "${1:-dist}"
