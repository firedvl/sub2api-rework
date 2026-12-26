#!/bin/sh
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
test_root=$(mktemp -d "${TMPDIR:-/tmp}/sub2api-docker-deploy-test.XXXXXX")
trap 'rm -rf "$test_root"' EXIT HUP INT TERM

# This stand-in for curl copies files from this checkout. STUB_CURL_HTTP_ERROR=1 acts like a 404:
# only -f makes curl fail, otherwise it saves the error page.
mkdir "$test_root/bin"
cat >"$test_root/bin/curl" <<'EOS'
#!/bin/sh
fail_on_error=0 previous='' output='' url=''
for argument in "$@"; do
  case "$previous" in -o) output=$argument ;; esac
  case "$argument" in
    --*) ;;
    -*f*) fail_on_error=1 ;;
    https://*) url=$argument ;;
  esac
  previous=$argument
done
if [ "${STUB_CURL_HTTP_ERROR:-0}" = 1 ]; then
  [ "$fail_on_error" = 1 ] && exit 22
  echo '404: Not Found' >"$output"
  exit 0
fi
cp "$STUB_CURL_SOURCE/${url##*/}" "$output"
if [ "$output" = .env.example ] && [ "${STUB_DUPLICATE_KEY:-0}" = 1 ]; then
  printf '\nJWT_SECRET=\n' >>"$output"
fi
EOS
cat >"$test_root/bin/sed" <<'EOS'
#!/bin/sh
case "${STUB_SED:-}" in
  fail) echo 'JWT_SECRET=partial'; exit 1 ;;
  missing) echo 'JWT_SECRET=partial'; exit 0 ;;
esac
exec /usr/bin/sed "$@"
EOS
cat >"$test_root/bin/ln" <<'EOS'
#!/bin/sh
if [ "${STUB_RACE:-0}" = 1 ]; then
  echo 'existing' > .env
fi
exec /bin/ln "$@"
EOS
chmod +x "$test_root/bin/curl" "$test_root/bin/sed" "$test_root/bin/ln"

run_deploy() {
  (cd "$1" && PATH="$test_root/bin:$PATH" STUB_CURL_SOURCE="$repo_root/deploy" \
    /bin/bash "$repo_root/deploy/docker-deploy.sh" </dev/null >"$test_root/output" 2>&1)
}

fail() {
  printf '%s\n' "$1" >&2
  cat "$test_root/output" >&2
  exit 1
}

fresh="$test_root/fresh"
mkdir "$fresh"
run_deploy "$fresh" || fail 'a fresh directory must be prepared'
for name in JWT_SECRET TOTP_ENCRYPTION_KEY POSTGRES_PASSWORD; do
  grep -Eq "^$name=[0-9a-f]{64}$" "$fresh/.env" || fail "$name must be generated"
done
grep -q '^services:' "$fresh/docker-compose.yml" || fail 'the Compose file must be saved'
[ -n "$(find "$fresh/.env" -perm 600)" ] || fail 'only the owner may read or write .env'

interrupted="$test_root/interrupted"
mkdir "$interrupted"
for reason in fail missing; do
  if (STUB_SED="$reason" run_deploy "$interrupted"); then
    fail "a $reason substitution must stop the script"
  fi
  [ -z "$(find "$interrupted" -name '.env' -o -name '.env.tmp.*')" ] || fail 'partial credentials left behind'
done
if (STUB_DUPLICATE_KEY=1 run_deploy "$interrupted"); then
  fail 'ambiguous duplicate keys must stop the script'
fi
run_deploy "$interrupted" || fail 'a failed substitution must allow a clean retry'

race="$test_root/race"
mkdir "$race"
if (STUB_RACE=1 run_deploy "$race"); then
  fail 'another setup wrote .env during generation'
fi
[ "$(cat "$race/.env")" = existing ] || fail 'must preserve a concurrent .env'
[ -z "$(find "$race" -name '.env.tmp.*')" ] || fail 'failed publish must clean up'

cp "$fresh/.env" "$test_root/env.before"
if run_deploy "$fresh"; then
  fail 'a second run must stop'
fi
cmp -s "$fresh/.env" "$test_root/env.before" || fail 'a second run must not touch .env'

# The manual setup in README.md keeps docker-compose.local.yml, so .env alone marks a deployment.
manual="$test_root/manual"
mkdir "$manual"
echo 'POSTGRES_PASSWORD=in-use' >"$manual/.env"
if run_deploy "$manual"; then
  fail 'an existing .env must stop the script'
fi
[ "$(cat "$manual/.env")" = 'POSTGRES_PASSWORD=in-use' ] || fail 'an existing .env must not change'

database="$test_root/database"
mkdir -p "$database/postgres_data"
echo 18 >"$database/postgres_data/PG_VERSION"
if run_deploy "$database"; then
  fail 'an existing database must stop the script, because a new password cannot open it'
fi
[ ! -e "$database/.env" ] || fail 'no .env may be created next to an existing database'

missing="$test_root/missing"
mkdir "$missing"
if STUB_CURL_HTTP_ERROR=1 run_deploy "$missing"; then
  fail 'a failed download must stop the script'
fi
[ ! -e "$missing/.env" ] || fail 'a failed download must not create .env'

printf 'docker deploy test passed\n'
