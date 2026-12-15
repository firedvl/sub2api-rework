#!/bin/bash
set -euo pipefail
STATUS=$(sh "$(dirname "$0")/upstream-status.sh")
printf '%s\n' "$STATUS"
printf '## Upstream release status\n\n```text\n%s\n```\n' "$STATUS" >> "$GITHUB_STEP_SUMMARY"
LATEST=$(printf '%s\n' "$STATUS" | sed -n 's/^latest_fetched_upstream_tag=//p')
NEWER=$(printf '%s\n' "$STATUS" | sed -n 's/^newer_upstream_release=//p')
BASELINE=$(printf '%s\n' "$STATUS" | sed -n 's/^documented_baseline=//p')
if [ "$NEWER" != "true" ]; then
  exit 0
fi

TARGET=$(printf '%s\n' "$STATUS" | sed -n 's/^latest_fetched_upstream_sha=//p')
COMMITS=$(printf '%s\n' "$STATUS" | sed -n 's/^released_commits_ahead=//p')
SQL=$(printf '%s\n' "$STATUS" | sed -n 's/^changed_sql_migrations=//p')
TITLE="Upstream ${LATEST} compatibility review"
BODY=$(printf '%s\n\n%s\n%s\n%s\n%s\n%s\n' \
  "A newer Wei-Shaw/sub2api release was detected. This notice does not approve or deploy it." \
  "Current qualified baseline: ${BASELINE}" \
  "Detected upstream tag: ${LATEST} (${TARGET})" \
  "Tagged range: ${COMMITS} commits; ${SQL} SQL migration files changed." \
  "https://github.com/Wei-Shaw/sub2api/compare/${BASELINE}...${LATEST}" \
  "Follow docs/UPSTREAM_SYNC.md. Review migration numbering, gateway contracts and intentional UI exclusions on a separate branch before qualifying any release.")
printf '\n### %s\n\n%s\n' "$TITLE" "$BODY" >> "$GITHUB_STEP_SUMMARY"
printf '::notice title=%s::%s commits and %s migration files need review.\n' "$TITLE" "$COMMITS" "$SQL"
if [ "$ISSUES_ENABLED" != "true" ]; then
  printf '\nIssues are disabled. No tracking issue was created.\n' >> "$GITHUB_STEP_SUMMARY"
  exit 0
fi

# Search this fork, not the parent repository selected by gh's remote resolution.
NUMBER=$(gh issue list --repo "$GITHUB_REPOSITORY" --state open --search "${TITLE} in:title" --json number,title,author |
  jq -r --arg title "$TITLE" '[.[] | select(.title == $title and (.author.login == "app/github-actions" or .author.login == "github-actions[bot]"))][0].number // empty')
if [ -n "$NUMBER" ]; then
  gh issue edit "$NUMBER" --repo "$GITHUB_REPOSITORY" --body "$BODY"
else
  gh issue create --repo "$GITHUB_REPOSITORY" --title "$TITLE" --body "$BODY"
fi
