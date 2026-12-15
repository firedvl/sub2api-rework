# Rework audit: December 14, 2026

## Decision

Keep the last reviewed upstream baseline. Fix detection and reporting now;
qualify the next upstream release on a separate branch. The fork is **not**
at upstream v0.2.29 just because its own build number ends in .29.

This is a repository-wide audit of the fork's changes, update process and
operator UI. It includes a path inventory, release comparison, targeted
source review and executed checks. It is not a line-by-line sign-off on every
provider, a live deployment review or an upstream parity certificate.

## Evidence and scope

| Item | Evidence |
| --- | --- |
| Starting checkout | `codex/fdvl-images-29`, `2b18179ab`, 4,661 tracked files. One commit behind the remote branch (`e4d096bda`). Ten pre-existing modified files were preserved. |
| Accepted baseline | [metadata.json](../backend/internal/releaseinfo/metadata.json): `v0.2.14`, `0363b8cdba8cec3e2ba4b2dbd49c4481143fa55d`. Schema range 239-252; manual policy. |
| Upstream target | [v0.2.29](https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.29), published December 12, 2026 UTC. GitHub's latest stable release, peeled tag and upstream main agreed on `b0d97176144fddc6e860a011bb43e10397650165`. |
| Rework releases | [Rework .31](https://github.com/firedvl/sub2api-rework/releases/tag/v0.2.3-rework.31) was the newest published fork build observed. The GitHub API marks these builds as prereleases. Presence of a manifest asset alone does not approve installation. |
| Comparison | From the pinned tree: 1,588 paths changed in the fork at HEAD, 1,852 upstream; 512 paths overlap. These are paths, not conflicts or counts of missing features. The Git merge base is older than the reviewed pin. |
| Live watcher evidence | The [run list](https://github.com/firedvl/sub2api-rework/actions/workflows/upstream-watch.yml) returned 99 failures in the latest 100 at inspection. [Run 49187736230](https://github.com/firedvl/sub2api-rework/actions/runs/49187736230) passed checkout and fetch but failed reporting. [Repository metadata](https://api.github.com/repos/firedvl/sub2api-rework) returned `has_issues: false`. Only the step and exit code were available, not a full runner log. |

## How updates reach users

1. The [watcher](../.github/workflows/upstream-watch.yml) fetches upstream
   main and isolated release refs daily. [The local check](../scripts/upstream-status.sh)
   verifies the pin, separates stable tags from prereleases and counts
   released changes, later main commits and SQL files. A run summary works
   without Issues. It does not update code.
2. Maintainers review the range using [the sync guide](UPSTREAM_SYNC.md).
   The previous [v0.2.14 reconciliation](UPSTREAM_V0214_PARITY.md) used an
   explicit capability ledger. Keep this approach. A provider inventory
   refresh cannot add a protocol adapter, billing rule or database migration.
3. Settings uses [UpdateService](../backend/internal/service/update_service.go)
   to check published releases and a compatible Rework manifest. It caches
   results for 20 minutes. An upstream tag by itself never enables Install.
   Unlike stable upstream tags, qualified Rework version strings can contain
   the intended `-rework.N` suffix.
4. A separate host updater validates the artifact, migration bounds and
   operation. The app uses a Unix socket. The [updater guide](UPDATER.md)
   distinguishes a same-schema rollback from recovery after a schema change.
   Do not swap images manually or assume a database rollback is lossless.

## Ranked findings

**P1 / A1: Release detection and reporting failed.** High confidence in both
defects; the available run metadata cannot attribute every historical failure.
The old local script read plain tags and reported v0.2.15 even with v0.2.29
fetched under `refs/remotes/upstream/releases/`. The job always tried to
write an issue when a newer tag existed. The new report handles disabled
Issues, limits edits to an exact bot-owned issue in this fork, and preserves
the summary even if a later API call fails. It rejects a changed or unrelated
pin. Risk: low. Validate with the disposable Git fixture and a default-branch
run after review.

**P1 / A2: Unqualified upstream gap.** High confidence, high integration risk.
All 15 new SQL files use numbers in 242-252 already in this fork. The runner
tracks filenames and checksums, while the updater reasons about a numeric
schema ceiling. Different names do not make reused numbers safe. For example,
upstream 252 is channel pricing; Rework 252 is usage observation completeness.
A blind import could change persisted state without advancing the advertised
schema. No SQL, pin or release identity was changed in this work.

**P1 / A3: Partial fork release in the checkout.** High confidence, medium
change risk. The ten existing working-tree edits matched their files at .31,
but the parent checkout lacked the .29 dependency and .30 request-handling
patches. Restored the existing fork's [dependency patch](https://github.com/firedvl/sub2api-rework/commit/e4d096bda)
and [tool-image patch](https://github.com/firedvl/sub2api-rework/commit/20a5492f0)
without moving Git refs or adopting another release identity. Go, container
and CI toolchains now agree on 1.27.5. The Responses path recognizes images
in tool output, preserves usable parts and explicitly marks invalid image
parts unavailable. See [compatibility boundaries](CODEX_COMPATIBILITY.md).
The resulting tree is not a published .29, .30 or .31 artifact.

**P1 / A11: One rejected tool image could block later turns.** Reproduced
the reported count-only 400 using synthetic tool output. The original
[validation](../backend/internal/service/openai_tool_image.go) checked file
ends but missed corrupt PNG data in between. Both Responses HTTP paths
now support one targeted repair, subject to the shared retry budget. The
[regressions](../backend/internal/service/openai_tool_image_test.go) cover
56 images in a tool result, 56 separate results, a wrong media type,
an indexed rejection, cancellation, mixed inputs and repeat failures.
The 55 unrelated images stay unchanged. High confidence for those cases;
the live provider did not supply the offending bytes or index to this audit.
Do not infer a 56-image cap. Risk: medium, because a provider-rejected tool
part can be replaced with an explicit missing-image notice. Never blanket-drop
history or change a user's attachment.

**P2 / A4: Stale or false update status.** High confidence, low risk.
`UpdateService.getFromCache` previously checked the version but not the
build commit or pin. A failed uncached lookup started from the embedded
version and could read as current. Reject cross-build cache hits and
unmarked upstream prerelease tags, and leave unknown remote versions unknown.
Keep valid cached results with a warning when discovery fails.

**P2 / A5: Account refresh disrupted reading.** High confidence for full
refresh, medium for the exact original automatic trigger. A Chromium trace
showed the technical table dropping from 1,497 to 0 vertical pixels when
skeleton rows replaced existing content. A simple timer tick alone did not
reproduce that drop. [AccountsView](../frontend/src/views/admin/AccountsView.vue)
now keeps populated rows mounted for manual refresh, limits browser scroll
anchoring to avoid jumps on live sorts, cancels obsolete timer reads, and
updates last-use and RPM fields. [Usage cells](../frontend/src/components/account/AccountUsageCell.vue)
keep cached observations during a passive fetch. No saved scroll position
overrides a reader who moves during the request. Browsers still clamp offsets
when rows actually disappear. Navigation, filters and paging remain distinct.

**P2 / A6: Misleading Stats values and stale states.** High confidence,
medium risk. The database picks top keys by tokens; the old UI re-ranked
that subset by requests and computed percentages against only the subset.
[Stats](../frontend/src/views/admin/StatsView.vue) now ranks keys by tokens
and models by requests, with shares of the corresponding period total.
It separates no data from a failed fetch, drops late results, refreshes
same-range keys, and does not label the last range's totals as a new range.
The seven-day heatmap shares the default hourly request. Capacity deep links
skip hidden usage reads. The compact summary shows calendar-day average
(including the current partial day), tokens per request, cost per 1,000
requests and optional p95 latency. Ops provider traffic and billed usage
are different populations; do not reconcile them as one denominator.

**P2 / A7: Calendar boundaries differed across layers.** High confidence,
medium risk. [The handler](../backend/internal/handler/admin/dashboard_handler.go)
used 24 elapsed hours instead of next local midnight. The [queries](../backend/internal/repository/usage_log_repo_trend.go)
formatted timestamps in the database session zone, and trend caches did not
distinguish viewer zones. Bound the zone as a SQL parameter, separate the
cache entries and use raw rows when server rollups have different calendar
boundaries. Stats uses local clock slots. Missing spring hours remain empty;
the existing API's repeated fall hour shares one wall-clock label. The
range predicate remains on `created_at`. Query cost for a large cross-zone
fleet still needs a production-size benchmark.

**P2 / A8: Public showcase no longer wanted.** Deliberate exclusion, high
confidence, medium compatibility risk for external consumers. Removed the
public Model Plaza UI, public API, settings, navigation, translations and
its sole-purpose optional authentication path. Kept shared pricing behavior
in [Available Channels](../backend/internal/service/channel_available.go).
Old setting rows, if present, are inert; deleting production data or editing
historical migrations was not required. Discovery, provider routing and
billing remain separate from the removed page.

**P3 / A9: Account page downloaded unopened editors.** High confidence, low
risk. Create, Edit and Bulk Edit now load on first use. With the same locked
dependencies, Vite reported a drop in the Accounts route chunk from 892.78
to 442.79 kB (190.96 to 106.61 kB gzip). These are chunk sizes, not a claim
about total transfer or network time. Failed detail reads do not mount an editor.

**P3 / A10: Local test coverage gaps.** High confidence, low risk. Shortened
test-only Unix socket paths to avoid macOS bind failures. Re-enabled the
account-load batch integration test after five passing isolated runs with
unchanged assertions, then repeated the full repository suite.

## Upstream inventory

The columns count commits and paths from each preceding release, beginning
at v0.2.14. The 1,427 commits include merge commits; path counts are not
additive. The examples identify review work, not a per-commit parity claim.

| Target | Commit | Commits | Paths | SQL | Example review scope |
| --- | --- | ---: | ---: | ---: | --- |
| v0.2.15 | `f2669c8cf` | 146 | 278 | 1 | Provider profiles, search history, platform constraints |
| v0.2.16 | `01842576b` | 79 | 213 | 4 | Provider retry scope, group localization, Gemini cache storage |
| v0.2.17 | `060d01604` | 48 | 153 | 0 | Gemini compatibility and response timestamps |
| v0.2.18 | `ac1b8f127` | 45 | 114 | 1 | Vertex account quotas, Gemini image groups |
| v0.2.19 | `dece26153` | 71 | 259 | 2 | Retry policy, catalog caching, scoped admin keys, image billing |
| v0.2.20 | `dab829a4e` | 112 | 459 | 1 | Transport cooldowns and management OAuth |
| v0.2.21 | `10ba8f9b4` | 82 | 200 | 2 | Fable 5.2, logging, usage indexes and cache TTL |
| v0.2.22 | `b0fa9f3e6` | 187 | 340 | 2 | Group speed settings, usage rollup and pricing |
| v0.2.23 | `5af9afb58` | 32 | 90 | 1 | GPT-6.2 catalog, stream failover and channel pricing |
| v0.2.24 | `5c2982a81` | 110 | 190 | 0 | Image stream accounting; public Plaza changes excluded |
| v0.2.25 | `348997267` | 15 | 91 | 0 | Header override identity variables |
| v0.2.26 | `9494105c7` | 152 | 201 | 0 | Codex templates; recheck updater changes against host-updater design |
| v0.2.27 | `4f41f253f` | 86 | 179 | 0 | Account exclusions and risk-control UI |
| v0.2.28 | `aa5d53fe8` | 239 | 461 | 1 | Transport compression, monitoring, Ollama Cloud, non-streaming usage |
| v0.2.29 | `b0d971761` | 23 | 88 | 0 | GPT-6.3 Astra, service tier and cooldown handling |

The fork already has Fable 5.2 and Ollama-related code. Matching names alone
do not prove equivalent behavior. The upstream management MCP package,
scoped-admin-key and Gemini cache migrations, group ultrafast settings, and
explicit GPT-6.3 Astra handling require review. A model may appear via dynamic
discovery without all of its static defaults or pricing support. The Plaza
copy-ID feature is intentionally excluded. No other feature was removed
based on a guess about operator use.

## Coverage ledger

| Area | Review depth | Evidence and boundary |
| --- | --- | --- |
| Root, CI, release files and scripts | Inspected | Git refs and paths, manifests and lockfiles, Dockerfiles, Makefiles, release graph, watcher and GitHub run metadata. No remote writes. |
| Server startup, setup, config, web | Sampled | `cmd/server/main.go`, Wire providers and generated graph, migrations, setup and shutdown paths. HTTP shutdown uses five seconds; service cleanup has a separate ten-second budget. Embedded asset tests ran. |
| Server routes, handlers, settings, middleware | Inspected for changed contracts; sampled elsewhere | Router registration, admin checks, optional Plaza-only dependency removal, public injection, settings API snapshots, account ETags and dashboard caches. |
| Services, domain, model and provider adapters | Sampled | Forwarding, retry budgets, tool-image handling, billing, model catalog, scheduler, auth cache outbox, usage workers and cancellation. The hourly catalog job skips fresh entries and has per-account timeouts. No live provider inference. |
| PostgreSQL, Ent and migrations | Inspected changed queries and schema inventory; sampled repositories | Ent schema and wiring, migration advisory lock and checksums, transactional billing deduplication, raw/aggregate usage queries. Repository integration suite on a fresh disposable database. Generated ORM code was not manually audited line by line. |
| Redis, caches, asynchronous work | Sampled | Snapshot keys, account slots, wait counts, passive batch cap of six workers, usage pool overflow and shutdown. The default overflow policy runs synchronously; deployment overrides were not inspected. Redis integration tests ran. |
| Payment, audit, plugins, shared packages and utilities | Sampled | Package inventory, service boundaries, native tests, repository upgrades and regression checks. No live payment, credential, plugin installation or external callback tests. |
| Updater, updater client, update contract | Inspected discovery and compatibility; sampled install/recovery | Cache, stable tag checks, manifest limits, operation dispatch, backup checks, Unix client and regression tests. No host writes, Docker daemon or recovery drill. |
| Frontend views, data layer, shared UI and locales | Inspected changed flows; sampled remaining routes | Vue routes, stores, API types, account list, Stats, settings, layout, locale parity, desktop/phone light and dark rendering, browser interactions. |
| Deploy, docs, tools, local companions | Sampled | Version pins, release checks, sync and recovery guides. No deployment, external client logins or scheduled tasks. |
| Assets, historical ledgers, openspec, skills, generated and cached trees | Excluded from manual line review | Historical evidence remains unchanged. Scanned the new embedded output for removed feature references. Excluded local scratch material and third-party dependency trees. |

## Verification

| Check | Observed result |
| --- | --- |
| `./scripts/upstream-status.sh`, `sh scripts/test-upstream-status.sh` | Correct target and counts, offline baseline, annotation, namespace, prerelease, pin mismatch, disabled Issues and bot-owned create/edit cases passed. Actual remote reporting awaits a reviewed default-branch run. |
| `go test ./... -count=1` and `go test -tags=unit ./... -count=1` in backend | Passed. The unit tag matters; many packages have no untagged tests. |
| `go test -tags='unit embed' ./internal/web ./internal/server/routes -count=1` | Passed after rebuilding the frontend. |
| Repository integration tests | 1,545 passing test/subtest records, no skips in the final run. Docker was unavailable. A temporary Go overlay replaced container provisioning in the repository test harness with PostgreSQL 18.7 and Redis 8.4.10 on private Unix sockets. Ran `go test -tags=integration -overlay=<local overlay> -v ./internal/repository -run Test -count=1`. The normal assertions, migrations, and storage code ran. This does not certify Docker, systemd, other integration packages or a production upgrade. |
| Go lint | CI-pinned golangci-lint v2.14.0 passed. The older system binary could not read the Go export format. |
| Frontend | pnpm 9 frozen install, `make test-frontend`, full Vitest (366 files, 2,931 tests), and production build passed. The browser suite passed 193 Chromium cases with synthetic API fixtures. No provider credentials or production writes. |
| Release checks | `node tools/check_release_workflow.cjs`, `node tools/check_gateway_contract.cjs` and `git diff --check` passed. Clean-tree release qualification, publication, signed artifact installation and host recovery were not run. |

## Implementation and rollout plan

| Order | Disposition | Work, verification and stop conditions |
| --- | --- | --- |
| 1. Watcher (A1, A4) | Ready for review, implemented | Review scripts, workflow and update cache together. Rerun fixtures, then verify a summary on the default branch. Stop on a pin mismatch or missing report. Revert the reporting change separately if needed; no schema change. |
| 2. Fork alignment (A3, A10, A11) | Ready for review, implemented | Retain the original fork patch references and user edits. Verify dependency pins, gateway tests, socket tests and integration suite in CI. A clean candidate needs its own unused build identity. Stop if a release tag already exists or version pins diverge. |
| 3. Console and readings (A5-A9) | Ready for review, implemented | Ship server and embedded client together after reviewing the public endpoint removal. Test stale filters, list updates, quota refresh, empty windows, charts and both clock transitions. Compare query latency for the largest expected cross-zone window with representative data. If totals disagree or latency is unacceptable, hold the build. Same-schema rollback requires a previously approved artifact. |
| 4. Next upstream qualification (A2) | Blocked pending reconciliation | Start a separate sync from the reviewed fork tip. Freeze base/target SHAs, classify every commit by capability and mark Plaza excluded. Review provider behavior, SSE/WS retries, shims, pricing and migrations together. Never rewrite applied SQL. Allocate new forward migration IDs for required changes, test fresh and 252 upgrade paths, adjust updater schema bounds only after proof. Stop on unresolved features, duplicate numbering, unverified billing, or missing recovery evidence. |
| 5. Release | Separate authorization | Run a clean checkout through the release graph, container-backed tests and host staging. Require an approved manifest, immutable image, backup and recovery plan. Observe the post-release health checks before considering installation complete. |

The initial checkout was dirty and the branch was behind its remote. The
audit did not merge, publish or deploy code. The subsequent .32 release
candidate uses .31 as its parent and keeps the same schema and upstream pin.
