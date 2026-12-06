# Bifrost config

Bifrost is the model gateway described in
[ADR 0010](../../docs/technical-architecture/adr/0010-use-a-standalone-bifrost-model-gateway.md).
Both of its file configurations are committed:

| File | Used by |
|---|---|
| `config.json` | `compose.yaml` (local dev) |
| `config.prod.json` | `compose.prod.yaml`, mounted read-only over `/app/data/config.json` |

Chat generation goes through OpenRouter, which has one global endpoint, so
the two files differ only in key labels. Agents request models as
`openrouter/<OpenRouter model ID>`, for example `openrouter/qwen/qwen-plus`.
Bifrost strips the `openrouter/` prefix before it matches a key's `models`
list, so that list holds bare OpenRouter IDs.

The model client sends `x-bf-passthrough-extra-params: true` so Bifrost
forwards OpenRouter's `provider` routing field. DeepSeek requests are pinned
to one fp8 host in `internal/models/bifrost.go`; Qwen Plus has a single host.
Bifrost rewrites `reasoning` into `reasoning_effort` and cannot switch
reasoning off, so no thinking switch is sent. Check `reasoning_tokens` in
model spans to confirm a model is not reasoning by default.

## Credentials

The configs contain no secrets. Every key is an `env.<NAME>` reference that
Bifrost resolves from `infra/compose/.env`, which stays gitignored:

| Variable | Provider | When missing |
|---|---|---|
| `OPENROUTER_API_KEY` | `openrouter` (chat generation) | Chat, Research and Studio fail |
| `GEMINI_API_KEY` | `gemini` (retrieval embeddings, Source vision) | Source processing and retrieval fail; image Sources and PDF pages without a text layer cannot be read |
| `COHERE_API_KEY` | `cohere` (evidence reranking) | Bifrost still starts; search falls back to RRF-only ordering |

A key serves only the models in its `models` list; any other model gets an
immediate Bifrost 400. The `gemini` key lists `gemini-embedding-2` and
`gemini-3.5-flash-lite`, the Worker's `NANO_SOURCE_VISION_MODEL` default
(Google stopped serving `gemini-2.5-flash` to new keys; a call returns 404
"no longer available to new users", so an allowlisted model can still be
gone upstream). No
provider serves the transcription default `openai/whisper-1`, so audio
Sources fail until one is added.

`config_test.go` rejects any literal credential in either file and keeps the
two files identical apart from key labels. `cmd/worker` tests check that the
Worker's default models and the models pinned by the default Agent release
are routable here.

## Changing providers

Edit both files in the same commit. Deploys apply the change: the server's
`git reset --hard origin/main` updates the files, and Compose recreates
`bifrost`. A rebuilt server needs only `infra/compose/.env`.

Bifrost writes runtime state under `logs/`, which is gitignored.
