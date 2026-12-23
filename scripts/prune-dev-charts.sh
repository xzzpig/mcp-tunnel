#!/usr/bin/env bash
set -euo pipefail
# Only select versions carrying a single, strictly numeric dev tag.
select_expired() {
  jq -r '[.[][] | . as $version | .metadata.container.tags
    | select(length == 1) | .[0] | select(test("^0[.]0[.]0-dev[.][1-9][0-9]*$"))
    | {build: (split(".")[-1] | tonumber), id: $version.id}]
    | sort_by(.build) | reverse | .[30:][] | .id'
}
if [[ ${1:-} == --select ]]; then
  select_expired
  exit
fi
case "$OWNER_TYPE" in
  User) scope=users ;;
  Organization) scope=orgs ;;
  *) exit 1 ;;
esac
path="/$scope/${GITHUB_REPOSITORY_OWNER}/packages/container/charts%2Fmcp-tunnel/versions"
ids=$(gh api --paginate --slurp "$path?per_page=100" | select_expired)
for id in $ids; do
  gh api --method DELETE "$path/$id"
done
