# DeepResearch Bench (DRB)

External benchmark for Nano's Research mode: 100 expert-written tasks (50 zh, 50 en,
22 domains), scored by the upstream DRB repository.
Paper https://arxiv.org/abs/2506.11763 · site https://deepresearch-bench.github.io/ ·
code https://github.com/Ayanami0730/deep_research_bench (Apache-2.0).

- **RACE** (report quality): a judge scores the report against a reference report
  (Gemini Deep Research, April 2025) on comprehensiveness, insight, instruction
  following and readability; `S_target / (S_target + S_reference)`, so 0.5 = reference.
- **FACT** (citations): statement–URL pairs are extracted from the article, pages are
  fetched with Jina, and a judge checks support. Only URLs written in the article
  count; a report without inline URLs gets no effective citations.
- Judges at the pinned revision: RACE `gpt-5.5`, article cleaning `gpt-5.6-luna`,
  FACT `gpt-5.4-mini`. Scores from different judges are not comparable.

## Pipeline

`scripts/agent-eval/drb.py` only produces DRB input; it never calls a model itself.
The product run (step 2) and DRB scoring (step 5) both cost money.

```bash
# 1. Clone the scorer at the pinned commit (free)
python3 scripts/agent-eval/drb.py fetch

# 2. Run tasks through the local product (scripts/start first). Pilot a few tasks first.
#    `run` polls the Control Plane until each task ends: restarting the Control Plane or
#    Worker mid-run leaves the task incomplete, and a rerun needs a new --out directory.
#    NANO_AGENT_RELEASE on both services picks the release (e.g. nano.drb@1).
python3 scripts/agent-eval/drb.py run --out .codex-artifacts/drb-v60 --ids 1,51 --workers 1
python3 scripts/agent-eval/drb.py run --out .codex-artifacts/drb-v60          # all 100

# 3. Free sanity check: status, length and URL count per article
python3 scripts/agent-eval/drb.py check --out .codex-artifacts/drb-v60

# 4. Write data/test_data/raw_data/<model-name>.jsonl into the scorer checkout
python3 scripts/agent-eval/drb.py export --out .codex-artifacts/drb-v60 --model-name nano-v60
#    (pilot: add --ids 1,51 --allow-partial; then score with DRB's --limit / --only_zh)

# 5. Score (paid; judges via OpenRouter). Reads OPENROUTER_API_KEY / JINA_API_KEY from
#    the environment or infra/compose/.env. --race-only skips FACT when there is no Jina key.
#    Locally the key lives in the Bifrost container: prefix the command with
#    OPENROUTER_API_KEY=$(docker exec compose-bifrost-1 printenv OPENROUTER_API_KEY), pass
#    --bench as an absolute path, and set MAX_OUTPUT_TOKENS=32000 on a small credit balance.
(cd .codex-artifacts/deep_research_bench && python3 -m venv .venv && .venv/bin/pip install -r requirements.txt)
python3 scripts/agent-eval/drb.py score --model-name nano-v60 --yes
#    pilot: --limit 2 or --language zh; results/{race,fact}/nano-v60/ inside the scorer checkout
```

Protocol (recorded in `baseline.json` with code fingerprint and query hash):
- The DRB prompt is sent verbatim to Research mode with no added instruction.
  Language, length and format come from the task, as for any other submitter.
- Planner questions are answered with the recommended defaults and the first plan
  is accepted. If the planner still requires clarification, the task gets an empty
  article and is scored, not dropped.
- One trial per task, no experiment-level retries. A `started/` reservation without an
  observation blocks silent resampling, as in `experiment.py`.
- `process/drb-<id>.json` stores model calls and input/cached/output tokens per task.
  Use the pilot's numbers to estimate the cost of the full run.

## Frozen configuration

DRB runs use release `nano.drb@3` on main at `b5891dc` or later (start both services with
`NANO_AGENT_RELEASE=nano.drb@3`). Changes since then that are not gated by a version can
move scores, so name the commit with each run.

- Planner `research.planner@20` (prompt `agent.deep-research-planner@16`) on DeepSeek V4 Pro.
- Executor `research.executor@51`: prompt `agent.deep-research-executor@20` (research
  first, then write once), main agent on V4 Pro, subagents on V4 Flash, each scout capped
  at 3 search decisions; limits 200 model calls and 360 actions per tree.
- Client-side, all releases: DeepSeek reasoning off (`reasoning_effort: none`); OpenRouter
  hosts Baidu, then SiliconFlow, then DeepInfra, all fp8; planner context gives the date
  without the time zone and names English or Chinese as the Member language.
- Reference result: task 51, 2026-12-03, RACE 0.541. It took 23 min, made 72 search
  queries, and used 8.6M input and 104K output tokens.

## Leaderboard checklist

Before the first full run
- [ ] Pilot 2–4 tasks (both languages); read the reports and check that `check` shows inline URLs.
- [ ] Estimate cost from the pilot's `process/` tokens × provider prices, plus judge cost.
- [ ] Confirm the search provider quota covers ~100 runs (Brave free-tier quota has run out before).
- [ ] Decide whether the planner's clarification step should be skipped in benchmark runs. A
      task that ends in `clarification_required` scores 0.
- [x] Freeze the release (agent definitions, model policies) and record it in the run name:
      see Frozen configuration.

Self-scored run
- [ ] Full 100-task run, `check` clean, export, score with the pinned DRB commit.
- [ ] Compare with the published Deep Dog 2 profile (V4 Pro supervisor + V4 Flash sub-agents,
      overall 0.5432) and other open-source entries **under the same judge**.
- [ ] Read the per-dimension scores and the lowest-scoring tasks before changing anything.
- [ ] Run at least twice before claiming a difference between releases; DRB has one sample per task.

Official submission (email per the upstream README "Submit to Leaderboard")
- [ ] Raw `<model-name>.jsonl` with all 100 articles.
- [ ] A temporary GPT-5.5 key valid during their evaluation window.
- [ ] License statement (open source or proprietary).
- [ ] Optional: `race_result.txt`, `fact_result.txt`.
- [ ] Before submitting, re-read the upstream README; the judge and requirements changed in 2026.

Guardrails
- Do not tune prompts on the 100 DRB tasks and then report DRB as held-out. Develop on
  `evals/agent` suites; use DRB as the external check.
- DRB measures long-form open-web reports. It does not cover Nano's notebook-grounded
  research over user sources; keep `evals/agent` for that.
