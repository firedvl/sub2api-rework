# Sub2API Rework

Sub2API Rework is an experimental, English-first fork of
[Wei-Shaw/sub2api](https://github.com/Wei-Shaw/sub2api). It develops a
provider-neutral gateway that lets OpenAI-compatible clients use one downstream
API key while Sub2API owns provider credentials, account pools, routing,
protocol translation, and usage accounting.

This repository is not a claim of compatibility with every model or provider.
Provider behavior can differ by account type and upstream transport. See
[Codex compatibility](docs/CODEX_COMPATIBILITY.md) for tested boundaries and
known limitations.

[Claude Code account modes](docs/CLAUDE_CODE_ACCOUNTS.md) documents separate native
subscription logins, explicit API-key-only routing and billing limits. The separate
[local warm-up companion](docs/CLAUDE_WARMUP.md) schedules the official client with
disabled defaults, native identity binding and explicit billing acknowledgement.

## Status

| Area | Status | Notes |
| --- | --- | --- |
| Upstream baseline | Supported | Pinned by the canonical release metadata and documented in `docs/UPSTREAM_SYNC.md` |
| One-key multi-provider routing | Experimental | Uses inherited API-key, group, account-pool, and composite-routing behavior |
| OpenAI-compatible gateway | Experimental | Preserves upstream Responses and Chat Completions paths |
| Codex client tools | Experimental | Antigravity forwarding reuses shared namespace and custom-tool adaptation |
| Standalone Codex web search | Experimental | Uses a separate, configurable `alpha_search` Composite route |
| Operator console | In review | One sidebar shell and token-based design system for operator and personal pages, adapted from codex-lb's neutral style |

Rework builds use their own version sequence. See the
[December 2026 audit](docs/REWORK_AUDIT.md) for the upstream gap, checks and
release boundaries.

## Direction

```text
OpenAI-compatible clients
          |
          | one downstream API key
          v
       Sub2API
          |
          +-- OpenAI-compatible accounts
          +-- Antigravity to Gemini or Claude
          +-- future provider adapters
```

Sub2API should keep provider authentication and routing behind the gateway. A
client should not need separate provider credentials or provider-specific
account knowledge.

## Start Here

- [Install and first request](deploy/README.md#install-rework)
- [Architecture](docs/ARCHITECTURE.md)
- [Development](docs/DEVELOPMENT.md)
- [Roadmap](docs/ROADMAP.md)
- [Upstream sync policy](docs/UPSTREAM_SYNC.md)
- [Safe release and updater architecture](docs/UPDATER.md)
- [Codex compatibility](docs/CODEX_COMPATIBILITY.md)
- [Codex standalone search](docs/CODEX_STANDALONE_SEARCH.md)
- [UI rework plan](docs/UI_REWORK.md)

The inherited deployment scripts and image defaults install upstream Sub2API and
have not all been qualified as rework releases. Follow the install guide to run
Rework, and review the configuration and secrets before exposing an instance to a
network.

Fresh setup generates an administrator login email and password when absent.
Generated credentials are stored in a private `admin-bootstrap.json` file in
the application data directory; logs show only its path. Supplied passwords
must be 8-72 bytes. See [setup and credential retrieval](deploy/README.md#how-auto-setup-works).

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md). New and substantially reworked public
material must be written in English. Do not rename protocol fields, serialized
fields, provider identifiers, or compatibility names for translation alone.

## Upstream and License

This project preserves the history of
[Wei-Shaw/sub2api](https://github.com/Wei-Shaw/sub2api) and tracks it through the
`upstream` Git remote. This branch integrates upstream v0.2.14; the complete
reconciliation record is in [UPSTREAM_V0214_PARITY.md](docs/UPSTREAM_V0214_PARITY.md).
This development baseline does not publish or deploy a new Rework release.
The baseline and sync process are recorded in
[docs/UPSTREAM_SYNC.md](docs/UPSTREAM_SYNC.md).

The project remains licensed under the
[GNU Lesser General Public License v3.0 or later](LICENSE). The upstream README
identifies Copyright (c) 2026 Wesley Liddick. No endorsement by the upstream
maintainers is implied.
