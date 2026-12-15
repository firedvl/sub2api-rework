#!/bin/sh
set -eu

repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
mkdir -p "$repo/scripts" "$repo/backend/internal/releaseinfo" "$repo/backend/migrations"
cp "$(dirname "$0")/upstream-status.sh" "$(dirname "$0")/report-upstream.sh" "$repo/scripts/"
cd "$repo"
git init -q
git config user.name fixture
git config user.email fixture@example.invalid
git config commit.gpgsign false
git config tag.gpgsign false
git commit -qm baseline --allow-empty
base=$(git rev-parse HEAD)
meta=backend/internal/releaseinfo/metadata.json
printf '{"upstream_baseline_sha":"%s","upstream_baseline":"v1.2.9"}\n' "$base" > "$meta"
git tag v1.2.9
git update-ref refs/remotes/upstream/main HEAD
check() {
	printf '%s\n' "$status" | grep -Fxq "$1" || { printf 'Missing %s in:\n%s\n' "$1" "$status" >&2; exit 1; }
}
status=$(sh scripts/upstream-status.sh)
check newer_upstream_release=false
touch backend/migrations/001_new.sql
git add backend/migrations
git commit -qm release
git tag -a v1.2.10 -m release
git tag v1.2.99-rework.10
git tag v1.3.0-rc.1
git commit -qm unreleased --allow-empty
git update-ref refs/remotes/upstream/main HEAD
status=$(sh scripts/upstream-status.sh)
check latest_fetched_upstream_tag=v1.2.10
check newer_upstream_release=true
check released_commits_ahead=1
check unreleased_commits=1
check changed_sql_migrations=1

# The CI refspec isolates fork tags and must peel annotated tags.
git fetch -q --no-tags . '+refs/tags/v*:refs/remotes/upstream/releases/v*'
git tag v9.9.9
git tag -d v1.2.10 >/dev/null
status=$(sh scripts/upstream-status.sh)
check latest_fetched_upstream_tag=v1.2.10
check "latest_fetched_upstream_sha=$(git rev-parse HEAD^)"
# Exercise the same reporting code as Actions without using the GitHub CLI.
export GITHUB_STEP_SUMMARY="$repo/summary" GITHUB_REPOSITORY=example/fork
mkdir -p bin
export PATH="$repo/bin:$PATH"
cat >bin/gh <<'STUB'
#!/bin/sh
set -eu
[ "$ISSUES_ENABLED" = true ] || exit 90
case "$*" in
  *"--repo example/fork"*) ;;
  *) exit 91 ;;
esac
case "$2" in
  list) printf '%s\n' "$ISSUE_LIST" ;;
  create|edit) printf '%s %s\n' "$2" "$3" ;;
  *) exit 92 ;;
esac
STUB
chmod +x bin/gh
ISSUES_ENABLED=false bash scripts/report-upstream.sh >report
grep -Fq 'Issues are disabled' summary
grep -Fq 'compare/v1.2.9...v1.2.10' summary
grep -Fq '1 commits; 1 SQL migration files' summary
export ISSUES_ENABLED=true
ISSUE_LIST='[{"title":"Upstream v1.2.10 compatibility review","number":4,"author":{"login":"user"}}]' \
	bash scripts/report-upstream.sh >report
grep -Fxq 'create --repo' report
ISSUE_LIST='[{"title":"Upstream v1.2.10 compatibility review","number":8,"author":{"login":"app/github-actions"}}]' \
	bash scripts/report-upstream.sh >report
grep -Fxq 'edit 8' report

git update-ref refs/remotes/upstream/releases/v1.2.9 HEAD
if sh scripts/upstream-status.sh >log 2>&1; then
	printf '%s\n' 'mismatched pin was accepted' >&2
	exit 1
fi
grep -q 'baseline_matches=false' log
