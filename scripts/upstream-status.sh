#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$script_dir/.."
metadata=backend/internal/releaseinfo/metadata.json
main=refs/remotes/upstream/main
releases=refs/remotes/upstream/releases

fail() {
	printf '%s\n' "$1" >&2
	exit 1
}

# Parse the same metadata as the server, regardless of JSON layout.
baseline=$(jq -er '.upstream_baseline | select(type == "string")' "$metadata")
pin=$(jq -er '.upstream_baseline_sha | select(type == "string")' "$metadata")
stable='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
printf '%s\n' "$baseline" | grep -Eq "$stable" || fail "invalid upstream baseline"
git show-ref --verify --quiet "$main" || fail "missing upstream/main; see docs/UPSTREAM_SYNC.md"

# Prefer upstream's own release refs. A fork tag must not shadow a fetched release.
if [ -z "$(git for-each-ref --count=1 --format='%(refname)' "$releases/")" ]; then
	releases=refs/tags
fi
resolved=$(git rev-parse --verify "$releases/$baseline^{commit}") || fail "missing upstream baseline tag $baseline"
[ "$resolved" = "$pin" ] || fail "baseline_matches=false: $baseline resolves to $resolved, expected $pin"
git merge-base --is-ancestor "$pin" "$main" || fail "pinned baseline is not an ancestor of upstream/main"

tags=$(git for-each-ref --merged="$main" --sort=-version:refname --format='%(refname)' "$releases/v*")
latest=$(printf '%s\n' "$tags" | sed "s|^$releases/||" | grep -E "$stable" | head -1)
[ -n "$latest" ] || fail "no stable upstream release found"
target=$(git rev-parse --verify "$releases/$latest^{commit}")
git merge-base --is-ancestor "$pin" "$target" || fail "latest release does not descend from the pinned baseline"
newer=false
[ "$latest" = "$baseline" ] || newer=true
commits=$(git rev-list --count "$pin..$main")
released=$(git rev-list --count "$pin..$target")
unreleased=$(git rev-list --count "$target..$main")
migrations=$(git diff --name-only "$pin" "$target" -- 'backend/migrations/*.sql')
migration_count=$(printf '%s\n' "$migrations" | awk 'NF {n++} END {print n+0}')

printf '%s\n' \
	"documented_baseline=$baseline" \
	"canonical_baseline_sha=$pin" \
	"resolved_baseline_sha=$resolved" \
	"baseline_matches=true" \
	"latest_fetched_upstream_tag=$latest" \
	"latest_fetched_upstream_sha=$target" \
	"commits_ahead=$commits" \
	"released_commits_ahead=$released" \
	"unreleased_commits=$unreleased" \
	"changed_sql_migrations=$migration_count" \
	"newer_upstream_release=$newer"
