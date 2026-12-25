# Deployment History

Records of past production deployments, moved here from the
[updater guide](../UPDATER.md). They describe the state at the time of writing.
Do not follow the procedures below for a new installation.

Console redesign release `0.2.3-rework.22` deployed through updater 1.1.6 on November 15, 2026 at 8:36 PM Pacific, operation `upd-8694cec55241dee6aff8a1c5`, at unchanged schema 252. The command palette, detail drawers, phone navigation, and opt-in live Overview are live; Ask Gateway and `POST /api/v1/admin/operator-assistant` are removed. Both final CI/security pipelines and all publisher jobs passed. All 11 accounts, protected configuration, 325,644 historical usage rows, and four prior backups / 20 files are preserved. The verified `.21` source snapshot makes five backups. Cleanup retained `.22` and rollback `.21`, removed four old gateway images and 52 gateway cache records, and freed 2.87 GB; health passes. [Release acceptance](v0.2.3-rework.22.md) records the live UI, real-key usage, bounded Claude Code request, retry details, and candidates left for review.

Operator console and usage-limit release `0.2.3-rework.21` deployed through updater 1.1.6 on November 15, 2026 at 2:41 AM Pacific, operation `upd-f6f0e4bd2ac387389b272008`, at unchanged schema 252. Both final CI/security pipelines and all publisher jobs passed; each final Chromium run passed 193 tests. Live Overview, both Stats views, sidebar controls, real-key usage, and a bounded official Claude Code request pass. All 11 accounts, protected configuration, 322,210 historical usage rows, and three prior backups / 15 files are preserved. The verified new `.20` source snapshot makes four backups; the `.20` rollback image is retained. [Release acceptance](v0.2.3-rework.21.md) records artifacts, preservation, OAuth renewal, and verification limits.

Automatic model discovery release `0.2.3-rework.20` deployed through updater 1.1.6 on November 10, 2026 at 11:37 PM Pacific, operation `upd-ec6fd4a89ece31b958d09b35`, at unchanged schema 252. Live Fable 5.2 discovery and an official Claude Code request pass. Startup discovery refreshed ten supported accounts; later refreshes run hourly. All 11 accounts, protected configuration, 310,375 historical usage rows, and both prior backups are preserved; the verified new `.18` source snapshot makes three backups. [Release acceptance](v0.2.3-rework.20.md) records artifacts, checks, and provider limits. Candidate `.19` was withdrawn before host preparation or installation.

Claude Code catalog release `0.2.3-rework.18` deployed through updater 1.1.6 on 2026-11-01 Pacific, operation `upd-2a1aee9c8ebd8faeb6585885`, at unchanged schema 252. Public discovery now returns 14 named Claude models, including Haiku 5.5 and Sonnet 5.5, without internal aliases or dated/thinking duplicates. An official Claude Code request to Haiku 5.5 returned `OK` after rollout. All 10 current accounts, protected configuration, 288,686 historical usage rows, and the existing backup / five files are preserved; the verified new `.17` source snapshot makes two backups. [Release notes](v0.2.3-rework.18.md) record qualification and remaining limits.

Opus 5.5 catalog restoration `0.2.3-rework.17` deployed through updater 1.1.6 on 2026-10-31 Pacific, operation `upd-686b6f4a9e7c5c1a3b9ecb46`, at unchanged schema 252. Public authenticated model listing and retrieval return `claude-opus-5-5` using the existing composite key. An official Claude Code request at medium effort returned `OK` before rollout. All nine accounts, protected routing/billing/automation controls, 285,907 historical usage rows and 43 prior backups / 215 files are preserved; the verified new `.16` source snapshot makes 44 backups. [Release notes](v0.2.3-rework.17.md) record qualification and remaining limits.

Claude warm-up model fix `0.2.3-rework.16` deployed through updater 1.1.6 on 2026-10-30 Pacific, operation `upd-822b9aa18460ecf2388336f5`, at unchanged schema 252. All nine accounts, 285,047 historical usage rows and 42 prior backups / 210 files are preserved; a new verified `.15` source snapshot makes 43 backups. Both Claude warm-up opt-ins stay enabled. [Acceptance](../M26_ACCEPTANCE.md) records model-404 diagnosis, bounded live model/reset verification, exact artifacts and synthetic quota-failover checks.

Claude warm-up release `0.2.3-rework.15` deployed on 2026-10-30 through updater 1.1.6, operation `upd-5513ee8f122db9d70abae392`, at unchanged schema 252. All nine accounts, protected configuration, 283,871 historical usage rows and 41 prior backups / 205 files were preserved. A verified `.14` source snapshot makes 42 backups; conditional application-only rollback source is `.14`, digest `sha256:9993b8a04aa4c37a15bb61d579241dc8c4270493cdfa4b2d26160229856b1b46`. Both Claude account opt-ins remain off. [Acceptance](../M25_ACCEPTANCE.md) records exact artifacts, checks and live-provider limits.

M24 deployed `0.2.3-rework.14` from `e5db453b257de7e40c1aa0ebeb66202af152482c` through unchanged updater 1.1.6, operation `upd-96f7978082dca96b15559e46` (2026-10-27 20:22:54Z–20:23:24Z). Schema remains 252. All 40 prior backups / 200 files and 279,910 historical usage rows were preserved; the new verified `.13`/252 source snapshot makes 41 backups. Recorded application-only rollback source is `.13`, digest `sha256:02a9f1a2bc90b90fbdaa7e98956f051b806538d52c2635b5a470fc461699b877`, snapshot `20261027T202305Z-upd-96f7978082dca96b15559e46`, subject to exact updater identity/state/schema/backup checks. [M24 acceptance](../M24_ACCEPTANCE.md) records passed publisher, runtime, preservation, cache and UI checks plus one background Gemini Drive-scope 403 log exception. No rollback or recovery occurred.

M23 deployed `0.2.3-rework.13` from `5ed4ba6c2586e9959de02ac062c41b94ac4e308b` through unchanged updater 1.1.6, operation `upd-29bf5aee86b2344b131bd51b` (`2026-10-19T19:24:25Z`–`19:24:50Z`). Schema remains 252. All 39 historical backups / 195 files were preserved; the verified new `.12`/252 source snapshot makes 40 backups. The recorded application-only rollback is `.12`, digest `sha256:5290dd50af481f7203dc35195dc8eb90d2a09b8848cc1d2d1f95889ba7dcd1fa`, snapshot `20261019T192431Z-upd-29bf5aee86b2344b131bd51b`. It remains conditional on exact updater identity/state/schema/backup checks; verify image and health after any authorized rollback. No rollback or recovery was performed. Post-exposure failure still enters critical even at unchanged schema. [M23 acceptance](../M23_ACCEPTANCE.md#production-release-acceptance--pass) records publisher, image/manifest, health and preservation evidence. Billing, credentials, routing and automation controls remain preserved; no live paid/API-pool or warm-up activation occurred. Earlier records below remain historical.

M22 deployed `0.2.3-rework.12` from `40c1f7b4adb62b18b1317f8c6b9e10e30e8c1704` through unchanged updater 1.1.6, operation `upd-513c5bcb1d2226a413f738db` (`2026-10-19T05:47:12Z`–`05:47:40Z`). Schema advanced 251→252. All 38 historical backups / 190 files were preserved; the new verified source 251 snapshot makes 39. The recorded source is `.11`, digest `sha256:d13bc3ffaff1e0ae021baaec0694b7c3e510ca0575e1d100f9d5718d8807be83`, snapshot `20261019T054720Z-upd-513c5bcb1d2226a413f738db`. **Ordinary application-only rollback is blocked after this schema advancement.** Recovery after possible exposure requires the protected two-stage rescue protocol, a separate incident-specific destructive acknowledgement, and possible reconciliation of later writes. No rollback or recovery was performed. [M22 acceptance](../M22_ACCEPTANCE.md#production-release-acceptance--pass) records the image/manifest, publisher, health and preservation evidence. Billing, credentials, routing and automation controls were preserved; no paid inference, new API pool or Claude schedule was activated. Earlier release records and procedures below remain historical evidence.

M21 deployed `0.2.3-rework.11` from `ec84acdba727b2b0f36a630fffcf926a379e7470` through updater 1.1.6, operation `upd-041c96472c5f7d8be09e0920`. Schema remains 251. The recorded application-only rollback is `.10`, digest `sha256:7c276b3cd58e48c8095d46d8d439c5d6f7f6b8ad10968c273e5b73e9748202f2`; it was not executed. All 37 historical backups were retained byte-for-byte and the new pre-install snapshot makes 38. Follow the normal verified prepare/install and rollback procedures below; never replace containers directly. [M21 acceptance](../M21_ACCEPTANCE.md) records the canonical manifest/image and preservation evidence. Code deployment creates no API pool and activates no local schedule.

## Updater Version Notes

Updater `1.1.6` fixes the source-write window in `1.1.5`: install verifies
application quiescence before taking the pre-update snapshot. Releases advancing
beyond schema249 from `.8` require `minimum_updater_version >= 1.1.6`.
The candidate is pulled and verified before shutdown. If shutdown or backup
preparation fails before candidate activation, the updater restarts and checks
the unchanged source without restoring the database. A failed source restart
remains critical. Accepting a new install revokes the previous rollback/recovery
handle; its backup files remain preserved. Interrupted installs fail closed.

This is source preparation only. Production remains `.7`, schema249, updater
`1.1.5`; replacing the production updater requires separate authorization.

Updater `1.1.5` replaces unsafe post-exposure restore in `1.1.4`. It reads
legitimate schema-v2 state from `1.1.4`, keeps `/v1/status` compatible with the
immutable `.6` application's strict client, and adds `/v1/recovery` for rescue
identity and consent. Replace it only while the deployment is healthy and idle.
An interrupted operation starts in `critical` and quiesces the application;
restarting the updater does not resume an install or infer recovery from schema.

Production remains `.6` at schema244 until a separately authorized production
updater installation and qualification. This source change does not authorize
production installation or `.7` release preparation.

Release `0.2.3-rework.1` requires updater `1.1.4` before preparing or installing
the release. Follow this replacement procedure while `.13` remains healthy and
idle. Version `1.1.4` accepts the existing `1.1.3` policy/state and keeps the
status response schema compatible with the running `.13` application. New
backups record checksums required for explicit post-success database recovery.

Version `1.1.3` scopes Compose decoding to fields the updater validates, so valid
fields on unrelated services cannot fail application preflight. It retains the
`1.1.2` Redis reply validation instead of trusting `redis-cli`'s zero exit status.
It accepts an exact `PONG` without incidental client auth, then retries with the
managed service credential only when Redis requires authentication.

## Roll Out 0.1.183-rework.8 From Current Production

Use this flow only after `0.1.183-rework.8` is published. Current production
already runs application `0.1.183-rework.3`, migration `232`, and updater `1.1.3`,
and already has `RuntimeDirectoryPreserve=restart`. This rollout replaces the
base unit to add the private updater home. It does not replace the updater binary
or recreate the application. Do not retry `0.1.183-rework.7` after `.8` exists.

1. Install the `.8` base unit, verify it, and reload systemd:

   ```bash
   sudo install -o root -g root -m 0644 \
     deploy/updater/sub2api-rework-updater.service \
     /etc/systemd/system/sub2api-rework-updater.service
   sudo systemd-analyze verify /etc/systemd/system/sub2api-rework-updater.service
   sudo systemctl daemon-reload
   ```

2. Record the runtime directory identity and the application, PostgreSQL, and
   Redis container IDs as shown below.
3. Restart the updater with `systemctl restart`. Verify the runtime directory
   identity is unchanged and updater `1.1.3` is healthy and idle.
4. From the existing application, verify `updater.sock` is reachable. Verify the
   application has no Docker socket and all three container IDs are unchanged.
5. Run the raw Compose preflight with the production file order:

   ```bash
   docker compose --project-directory /opt/sub2api \
     -f /opt/sub2api/docker-compose.yml \
     -f /opt/sub2api/docker-compose.updater.yml \
     --env-file /opt/sub2api/.env \
     config --no-interpolate --format json
   ```

   This host-side command checks the file order and raw Compose syntax. The
   following updater `prepare` is the authoritative preflight under the hardened
   service with its private home; do not treat the host command as a substitute.

6. Prepare `0.1.183-rework.8` and require updater state `prepared` before install.
7. Install `0.1.183-rework.8`. Verify migration remains `232`, updater status is
   healthy, the application reaches `updater.sock`, the application has no Docker
   socket, and the application, PostgreSQL, and Redis container IDs remain the
   recorded values.

## Recover A Partial 1.1.1 Bootstrap

For a healthy `0.1.183-rework.3` deployment at migration `232` where updater
`1.1.1` was installed but remains inactive and the application has not yet been
recreated with socket access:

1. Replace the inactive updater binary with reviewed updater `1.1.3`.
2. Change `audit_path` in the root-owned schema-v2 policy to
   `/var/lib/sub2api-rework-updater/audit.jsonl`. Do not rewrite other custom
   administrator paths. Preserve any audit file at the old configured path as
   incident evidence before changing it.
3. Install the updated base unit, regenerate the deployment-specific drop-in,
   and run `systemd-analyze verify` before enabling and starting the updater.
4. Verify updater status through its Unix socket.
5. Recreate only the existing `0.1.183-rework.3` application with the complete
   ordered Compose file set so it receives socket access. Verify health and
   migration `232` before preparing or installing `0.1.183-rework.8`.

This recovery does not repeat the completed `231` to `232` migration.
