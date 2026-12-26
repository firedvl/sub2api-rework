# Codex Compatibility

## Scope

This project targets OpenAI Codex CLI through the Responses API with one
downstream Sub2API key. Compatibility is versioned by Codex release and by the
selected provider transport.

For the separate built-in Images request, group permissions, subscription
routing and live checks, see [Codex image generation](codex-image-generation.md).

## Current Baseline

| Capability | Status | Boundary |
| --- | --- | --- |
| Codex Responses through OpenAI-compatible accounts | Experimental | Inherited from upstream `v0.1.183` |
| Ordinary function and shell tools | Experimental | Requires normal Responses tool conversion |
| Namespace and custom client tools through Antigravity | Experimental | Antigravity-specific Responses forwarding reuses shared lowering and restoration |
| Native hosted web search plus custom functions through Antigravity | Known limitation | The observed `v1internal` transport rejects `googleSearch` with `functionDeclarations` in one request |
| Standalone `web.run` search | Experimental | Matches the Codex `rust-v0.149.0` alpha-search contract; provider qualification remains transport-specific |

## Native Gemini Responses

For a route using the native Gemini Responses adapter, send text input and
use plain text output. Omit the top-level `reasoning` option, image input and
structured `text.format` values. The adapter rejects those requests before
forwarding. It can still carry a model's encrypted reasoning across turns
when the client replays the conversation. These limits apply to this adapter
and do not describe Gemini's other endpoints.

## Images in tool results

On the OpenAI Responses HTTP route, structured tool results can carry
images even when the latest user message is text. The gateway counts
these images for vision routing. It checks inline base64 data and file
framing for PNG, JPEG, GIF and WebP without decoding pixels. It replaces
each broken image part with a "Tool image unavailable" text part so the
model knows the image is missing. It keeps the tool call, text and other
images. It does not fetch remote URLs or file IDs.

If an OpenAI HTTP 400 identifies an invalid image, both normal forwarding
and passthrough can retry once against the same account. The retry uses the
existing request-wide compatibility budget. Only the final structured tool
output is eligible. The gateway checks PNG chunk lengths and checksums
without inflating pixels. It repairs a wrong data-URL type or missing base64
padding when possible. It replaces a broken PNG or an image the provider
explicitly identified by output-part index with an unavailability notice.
It never drops all images to force a response. Unrelated errors, ambiguous
paths, canceled requests and already committed responses do not trigger this
retry. This is not a WebSocket or live-provider qualification.

The number in an error such as "56 tool images and 0 message images" is a
count of candidates in that request, not a provider limit or proof that 56
images failed. A client may resend earlier screenshots on a text-only turn.
If no repair is possible, regenerate the affected tool result or continue in
a new conversation without the old screenshots.

- `openai.tool_image_invalid`: invalid before forwarding.
- `openai.tool_image_recovery`: submitted a changed request. Includes count,
  first zero-based input and part indexes, and reason. This is not proof the
  retry succeeded.
- `openai.input_image_rejected`: final rejection, with a sanitized reason,
  counts, first allowlisted tool label, and structured indexes when supplied.

These events do not include images, URLs, prompts, file IDs, call IDs, or
arbitrary tool names.

## Responses Client-Tool Bug

The generic Responses-to-Anthropic path lowers Codex client tools before
conversion and restores their original shape in the response. The
Antigravity-specific `ForwardAsResponses` path bypassed that shared adapter.
This affected custom tools, tool search, namespaces, namespace children, tool
choice rewriting, history rewriting, and response restoration.

The fix is useful independently of web search: Antigravity forwarding should
reuse the same client-tool mapping for request conversion and for buffered and
streaming response restoration.

## Mixed Native Search

Antigravity's private `v1internal` transport rejects mixed native Google Search
and function declarations even when the request includes the canonical
`toolConfig.includeServerSideToolInvocations=true` setting. Camel-case,
snake-case, and dual-alias requests all returned the same upstream HTTP 400;
search-only and function-only requests succeeded.

All Antigravity OAuth paths now reject that final v1internal shape before OAuth
or upstream I/O with a provider capability error. They do not drop either tool
or claim that search ran. Public Gemini tool-combination support does not
establish support in the private Antigravity `v1internal` endpoint.

The implemented alternative is Codex standalone search: advertise `web.run` as
a client-side tool, keep it beside normal function tools in the inference
request, and let Codex make a separate authenticated search call. Composite
groups can route that call through the `alpha_search` endpoint scope while the
normal Responses request keeps its inference provider route.

See [Codex standalone search](CODEX_STANDALONE_SEARCH.md) for the pinned
protocol, configuration, routing, PAT fallback, and acceptance gate.

Public upstream context: [Wei-Shaw/sub2api issue #5843](https://github.com/Wei-Shaw/sub2api/issues/5843).
Mixed-tool evidence: [issue #5709](https://github.com/Wei-Shaw/sub2api/issues/5709),
[PR #5711](https://github.com/Wei-Shaw/sub2api/pull/5711),
[PR #5725](https://github.com/Wei-Shaw/sub2api/pull/5725), and
[issue #6464](https://github.com/Wei-Shaw/sub2api/issues/6464).
The endpoint distinction is also documented by
[Antigravity-Manager's mapper](https://github.com/lbjlaq/Antigravity-Manager/blob/ba7b945f1a275a1a3642a0174b086bf9f42fc31a/src-tauri/src/proxy/mappers/common_utils.rs)
and Google's separate
[Gemini Generate Content tool-combination guide](https://ai.google.dev/gemini-api/docs/generate-content/tool-combination).
