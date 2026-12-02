# Nano Notebook

A Notebook product: Members add Sources (uploads, URLs, PDFs, discovered web
pages), then ask Chat and Research Agents questions answered from Evidence.
Go backend (`cmd/`, `internal/`), React + Vite frontend (`web/`), Python and
Node sidecars (`services/`), eval tooling (`scripts/agent-eval`, `evals/`).

Read before naming things or crossing module boundaries:
`docs/technical-architecture/CONTEXT.md` (technical glossary) and
`docs/product-discovery/CONTEXT.md` (product glossary). Use their terms and
avoid the words they list under _Avoid_.

`internal/repodocs` tests this file: every `internal/` package must have a row
below and every repo path written in backticks must exist. Update the map in
the same commit that adds, removes or repurposes a package.

## Do not

- Start the app, the EC2 instance, or anything that calls a paid model API
  unless the user asks. Unit tests that need no external service are fine.
- Edit a versioned Agent Definition, prompt, Model Policy or release file that
  already exists. They are immutable references stored with every run; add a
  new version instead.
- Edit an applied migration. Postgres schema changes go into the migration
  list in `internal/app/db.go`; ClickHouse ones into
  `internal/collector/clickhouse_migrations.go`.

## Releasing an Agent change

A behavior change to an Agent ships as new versions, not edits:

1. New Definition `internal/agentcatalog/definitions/<name>.v<N+1>.json`, and a
   new prompt `internal/promptcatalog/prompts/<id>.v<N+1>.md` if the prompt changed.
2. New release `internal/agentcatalog/releases/nano.default.v<M+1>.json` pinning it.
3. Move `DefaultRelease` in `internal/agentcatalog/default_release.go` in the
   same commit; a test fails if a newer `nano.default` exists. A release that
   should not become the product default uses another line (e.g. `nano.drb`),
   selected with `NANO_AGENT_RELEASE`.
4. Update the counts and expectations in `internal/agentcatalog/catalog_test.go`
   and `internal/promptcatalog/catalog_test.go`, and add a release test that
   diffs the new release against the previous one.
5. Commit subject names the versions, e.g. "... (executor 48, release 63)".

## Commands

- `make test-go`: gofmt, all Go tests, vet, build. Starts Postgres, ClickHouse,
  object store and Redis via `infra/compose/compose.yaml`; `internal/app`
  alone takes ~8 minutes. For a quick loop, `go test ./internal/<pkg>/...` on
  packages without database tests.
- `make test-web` (frontend), `make test-eval-scripts` (Python eval scripts).
- `scripts/ci-changes` decides which suites and services a diff touches.

## Package map

Binaries in `cmd/`: `control-plane` (HTTP API), `worker` (durable Jobs and
Agent runs), `collector` and `agent-trace-processor` (trace ingestion),
`document-renderer`, `migrate`, and eval/bench tools (`agent-eval`,
`rag-eval`, `obs-bench`, `obs-query-bench`). Wiring of Tools and Actions into
Agents happens in `cmd/worker/main.go`.

| Package | Owns |
|---|---|
| `internal/app` | Control Plane HTTP routes, Postgres DB and migrations, registries; the integration test suite |
| `internal/agent` | Agent loop, Actions (Tools), executors, research runtime, guards; the largest package |
| `internal/agentcatalog` | Versioned Agent Definitions, Model/Context Policies, releases, `DefaultRelease` |
| `internal/promptcatalog` | Versioned prompts referenced by Definitions |
| `internal/skillcatalog` | Versioned Skills an Agent can `read_skill` |
| `internal/models` | Model request/decision types, Bifrost gateway client, provider capabilities |
| `internal/agentbatch` | Trace envelope senders (HTTP, Kafka) from Worker to collector |
| `internal/agentoutbox` | Postgres outbox that sends trace purge requests to Kafka |
| `internal/agentobs` | Agent observability spans and OpenTelemetry bridge |
| `internal/agenttraceprocessor` | Classifies and persists Durable Agent Trace messages from Kafka |
| `internal/agenteval` | Turns wrong production LLM decisions into replayable eval cases |
| `internal/collector` | ClickHouse trace store, ingestion, queries, purge, replay |
| `internal/replay` | Sealed (encrypted) replay payloads and their object staging |
| `internal/obsbench` | Deterministic observability benchmark inputs and results |
| `internal/platform` | Shared `metrics` and `telemetry` subpackages |
| `internal/identity` | Users |
| `internal/notebook` | Notebooks, membership, invitations, lifecycle |
| `internal/chat` | Chats and Messages storage |
| `internal/studio` | Studio outputs (generated artifacts) |
| `internal/evidence` | Evidence revisions: publishing and reading |
| `internal/jobs` | Generic durable Job store and queue |
| `internal/worker` | Worker service loop that claims and executes Jobs |
| `internal/workload` | Workload classes and their concurrency limits |
| `internal/realtime` | Postgres LISTEN wakeups for runs and Sources |
| `internal/mailoutbox` | Outbound email queue and SMTP sender |
| `internal/objectstore` | S3 / in-memory object storage, upload policies, content sniffing |
| `internal/source` | Source records, URL identity, duplicate detection |
| `internal/sourceadmission` | Scoring and policy for whether a candidate Source is admitted |
| `internal/sourcediscovery` | Source Discovery Sessions: bounded web search and candidate import |
| `internal/sourcejobs` | Lease queue for Source processing work |
| `internal/sourceprocessing` | Processes an admitted Source into normalized text and projections |
| `internal/sourceprojection` | Search projections (vectors) of Sources and reindexing |
| `internal/sourcepurge` | Deletes a Source's objects and projections |
| `internal/sourcemap` | Source Map artifacts (via the `services/source-map-parser` sidecar) |
| `internal/researchsource` | Imports PDFs found by Research as permanent Sources |
| `internal/normalize` | Extraction from HTML, PDF, OOXML, media, YouTube into normalized text |
| `internal/documentreading` | Document extraction shared by Source processing and Research URL reads |
| `internal/documentrender` | Document rendering engine behind `cmd/document-renderer` |
| `internal/webreader` | Adapter for the `services/web-reader` sidecar when HTML extraction fails |
| `internal/websearch` | Web Search Provider boundary; Brave adapter and cache |
| `internal/retrieval` | Chunking, BM25, sparse/dense embedding, RRF fusion pipeline |
| `internal/qdrantstore` | Qdrant vector store client |
| `internal/codesandbox` | Runs model-written code outside the Worker trust boundary |
| `internal/rageval` | Retrieval and RAG evaluation executors and fixtures |
| `internal/repodocs` | Tests that keep this file in sync with the repo |

## Evals

- `evals/agent/README.md`: Research Agent experiment protocol; graded by
  `scripts/agent-eval`.
- `evals/rag`, `evals/source-admission`: RAG and Source admission suites.
- `.codex-artifacts` is untracked scratch (DeepResearch Bench clone, papers,
  pilot outputs); never commit it.
