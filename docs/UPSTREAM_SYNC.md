# Upstream Sync

## Remotes and Baseline

The public repository uses these remotes:

```text
origin    https://github.com/firedvl/sub2api-rework.git
upstream  https://github.com/Wei-Shaw/sub2api.git
```

The accepted rework baseline is defined once in
`backend/internal/releaseinfo/metadata.json`:

```text
"upstream_baseline": "v0.2.14"
"upstream_baseline_sha": "0363b8cdba8cec3e2ba4b2dbd49c4481143fa55d"
```

This document explains the baseline; scripts and builds consume the JSON record.
Gateway compatibility changes must remain traceable to that commit until an
upstream update is reviewed and qualified.

The daily watcher compares stable Git tags on upstream/main with that pin.
It posts the commit, migration count and compare link to the Actions run
summary. It also opens or updates a bot-owned tracking issue on **this fork**
when Issues is enabled. A report does not change the baseline, approve a build,
merge code or deploy anything. The workflow must be on the default branch to
run on schedule. Check [the run history](https://github.com/firedvl/sub2api-rework/actions/workflows/upstream-watch.yml)
even when no issue appears.

Upstream tag discovery, provider catalog refresh and application installation
are separate. Settings checks published GitHub releases, not untagged commits.
The application only offers an approved Rework manifest compatible with the
installed schema; the host updater performs its own checks. The suffix in
`0.2.3-rework.29` is not an upstream version. Hourly model discovery updates
provider inventories, not gateway code or billing rules.

## Inspect an Upstream Update

Use a complete checkout, Git and jq. Confirm the upstream URL above before
fetching. Fetch tags into a private namespace to keep fork tags separate:

```bash
git fetch --no-tags upstream \
  '+refs/heads/main:refs/remotes/upstream/main' \
  '+refs/tags/v*:refs/remotes/upstream/releases/v*'
./scripts/upstream-status.sh
sh scripts/test-upstream-status.sh
```

The script uses fetched refs only. It prefers the namespace above and supports
legacy plain tags only when that namespace is absent. A missing or moved pin,
or a target outside the baseline's history, fails the check. Verify an
unexpected change with upstream before proceeding. Do not edit metadata to
silence a failure. `commits_ahead` covers upstream/main;
`released_commits_ahead` stops at the stable tag. Verify publication and
release notes separately before adopting a tag.

```bash
base=$(jq -er .upstream_baseline_sha backend/internal/releaseinfo/metadata.json)
target=$(./scripts/upstream-status.sh | sed -n 's/^latest_fetched_upstream_sha=//p')
git log --oneline "$base..$target"
git diff --stat "$base" "$target"
git diff --name-status "$base" "$target" -- backend/migrations
git diff --stat "$base" HEAD
```

Compare trees against the recorded pin, not a merge base inferred from fork
history. The fork ports changes without necessarily merging the upstream tag.
The [December review](REWORK_AUDIT.md) lists the release-by-release scope and
the schema collisions to resolve before another qualification.

Review changes to gateway routes, authentication, account scheduling, protocol
compatibility, migrations, deployment files, and generated frontend assets
before adopting a new baseline.

## Adopt Changes

1. Create one short-lived branch from `main`.
2. Merge, rebase, or cherry-pick based on the size and coupling of the upstream
   change. Preserve upstream authorship.
3. Resolve conflicts without rewriting protocol or serialized identifiers.
4. Run focused tests, backend tests, frontend checks when affected, and a secret
   scan.
5. Record the new upstream commit and tag in this file and the README only after
   acceptance passes. Update `backend/internal/releaseinfo/metadata.json` in the
   same reviewed change; it is the machine-readable source of truth.

Do not mix an upstream sync with unrelated rework features. Do not force-push a
shared branch to make the history look linear.

## Feature-Parity Qualification

The public Model Plaza, its standalone pricing API, and its settings are
`INTENTIONALLY_EXCLUDED`. The console retains authenticated Available
Channels, model discovery, pricing rules and model routing. Keep the exclusion
when reviewing future upstream changes, including those to shared pricing code.

Custom UI divergence must never silently cause loss of applicable upstream
Sub2API functionality. Every upstream-version sync must inventory backend and
API features, provider additions, authentication changes, account-management
functionality, scheduler and routing behavior, configuration, migrations,
user-facing behavior, and upstream frontend/UI capabilities.

Classify every capability as one of:

- `PRESERVED_DIRECTLY`
- `ADAPTED_TO_REWORK_UI`
- `NOT_APPLICABLE`
- `INTENTIONALLY_EXCLUDED`, with an explicit rationale
- `UNRESOLVED`, which blocks feature-parity qualification

Functional parity is required; exact visual parity is not. When upstream ships
backend and UI behavior, preserve the applicable backend behavior and expose it
through the rework UI. Adapt useful UI-only capabilities to the existing design
system rather than replacing the operator interface wholesale.

Record the qualification in the tracking issue or pull request using this
template:

```text
upstream_baseline=
upstream_target=

backend_features_total=
backend_features_preserved=

api_features_total=
api_features_preserved=

provider_features_total=
provider_features_preserved=

ui_capabilities_total=
ui_capabilities_adapted=

intentionally_excluded=
unresolved=

feature_parity=PASS|FAIL
```

The reviewer must compare the full upstream range and verify the classifications
against the changed backend, API, provider, authentication, account, routing,
configuration, migration, and frontend surfaces. Keep this a reviewed inventory;
a diff parser cannot reliably infer feature semantics or applicability.

## v0.2.14 Change Audit

The reconciliation accounts for all 173 commits from the pinned v0.2.8 base to
v0.2.14 in 66 semantic clusters, with zero unresolved dispositions or findings.
[The reconciliation record](UPSTREAM_V0214_PARITY.md) links the source ledger,
records tested behavior, and distinguishes offline compatibility from live
provider availability.

The canonical development baseline is v0.2.14 at
`0363b8cdba8cec3e2ba4b2dbd49c4481143fa55d`, with schema 251. Historical SQL
through 249 is unchanged. Disposable fresh and 249-to-251 upgrade tests pass.
Release preparation uses `0.2.3-rework.9`, with manual updates, source floor 239,
schema maximum 251, and minimum updater 1.1.6. The reported production baseline
is the immutable `.8` at schema 251 with updater 1.1.6. The `.9` preparation
fixes the GPT-6.1 catalog/request effort discrepancy without a migration or
production changes. See the [.9 candidate notes](releases/v0.2.3-rework.9.md)
and [acceptance evidence](GPT61_ULTRA_CONTRACT_HOTFIX.md). Publication and
deployment require separate authorization for the final qualified source.

## v0.2.8 Change Audit

The development reconciliation accounts for all 575 commits from v0.2.3 to the
pinned v0.2.8 target in 250 semantic clusters, with zero unresolved dispositions.
[The reconciliation record](UPSTREAM_V028_PARITY.md) includes the commit
inventory, independent source review, preserved contracts, intentional
differences, migration audit and executed acceptance evidence.

At that checkpoint, the machine-readable baseline recorded v0.2.8 and schema 249.
Historical SQL through 244 remains unchanged; disposable fresh and 244-to-249
upgrade checks pass. The updater source floor stays 239. Rework version
`0.2.3-rework.6`, manual update policy and release identity remain unchanged.
This is development-only: no new release, publication, deployment or production
migration is authorized. A separately qualified new Rework release is required
to deliver these changes to installations.

## v0.2.3 Change Audit

The integration adopts 193 upstream commits and 465 changed files from v0.2.0.
[The complete capability ledger](UPSTREAM_V023_PARITY.md) records 82 dispositions,
the independent display/enforcement policy, image-download security adaptation,
and verification evidence. The first planned build identity is
`0.2.3-rework.1`; integration metadata does not publish a release or authorize
deployment. The integration PR requires human review before entering main.

The supported updater source floor is 239, the rehearsed .13 production schema;
the new tip is 244. Installations below 239 must first use a release qualified for
that older source state. Fresh installs remain supported. Migrations 235..239
are unchanged, and ambiguous enforcement restores require verified provenance.

## v0.2.0 Change Audit

The accepted range is `v0.1.184..v0.2.0` (86 commits, 182 changed files).

| Area | Audit result |
| --- | --- |
| Backend | Adopted OpenAI Fast group policy, reasoning-effort policy, Kimi native Responses, Claude Fable 5.1, scheduler projection, API-key identity, model cooldown, and Anthropic fallback fixes. |
| Frontend | Added the upstream Fast and reasoning controls while preserving the Gateway operator UI, then added Rework model inventory, capacity, quota-help, and Auto Warm-up controls. |
| Migrations | Imported colliding upstream semantics as new immutable Rework migrations `236` through `239`; historical migration `235` remains unchanged. |
| Model catalog | Preserved Composite publication and added provider-discovered Antigravity and native Gemini inventories with public normalization, deduplication, aliasing, and internal identifier suppression. |
| Capacity | Sorts accounts by the soonest 5-hour and weekly resets and bounds effective 5-hour capacity by weekly quota. |
| Auto Warm-up | Added filtered fleet bulk management and restart-safe dormant-window detection with PostgreSQL claim deduplication, a five-hour retry floor, and four-request concurrency. |
| Gateway routing | Preserved unified keys, Composite Groups, `/v1/models`, `/v1/gateway/capabilities`, and Antigravity mixed built-in/function-tool compatibility. |
| Updater and deployment | Preserved updater `1.1.3`, the Unix-socket privilege boundary, manual update policy, and existing production WebSocket settings. This was not proof that client upgrade handshakes were disabled; see [policy clarification](websocket-policy.md). |
| Verification | Release qualification covers backend unit and integration suites, frontend Vitest/build/lint/Playwright, PostgreSQL fresh and `235 -> 239` migration rehearsals, static analysis, dependency audit, and secret scan. |

## v0.2.1 Qualification Notes (Not Synced)

This historical checkpoint recorded `v0.2.1`, published September 5, 2026, before
the later v0.2.3 and v0.2.8 reconciliations. It identified these review boundaries:

- OpenAI GPT-6 Astra support, capability persistence, and capability retention when live model listing is unavailable;
- pinned-account Codex manifests and their interaction with Rework's provider-backed Composite publication rules;
- scheduler fixes for mapped-model account selection and per-account channel model restrictions;
- the new Codex Ultrafast tier and related request metadata;
- the absence of upstream Auto Warm-up changes in `v0.2.0..v0.2.1`, leaving Rework's account-pinned warm-up repair independently owned.

## v0.1.184 Change Audit

The accepted range is `v0.1.183..v0.1.184` (170 commits, 342 changed files).

| Area | Audit result |
| --- | --- |
| Backend | Adopted Codex model-catalog, provider quota, OpenAI transport, Anthropic/Bedrock, Grok, OAuth, billing, pricing, and account-expiry fixes. |
| Frontend | Integrated applicable account, usage, quota, settings, authentication, and payment behavior into the existing Gateway operator UI. |
| Migrations | Imported upstream DDL as new immutable Rework migrations `233` through `235`; historical migration `232` remains unchanged. |
| Usage | Added native-compaction and requested-reasoning-effort recording and compact operator display. |
| Access control | Added per-user public-group restrictions and invalidated legacy API-key cache snapshots that predate the new authorization field. |
| Gateway routing | Preserved unified keys, Composite Groups, exact account aliases, deterministic public model IDs, web search, and Gateway Integration Contract v1. |
| Antigravity | Preserved mixed-tool compatibility and compact normalized quota presentation while importing applicable upstream fixes. |
| Updater and deployment | Preserved updater `1.1.3`, the Unix-socket privilege boundary, manual update policy, and existing production WebSocket settings. This was not proof that client upgrade handshakes were disabled; see [policy clarification](websocket-policy.md). |
| Verification | Full backend unit and integration suites, frontend Vitest/build/lint/Playwright, PostgreSQL fresh and `232 -> 235` migration rehearsals, static analysis, dependency audit, and secret scan passed. |

## v0.1.183 Change Audit

The accepted range is `v0.1.181..v0.1.183` (39 commits, 66 changed files).

| Area | Audit result |
| --- | --- |
| Backend | Adopted OpenAI, Antigravity, Kimi, Anthropic, authentication, billing, and channel-monitor fixes. |
| Frontend | Kept the payment-result balance refresh because that route remains active. The operator console presentation is unchanged. |
| Migrations | Upstream added none. Published rework migrations `231` and `232` remain unchanged and follow upstream migration `230`. |
| Gateway routing | No route registrations changed. Kimi detection now covers `k3`, `k3-256k`, and `kimi-code/k3`; one-key and `alpha_search` routing remain intact. |
| OpenAI OAuth and quota | Added upstream 5-hour/7-day/reset classification for same-account retry decisions. Proven exhaustion still uses rework quota provenance and recovery. |
| OpenAI Responses | Adopted typed custom-tool/tool-search item ID restoration and the Responses Lite HTTP/WebSocket fixes. |
| Account scheduling and sessions | Adopted `session-id` affinity and preserved sticky bindings during temporary capacity spillover. |
| Antigravity and Gemini | Adopted explicit Sonnet 4.5 routing, legacy Sonnet 4.6 mapping, and the 64,000-token compatibility clamp. No direct Gemini implementation changed. |
| Anthropic | Adopted cache-TTL billing deduplication. |
| Kimi and other providers | Adopted recoverable Kimi concurrency handling, OpenCode Go reset-duration parsing, and verbatim OpenAI OAuth image prompts. |
| Authentication | Adopted alias-aware email rebinding and transaction-level concurrency protection. |
| Configuration | No schema or setting changes. |
| Deployment and Docker | No changes. |
| Dependencies | No manifest or lockfile changes. |
| Tests | Adopted upstream coverage and retained rework gateway, recovery, warm-up, migration, API-contract, and operator-console suites. |

### OpenAI 429 Overlap

Upstream supersedes the old retry decision that treated every OpenAI OAuth 429
as transient. It complements, but does not replace, the rework recovery path:
upstream does not persist block provenance, refresh authoritative quota while a
block is active, or recover before a predicted reset.

The merged fast path marks its in-memory block as quota-owned only when a 5-hour
or 7-day window is proven exhausted, or the body is exactly
`usage_limit_reached`, and no `Retry-After` is present. Generic 429,
`Retry-After`, authentication failure, and manual disable remain outside early
quota recovery. This ownership rule lets authoritative recovery clear the exact
quota block without clearing a newer generic block.

### Sync Strategy and Touch Points

The sync merges the annotated `v0.1.183` tag so upstream authorship and ancestry
remain visible. Sponsor-only README/logo churn was left out; the build version
is `0.1.183-rework.1`.

Future syncs must review these combined boundaries:

- `internal/service/openai_account_runtime_block_fastpath.go`: upstream 429
  classification plus rework quota-owned runtime generations;
- `internal/service/ratelimit_service.go`: upstream provider classification plus
  rework quota provenance persistence;
- `internal/pkg/apicompat/responses_client_tools.go`: typed item IDs plus rework
  Antigravity lowering/restoration;
- `internal/service/antigravity_gateway_compat.go`: client tools, standalone
  search compatibility, and the upstream token clamp.

## Rework Patch: Automatic Quota Recovery

OpenAI OAuth accounts persist a `quota_rate_limit_block` marker only when a 429
proves quota exhaustion. The existing OpenAI quota worker keeps refreshing
`/wham/usage` while that marker is active and clears the exact observed block
when fresh data confirms usable capacity. The repository update also clears the
marker and publishes the scheduler change in one transaction.

This patch does not recover generic 429 or `Retry-After` cooldowns. Gemini stays
timed-only. Antigravity and Anthropic remain unsupported until their rate-limit
writes preserve the exact quota window or model that caused each durable block.

During an upstream rebase, review these touch points:

- `internal/service/ratelimit_service.go`: OpenAI 429 cause detection;
- `internal/service/quota_recovery.go`: provider evidence and safety floor;
- `internal/service/openai_quota_auto_reset.go`: restart-safe refresh scan;
- `internal/repository/account_repo.go`: marker persistence, compare-and-set
  clear, scheduler outbox, and snapshot refresh.

## Rework Patch: OpenAI Auto Warm-up

Design reference: `Soju06/codex-lb` commit
[`2268f8caf1fe9d74a8734bd3f9cd8bd5152b5d3f`](https://github.com/Soju06/codex-lb/commit/2268f8caf1fe9d74a8734bd3f9cd8bd5152b5d3f),
distributed under the MIT License. This patch adopts its warm-up behavior and
safety concepts while implementing them in the existing Go/PostgreSQL service
boundaries rather than porting its Python architecture.

OpenAI OAuth parent accounts can opt into a global-and-account-gated maintenance
request after the existing quota worker confirms a genuinely new primary quota
window. The worker claims `account + 5h reset` in PostgreSQL before network I/O,
treats reset timestamps within 60 seconds as the same window, and records the
result as `source=auto_warmup` and `request_kind=warmup`. Failed and pending
attempts remain deduplicated for that window; a later window remains eligible.

The sender refreshes OAuth credentials, resolves a current Codex model through
the account's normal route, preserves proxy and identity behavior, and sends a
non-streaming Responses request with no tools and a four-token output limit.
Dormant or sliding five-hour windows require two observations before warm-up.
Anchored resets and jitter remain ineligible, and a failed dormant attempt stays
deduplicated for at least five hours.

Data and API additions:

- `migrations/232_openai_auto_warmup_attempts.sql`: durable attempt, outcome,
  request identity, latency, and token-usage history;
- account `extra.auto_warmup_enabled`: per-account switch, default false;
- account `extra.codex_auto_warmup_state`: service-owned last-attempt status;
- `openai_auto_warmup_enabled`: global setting, default false, exposed through
  the existing settings API;
- Accounts edit modal and Gateway settings panel: existing toggle controls and
  lightweight last-attempt status.

During an upstream rebase, review these touch points:

- `internal/service/openai_quota_auto_reset.go`: lifecycle hook after usage
  refresh and quota recovery;
- `internal/service/openai_auto_warmup*.go`: window evidence, safety checks,
  bounded sends, model resolution, routing, and observability;
- `internal/repository/openai_auto_warmup_repo.go`: advisory-lock claim and
  reset-jitter deduplication;
- admin account normalization and settings DTO/service/handler wiring;
- `frontend/src/components/account/EditAccountModal.vue` and
  `frontend/src/views/admin/SettingsView.vue`.

Revalidate provider quota semantics, Codex manifest and Responses request
compatibility, auth/proxy transport behavior, multi-replica claim tests, admin
ETags, and both default-off switches before accepting an upstream sync.
