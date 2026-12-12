# Codex image generation in simple mode

## Diagnose the group 403

In Ops, filter by the request time, route and status. Match the key's group
to the error's group internally. Do not export keys, account IDs, request
bodies or headers. The message `Image generation is not enabled for this group`
comes from the gateway. A rejection before account selection has no upstream
status and no inference usage row. It says nothing about upstream entitlement.

The alias `POST /images/generations` normalizes to `/v1/images/generations`.
Before .29 the simple-mode admin API omitted the permission on reads and
discarded it on writes. The model could be absent in a denial log even
when the request contained a valid model.

API-key authentication loads the key's group. Composite routing resolves
the model and target platform, not a replacement permission group. Simple
mode shares account pools by platform. Changing an OpenAI account's group
or enabling vision input does not grant this key image generation.

Migration 134 added `groups.allow_image_generation` (non-null, default false)
and backfilled existing OpenAI, Gemini and Antigravity groups, not Composite.
Grok has separate defaults. Omission on update preserves the value.
The existing ungrouped-key rule and route-level group checks are unchanged.

## Enable one group

1. Find the group on the intended key in Admin. Confirm all keys sharing the
   group should have access. In Accounts, check **all** schedulable OpenAI
   accounts, not just linked accounts. Check the plan, model mapping for
   `gpt-image-2`, image cooldown, tool policy and included allowance.
   Confirm paid credits, extra usage and automatic recharge cannot be used
   at the provider. A cached balance or OAuth login cannot prove this.
   **Stop if you cannot establish this for every eligible account.**
2. With deployment approval, deploy the patched backend and frontend together.
   Keep `RUN_MODE=simple`. Set `GATEWAY_OPENAI_SUBSCRIPTION_ONLY_GROUP_IDS`
   in the gateway process to the numeric key-group ID (comma-separated for
   multiple authorized groups), or set `gateway.openai_subscription_only_group_ids`
   to the equivalent YAML list. Verify the running configuration before
   enabling generation. An empty list leaves normal scheduling in place.
3. With permission-change approval, open `/admin/groups`, edit the key's
   **Composite** group, check **Image Generation Pricing > Allow image
   generation for this group**, and save. Alternatively use the authenticated
   admin `PUT /api/v1/admin/groups/{id}` with just
   `{"allow_image_generation":true}`. Reopen the dialog or GET the group
   and check `data.allow_image_generation`. Do not change pricing, enable
   batch generation or edit Postgres directly.
4. Saving invalidates that group's API-key snapshots in process and Redis,
   including subscriber invalidation. Check a new request, not an open
   WebSocket. If stale, compare the persisted flag, key assignment and
   cache invalidation health. Do not flush shared caches.

The restriction applies to **all OpenAI scheduling for the listed groups**,
including text, Images and Responses. Both schedulers exclude API keys,
setup tokens, free or missing plans, agent identities, personal access
tokens and accounts configured for automatic reset credits. The credential
check also covers the resolved owner. Subscription priority alone is not
an exclusion rule. Other groups and provider platforms keep their policies.

An eligible subscription may fail over to another eligible subscription.
An exhausted pool refuses service; an upstream 429 can return a retry
interval, while no eligible account at selection time can give a capacity
error. Check Ops for the original upstream status. Never retry to force
acceptance. Simple mode records usage and estimated costs without debiting
the gateway wallet. Key rate limits can still apply. Provider-side credit
spending is outside that ledger and is not disabled by this setting.

To roll back, revoke the group flag first and verify readback before
removing the restriction or reverting the release. No schema change.

## Verify one authorized request

Codex CLI 0.177.1 (openai/codex tag `rust-v0.177.1`, files
`codex-rs/ext/image-generation/src/tool.rs` and
`codex-rs/codex-api/src/endpoint/images.rs`) uses a separate Images request
for the built-in tool. A passive namespace in a Responses turn is not that
request. A new still uses `gpt-image-2`, a prompt, auto quality and size,
and opaque or transparent background. The client reads `data[0].b64_json`.
OAuth normally uses `/backend-api/codex/images/generations`; a missing
endpoint (404/405) can use the same account's Codex Responses endpoint.
Native Responses clients can also send an explicit `image_generation`
tool. Check partial images, final `image_generation_call.result` and
`response.completed`; do not count partial events as separate images.

1. Record the starting usage, available included quota, provider credit
   state and wallet. After approval, ask Codex once for a red square on
   the left and a blue circle on the right, on white. No CLI/API fallback.
2. Match the request to Ops and Usage. Check group, OAuth account and plan,
   actual upstream endpoint, requested/sent/reported model, final image
   count, dimensions and provider usage. Check wallet and provider charges
   independently. A disconnect may still produce upstream usage; check
   before any retry. A missing usage row alone does not prove zero cost.
3. Use the exact local path reported by Codex. On macOS, inspect with
   `sips -g format -g pixelWidth -g pixelHeight "$file"`, decode to a
   disposable PNG with `sips -s format png "$file" --out "$tmp/decoded.png"`
   and hash the original with `shasum -a 256 "$file"`.
4. Only after confirming the Claude route has no paid overflow, run
   `claude --model claude-opus-5-5 --effort high` through FDVL. Ask it to
   read the **original** file locally and describe the contents without
   telling it the expected answer. No upload to a third-party file host.
   Native Messages carries base64 PNG, JPEG, WebP or GIF image blocks,
   including in tool results. The default gateway body cap is 256 MiB
   including base64; ingress and provider limits can be lower. Treat a 413
   as a request-size failure and inspect upstream 400s for invalid media.
   Compare `requested_model`, `upstream_model`, `upstream_response_model`,
   `requested_reasoning_effort` and `reasoning_effort` in usage logs.
   The last field records gateway effort, not upstream confirmation.
