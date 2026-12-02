# Research Agent baseline experiment

This suite evaluates Nano Notebook's actual research work: 4 single-paper reading
tasks, 6 paper comparisons and 10 open research investigations. The original
papers and task-specific rubrics are in [research-v1.json](research-v1.json).
The suite was written before observing outputs. It is a small exploratory suite,
not a standardized benchmark or a statistically representative sample.

## Fixed experiment

- Baseline: the current product release `nano.default@25`, with its unchanged
  Chat/Research model policies (`aliyun/qwen-plus`, temperature 0). Do not raise
  temperature to make attempts more diverse or change prompts to improve scores.
- Each task runs five times. Every trial creates a fresh local evaluation account,
  Notebook and Chat. Fixed-paper tasks upload identical versioned PDF bytes and
  wait until all selected Sources are Ready. Open research starts without Sources.
- Fixed-paper tasks enter Chat; open tasks enter Research. The driver accepts the
  first complete plan with no clarifying questions, without editing or coaching.
  A request for additional clarification does not satisfy this fixed protocol.
- The real HTTP API admits runs and the real Worker executes them. The driver
  does not reconstruct or substitute a tool registry, Agent Loop or model call.
  Product-internal retries are part of the baseline; no extra attempt is sampled
  to replace an unsuccessful trial.
- Baseline JSON records Git revision, runtime source fingerprint, suite hash and
  release. Source manifest records exact PDF URLs and byte hashes. Each observed
  run records the actual admission-pinned definition/model/context policy hashes.
  A provider's mutable model alias and changing public web remain reproducibility
  limits even with these pins. Temperature 0 does not guarantee IID randomness.

## Run locally

Start the existing development product using `scripts/start`. This runner uses
the local API at port 8080 and the local Compose PostgreSQL database for read-only
baseline verification. It creates only dedicated evaluation accounts/data; it
does not access personal Notebook content. Do not point it at production.

```bash
python3 -m venv .codex-artifacts/agent-eval-venv
.codex-artifacts/agent-eval-venv/bin/pip install -r scripts/agent-eval/requirements.txt
python3 -m unittest discover -s scripts/agent-eval -p 'test_*.py'
python3 scripts/agent-eval/experiment.py run --out .codex-artifacts/research-baseline --workers 4
.codex-artifacts/agent-eval-venv/bin/python scripts/agent-eval/grade.py --out .codex-artifacts/research-baseline
python3 scripts/agent-eval/experiment.py report --out .codex-artifacts/research-baseline --grades .codex-artifacts/research-baseline/grades.json
```

`--cases single-react,open-context` runs a first subset with the same five trials
per task. A later invocation with the same output directory skips completed
observations without resampling them. An existing `started/<task>-<n>.json`
without an observation stops that trial from being silently repeated after a
crash. Inspect its admission and finish the existing run; do not delete the
reservation merely to replace an inconvenient result. `experiment.py collect
--out <directory>` reads the already admitted runs' published results from the
local database without rerunning them. This also avoids the current in-flight
Chat snapshot API's nested-query `conn busy` error; it does not change execution.
Incomplete trials or
missing grades prevent aggregate report generation.

PDF fixture preparation is serialized to fit the existing renderer capacity.
Only Source processing can be retried (up to three preparation attempts per
file), before admitting an Agent. `--retry-preparation` can recover a previously
failed setup only after checking that its Sources are terminal and no Chat
message/Agent trial was admitted. The original preparation reservation and
recovery record remain on disk. It cannot replace failed Agent outputs.

## Suite versions

- `research-v1.json` is the frozen baseline (`nano.default@25`, 20 tasks).
- `research-v2.json` keeps all 20 v1 tasks unchanged and adds two
  conflicting-evidence tasks: `compare-self-correction` (Self-Refine and
  Reflexion against "Large Language Models Cannot Self-Correct Reasoning Yet")
  and `open-debate-evidence` (open research on whether multi-agent debate
  helps). They test whether a report presents both sides and explains the
  conflict by experimental conditions instead of picking one. v2 pins
  `nano.default@59`; run it with `--suite evals/agent/research-v2.json` into a new
  output directory. v1 and v2 scores are not directly comparable.

## Process metrics

After each observation the runner stores `process/<task>-<n>.json`, read from the
local database: model calls, Actions, input/cached/output tokens of every Agent
tree the trial used, wall time, and the Action trail. From it, deterministic
signals are computed: exact repeats (same Action name and input in one Run), near
repeats (same name, >=80% term overlap in one Run, e.g. a reworded search),
cross-Run repeats, the longest domain-error streak, a suspected-loop flag, and
claim-card counts by verification status and stance. `experiment.py process
--out <dir>` backfills these for already observed trials while the database
still holds their Runs.

These metrics never change a trial's pass/fail. The report lists per-task medians
of cost and sums of repeat/loop counts so releases can be compared on cost and
looping, not only on quality. Thresholds are in `experiment.py`.

## Report depth (non-gating)

`quality.py` evaluates analytical depth separately from pass/fail, using one frozen
task-independent rubric of six binary behaviors: concept-based organization,
cross-source synthesis (not applicable to single-paper tasks), stated evidence
strength, key data with conditions, causal explanation, and implicit expert
expectations. Writing style is excluded: SANRA dropped its writing item because
human raters could not agree on it.

```bash
python3 scripts/agent-eval/quality.py depth --out <experiment> --judge-model <model>
python3 scripts/agent-eval/quality.py compare --a <baseline> --b <candidate> --target <dir> --judge-model <model>
python3 scripts/agent-eval/quality.py calibrate --out <experiment> --labels human-labels.json
```

- `depth` stores `depth/<task>-<n>.json` and a per-item rate per category.
- `compare` judges each shared task's reports pairwise, once in each order, because
  single-report scores cluster and order shifts judgments. Only an order-consistent
  preference is a win; a flip is reported as `inconsistent`. Report lengths are
  stored so length bias can be checked.
- `calibrate` takes human labels `{"<task>-<n>": [true|false|null, ...]}` in rubric
  order and reports per-item agreement and Cohen's kappa. Do not interpret depth
  numbers for an item before its agreement with human labels is acceptable.
- `--judge-model` is required so the judge is chosen deliberately; prefer a model
  family different from the Agent under test.
- `--backend jev` grades depth with TypeSafe's Jev decision model instead of an
  LLM. Each applicable item becomes a yes/no question; Jev returns a probability,
  not text, and repeats exactly for the same input. Results go to `depth-jev/`
  beside the LLM's `depth/`, with `checks` at the 0.5 cut. The key comes from
  `TYPESAFE_API_KEY` or `--jev-key-file` (plain text). Reports must stay under
  Jev's 32k-token state limit, so Jev backs depth only, never source-checked
  grading. `calibrate --backend jev` adds per-item AUC and the threshold that
  best agrees with human labels; tuned on the same labels, that agreement is
  optimistic.

## Task criteria score (non-gating)

`research-criteria-v1.json` gives every v2 task (and so every v1 task) its own
weighted items in two dimensions taken from DeepResearch Bench's RACE:
comprehensiveness (did the report cover what this task needs) and insight (did it
explain, weigh and bound what it found). The suite rubric already checks the
task's explicit instructions, so it counts as the third dimension,
instruction following. RACE's fourth dimension, readability, is left out: judges
reward length and structure, and SANRA dropped its writing item for poor human
agreement.

```bash
python3 scripts/agent-eval/quality.py criteria --out <experiment> --judge-model <model>
```

- Each item is a yes/no decision, not a 0-10 rating; binary items agree with
  humans better. A dimension's score is the weight of its satisfied items (item
  weights sum to 1), instruction following is the share of rubric items
  `grade.py` passed, and the total is `100 × Σ dimension weight × dimension score`
  with dimension weights 0.35 / 0.40 / 0.25 (comprehensiveness / insight /
  instruction following).
- A trial without a `grade.py` verdict has no total; run `grade.py` first.
- `criteria-report.json` gives each task's mean, min and max over repeats, then
  category and overall means of task means.
- Criteria are frozen per task by prompt hash: a changed prompt is rejected until
  its criteria are rewritten. Items must not restate rubric items, so nothing is
  counted twice. Paper facts named in fixed-source items were checked against the
  paper text.
- The score never changes pass/fail. Like depth, it needs human calibration before
  small differences are read as real; `--backend jev` stores probabilities for
  that in `criteria-jev/`.

## Binary grading

Each trial passes only if it produces the requested deliverable, all task-specific
rubric items pass, key claims are supported by identified original evidence, and
there is no material fabrication. A completed run status alone is insufficient.

`grade.py` is a separate evaluator, not part of the tested Agent. It gives a fixed
Qwen judge the frozen rubric, the actual output, product citations, and full text
of the fixed papers or independently fetched cited public sources. The grading
prompt is hashed and each verdict is tied to the observation hash. Unavailable
source text is explicitly marked unavailable; oversized judge contexts stop for
review rather than silently truncating evidence. These model judgments are not
human ground truth. Review representative positive/negative and ambiguous
judgments before interpreting the report; document any adjudication separately.

The public report contains aggregate rates, per-task pass/fail outcomes and the
non-gating process table. Underlying answers and grading evidence are retained for
reproducibility, without building a Trace UI, cost dashboard or failure-analysis
product.

For N tasks with c_i successes out of five:

- Pass@1 = mean(c_i / 5), the empirical average single-run success rate.
- Pass@5 = mean(c_i > 0), the fraction with at least one successful trial.
- Pass^5 = mean(c_i = 5), the fraction with all five successful trials.

The report also computes these separately for the three task categories. It does
not apply `1-(1-p)^5` to an overall success rate, drop failed runs, or convert
partial experiments into full-suite scores. Higher Pass@5 does not imply that a
real user can automatically identify the successful answer.
