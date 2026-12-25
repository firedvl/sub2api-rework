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
EOS
chmod +x "$test_root/bin/curl"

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
