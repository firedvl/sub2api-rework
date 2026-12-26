#!/bin/sh
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$repo_root"

fail() {
  printf 'docker runtime resources test failed: %s\n' "$1" >&2
  exit 1
}

assert_line() {
  file=$1
  line=$2
  grep -Fqx "$line" "$file" || fail "$file is missing: $line"
}

assert_count() {
  file=$1
  line=$2
  expected=$3
  actual=$(grep -Fxc "$line" "$file" || true)
  [ "$actual" -eq "$expected" ] || fail "$file has $actual occurrences of '$line', expected $expected"
}

test -s backend/resources/model-pricing/model_prices_and_context_window.json || \
  fail 'fallback pricing data is missing or empty'

assert_line Dockerfile.goreleaser 'COPY --chown=sub2api:sub2api backend/resources /app/resources'
assert_line deploy/Dockerfile 'COPY --from=backend-builder --chown=sub2api:sub2api /app/backend/resources /app/resources'
assert_line Dockerfile.goreleaser 'COPY --chown=sub2api:sub2api sub2api /app/sub2api'
assert_line deploy/Dockerfile 'COPY --from=backend-builder --chown=sub2api:sub2api /app/sub2api /app/sub2api'
for file in Dockerfile.goreleaser deploy/Dockerfile; do
  assert_line "$file" 'RUN mkdir -p /app/data && chown sub2api:sub2api /app /app/data'
  if grep -Eq 'chown[[:space:]]+-R[[:space:]].*[[:space:]]/app(/|[[:space:]]|$)' "$file"; then
    fail "$file copies the binary into a second layer by changing ownership recursively"
  fi
done
assert_count .goreleaser.yaml '      - backend/resources' 4
assert_count .goreleaser.simple.yaml '      - backend/resources' 1

# COPY merges directories. A local web build must never contribute extra files.
for path in backend/internal/web/dist backend/bin backend/.gocache backend/data \
    frontend/dist frontend/playwright-report frontend/test-results; do
  assert_line .dockerignore "$path/"
done

for compose_file in deploy/docker-compose*.yml; do
  services=$(grep -Ec '^  (sub2api|postgres|redis):$' "$compose_file")
  assert_count "$compose_file" '    stop_grace_period: 30s' 1
  assert_count "$compose_file" '        max-size: "50m"' 1
  limited=$(grep -Ec '^    logging:( [&*]logging)?$' "$compose_file" || true)
  [ "$limited" -eq "$services" ] || fail "$compose_file limits the logs of $limited of $services services"
done

printf 'docker runtime resources test passed\n'
