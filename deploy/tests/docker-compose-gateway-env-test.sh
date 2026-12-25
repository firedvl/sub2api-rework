#!/bin/sh
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$repo_root"

gateway_variables=$(mktemp "${TMPDIR:-/tmp}/sub2api-gateway-env.XXXXXX")
cleanup() {
  rm -f "$gateway_variables"
}
trap cleanup EXIT HUP INT TERM

awk '
  /^GATEWAY_[A-Z0-9_]+=/ {
    separator = index($0, "=")
    print substr($0, 1, separator - 1) "\t" substr($0, separator + 1)
  }
' deploy/.env.example > "$gateway_variables"

for compose_file in \
  deploy/docker-compose.yml \
  deploy/docker-compose.local.yml \
  deploy/docker-compose.standalone.yml \
  deploy/docker-compose.dev.yml
do
  key=SIMPLE_MODE_AUTO_CREATE_DEFAULT_GROUPS
  expected=$(printf '      - %s=${%s:-}' "$key" "$key")
  expected_count=$(grep -Fxc "$expected" "$compose_file" || true)
  key_count=$(grep -Ec "^[[:space:]]*-[[:space:]]*${key}([[:space:]]*=.*)?[[:space:]]*$" "$compose_file" || true)
  if [ "$expected_count" -ne 1 ] || [ "$key_count" -ne 1 ]; then
    printf '%s must pass %s with a blank fallback exactly once\n' "$compose_file" "$key" >&2
    exit 1
  fi
  expression=${expected#*=}
  for state in unset blank false true; do
    actual=$(
      unset SIMPLE_MODE_AUTO_CREATE_DEFAULT_GROUPS
      case "$state" in
        (blank) export SIMPLE_MODE_AUTO_CREATE_DEFAULT_GROUPS= ;;
        (false|true) export SIMPLE_MODE_AUTO_CREATE_DEFAULT_GROUPS=$state ;;
      esac
      sh -c "printf '%s' \"$expression\""
    )
    case "$state" in
      unset|blank) value= ;;
      false|true) value=$state ;;
    esac
    if [ "$actual" != "$value" ]; then
      printf '%s must preserve %s for %s\n' "$compose_file" "$state" "$key" >&2
      exit 1
    fi
  done

  env_file_block=$(printf '    env_file:\n      - path: .env\n        required: false\n    environment:')
  service=$(awk '/^  [a-z0-9_-]+:$/ { inside = ($0 == "  sub2api:") } inside' "$compose_file")
  case "$service" in
    (*"$env_file_block"*) ;;
    (*)
      printf '%s must pass every setting in .env to the gateway\n' "$compose_file" >&2
      exit 1
      ;;
  esac

  tab=$(printf '\t')
  while IFS="$tab" read -r key value; do
    # .env.example intentionally includes high-capacity tuning examples for
    # these values. An unconfigured Compose deployment must retain the
    # backend defaults instead of silently adopting the examples.
    case "$key" in
      GATEWAY_MAX_CONNS_PER_HOST) value=1024 ;;
      GATEWAY_MAX_IDLE_CONNS) value=2560 ;;
      GATEWAY_MAX_IDLE_CONNS_PER_HOST) value=120 ;;
    esac

    expected=$(printf '      - %s=${%s:-%s}' "$key" "$key" "$value")
    expected_count=$(grep -Fxc "$expected" "$compose_file" || true)
    key_count=$(grep -Ec "^[[:space:]]*-[[:space:]]*${key}([[:space:]]*=.*)?[[:space:]]*$" "$compose_file" || true)
    if [ "$expected_count" -ne 1 ] || [ "$key_count" -ne 1 ]; then
      printf '%s must pass %s with the expected fallback exactly once\n' "$compose_file" "$key" >&2
      exit 1
    fi
  done < "$gateway_variables"
done

# Let Compose itself confirm it, with and without an .env file.
if docker compose version >/dev/null 2>&1; then
  project=$(mktemp -d "${TMPDIR:-/tmp}/sub2api-compose-env.XXXXXX")
  trap 'cleanup; rm -rf "$project"' EXIT HUP INT TERM
  for compose_file in docker-compose.yml docker-compose.local.yml docker-compose.standalone.yml docker-compose.dev.yml; do
    cp "deploy/$compose_file" "$project/$compose_file"
    printf '%s\n' POSTGRES_PASSWORD=synthetic DATABASE_HOST=db DATABASE_PASSWORD=synthetic REDIS_HOST=redis \
      LOG_LEVEL=debug SERVER_PORT=9090 > "$project/.env"
    rendered=$(docker compose --project-directory "$project" -f "$project/$compose_file" config)
    for line in 'LOG_LEVEL: debug' 'SERVER_PORT: "8080"'; do
      printf '%s\n' "$rendered" | grep -Fq "$line" || {
        printf '%s does not give the gateway %s\n' "$compose_file" "$line" >&2
        exit 1
      }
    done
    rm "$project/.env"
    POSTGRES_PASSWORD=synthetic DATABASE_HOST=db DATABASE_PASSWORD=synthetic REDIS_HOST=redis \
      docker compose --project-directory "$project" -f "$project/$compose_file" config --quiet
  done
fi

printf 'docker compose Gateway environment test passed\n'
