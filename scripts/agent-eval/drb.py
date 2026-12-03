#!/usr/bin/env python3
"""DeepResearch Bench (DRB) adapter: run DRB queries through the local product, export DRB raw_data.

Scoring stays in the upstream DRB repository (paid judge calls); this script never calls a model.
"""
import argparse
import concurrent.futures
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import uuid

import experiment as e

BENCH_REPO = "https://github.com/Ayanami0730/deep_research_bench.git"
# Pinned upstream revision (2026-09-29, Apache-2.0). Bumping it changes the task set or scorer.
BENCH_COMMIT = "f2735b5c3636759c22f9e936c0232de8bf545b67"
DEFAULT_BENCH = e.ROOT / ".codex-artifacts/deep_research_bench"
URL = re.compile(r"https?://[^\s)\]>\"']+")


def fetch(args):
    """Clone the scorer at the pinned revision. Free: no judge call happens here."""
    bench = args.bench
    if not bench.exists():
        subprocess.check_call(["git", "clone", "--quiet", BENCH_REPO, str(bench)])
    subprocess.check_call(["git", "-C", str(bench), "fetch", "--quiet", "origin", BENCH_COMMIT])
    subprocess.check_call(["git", "-C", str(bench), "checkout", "--quiet", "--detach", BENCH_COMMIT])
    print(f"{bench} at {BENCH_COMMIT}; {len(load_queries(bench))} queries")


def load_queries(bench):
    path = bench / "data/prompt_data/query.jsonl"
    queries, seen = [], set()
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line.strip():
            continue
        query = json.loads(line)
        if (type(query.get("id")) is not int or query["id"] in seen
                or query.get("language") not in {"zh", "en"} or not query.get("prompt")):
            raise ValueError("invalid or duplicate DRB query")
        seen.add(query["id"])
        queries.append(query)
    if not queries:
        raise ValueError("empty DRB query file")
    return queries


def select(queries, ids="", language="", limit=0):
    chosen = [q for q in queries if (not ids or q["id"] in {int(x) for x in ids.split(",")})
              and (not language or q["language"] == language)]
    if limit:
        chosen = chosen[:limit]
    if not chosen:
        raise ValueError("no matching DRB queries")
    return chosen


def manifest(bench):
    files = subprocess.check_output(["git", "ls-files", "internal", "cmd/control-plane",
                                     "cmd/worker", "go.mod", "go.sum"], cwd=e.ROOT, text=True).splitlines()
    code = e.digest("\n".join(p + ":" + e.digest((e.ROOT / p).read_bytes()) for p in files).encode())
    return {"commit": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=e.ROOT, text=True).strip(),
            "runtime_source_sha256": code, "bench_commit": BENCH_COMMIT,
            "query_sha256": e.digest((bench / "data/prompt_data/query.jsonl").read_bytes()),
            "protocol": "DRB prompt verbatim with no added instruction; planner questions answered with "
                        "recommended defaults; first plan accepted; one trial per task; no experiment retries."}


def trial(query, out, base):
    key = f'drb-{query["id"]}'
    result_path = out / "observations" / (key + ".json")
    if result_path.exists():
        return key + " already recorded"
    # Same crash/resume rule as experiment.py: never silently resample an admitted task.
    e.save_new(out / "started" / (key + ".json"), {"id": query["id"]})
    api = e.API(base)
    api.call("/api/v1/auth/register", {"email": f"eval-{uuid.uuid4().hex}@example.test",
                                       "password": "Eval!" + secrets.token_urlsafe(24)})
    notebook = api.call("/api/v1/notebooks", {"title": "DRB evaluation " + key})["notebook"]["id"]
    chat = api.call(f"/api/v1/notebooks/{notebook}/chats", {})["chat"]["id"]
    admission = api.call(f"/api/v1/chats/{chat}/messages", {
        "id": str(uuid.uuid4()), "content": query["prompt"], "time_zone": "Asia/Shanghai",
        "mode": "research", "source_ids": []})
    admission = {"notebook_id": notebook, "chat_id": chat, **admission}
    e.save_new(out / "admissions" / (key + ".json"), admission)
    session_id = admission["research_session_id"]
    get_session = lambda: api.call(f"/api/v1/research-sessions/{session_id}")
    planned, asked = e.settle_planning(api, session_id, get_session)
    plan = planned.get("plan")
    article, status, bindings = "", planned["session"]["status"], [e.run_binding(admission["run_id"])]
    if status == "awaiting_confirmation" and plan and not plan["content"].get("clarifying_questions"):
        api.call(f"/api/v1/research-sessions/{session_id}/start",
                 {"plan_version": plan["version"], "time_zone": "Asia/Shanghai"})
        finished = e.wait_for(get_session, lambda x: x["session"]["status"] in e.TERMINAL, 3000)
        status = finished["session"]["status"]
        article = finished.get("report", {}).get("content_markdown", "")
        bindings.append(e.run_binding(finished["session"]["execution_run_id"]))
    elif plan:
        status = "clarification_required"
    e.save_new(result_path, {"id": query["id"], "status": status, "article": article,
                             "plan": plan, "planner_questions": asked, "bindings": bindings})
    e.record_process(out, key, admission)
    return f"{key} {status}"


def run(args):
    queries = select(load_queries(args.bench), args.ids, args.language, args.limit)
    args.out.mkdir(parents=True, exist_ok=True)
    current = manifest(args.bench)
    path = args.out / "baseline.json"
    if path.exists():
        if json.loads(path.read_text()) != current:
            raise ValueError("code or DRB queries changed; use a new output directory")
    else:
        e.save_new(path, current)
    with concurrent.futures.ThreadPoolExecutor(max_workers=args.workers) as pool:
        futures = [pool.submit(trial, q, args.out, args.api) for q in queries]
        errors = 0
        for future in concurrent.futures.as_completed(futures):
            try:
                print(future.result(), flush=True)
            except Exception as error:
                errors += 1
                print("INCOMPLETE: " + str(error), flush=True)
    if errors:
        raise RuntimeError(f"{errors} incomplete DRB tasks")


def observations(out):
    return {o["id"]: o for o in (json.loads(p.read_text()) for p in sorted((out / "observations").glob("drb-*.json")))}


def rows(queries, observed, allow_partial=False):
    """DRB raw_data rows. A failed task exports an empty article: it is scored, not dropped."""
    missing = [q["id"] for q in queries if q["id"] not in observed]
    if missing and not allow_partial:
        raise ValueError(f"{len(missing)} tasks unobserved, e.g. {missing[:5]}; export withheld")
    return [{"id": q["id"], "prompt": q["prompt"], "article": observed[q["id"]]["article"]}
            for q in queries if q["id"] in observed]


def check(args):
    """Free sanity checks before paying for the judge."""
    queries = {q["id"]: q for q in load_queries(args.bench)}
    observed = observations(args.out)
    by_status = {}
    for o in observed.values():
        by_status[o["status"]] = by_status.get(o["status"], 0) + 1
    print(f"observed {len(observed)}/{len(queries)}: {by_status}")
    for o in sorted(observed.values(), key=lambda o: o["id"]):
        q = queries[o["id"]]
        urls = len(set(URL.findall(o["article"])))
        flag = "" if o["article"].strip() and urls else "  <- empty article or no URL (FACT scores 0)"
        print(f'{o["id"]:>3} {q["language"]} {o["status"]:<22} {len(o["article"]):>6} chars {urls:>3} urls{flag}')


def export(args):
    if not re.fullmatch(r"[A-Za-z0-9._-]+", args.model_name):
        raise ValueError("model name is used as a file name")
    queries = select(load_queries(args.bench), args.ids, args.language, args.limit)
    data = rows(queries, observations(args.out), args.allow_partial)
    text = "".join(json.dumps(row, ensure_ascii=False) + "\n" for row in data)
    target = args.bench / "data/test_data/raw_data" / (args.model_name + ".jsonl")
    target.write_text(text, encoding="utf-8")
    (args.out / (args.model_name + ".jsonl")).write_text(text, encoding="utf-8")
    print(f"{len(data)} rows -> {target}")


def env_file_keys(path, names):
    """Read named keys from a dotenv file without echoing them."""
    keys = {}
    if path.exists():
        for line in path.read_text().splitlines():
            name, _, value = line.partition("=")
            if name.strip() in names and value.strip():
                keys[name.strip()] = value.strip().strip("'\"")
    return keys


def score(args):
    """Paid: RACE (gpt-5.5 + gpt-5.6-luna cleaning) and FACT (gpt-5.4-mini + Jina) via OpenRouter."""
    if not args.yes:
        raise SystemExit("score calls paid judge models; rerun with --yes")
    python = args.bench / ".venv/bin/python"
    raw = args.bench / "data/test_data/raw_data" / (args.model_name + ".jsonl")
    if not python.exists() or not raw.exists():
        raise SystemExit("missing scorer venv or export; run fetch/export and see evals/drb/README.md")
    env = {**os.environ, "LLM_BACKEND": "openrouter",
           **env_file_keys(e.ROOT / "infra/compose/.env", {"OPENROUTER_API_KEY", "JINA_API_KEY"})}
    env.update({k: v for k, v in os.environ.items() if k in {"OPENROUTER_API_KEY", "JINA_API_KEY"} and v})
    if not env.get("OPENROUTER_API_KEY"):
        raise SystemExit("OPENROUTER_API_KEY not set")
    fact = not args.race_only
    if fact and not env.get("JINA_API_KEY"):
        raise SystemExit("FACT needs JINA_API_KEY; set it or pass --race-only")
    query = "data/prompt_data/query.jsonl"
    extra = (["--limit", str(args.limit)] if args.limit else []) + (
        ["--only_zh"] if args.language == "zh" else ["--only_en"] if args.language == "en" else [])
    steps = [["deepresearch_bench_race.py", args.model_name, "--raw_data_dir", "data/test_data/raw_data",
              "--max_workers", str(args.judge_workers), "--query_file", query,
              "--output_dir", f"results/race/{args.model_name}", *extra]]
    if fact:
        d = f"results/fact/{args.model_name}"
        n = ["--n_total_process", str(args.judge_workers)]
        steps += [["-m", "utils.extract", "--raw_data_path", str(raw), "--output_path", d + "/extracted.jsonl", "--query_data_path", query, *n],
                  ["-m", "utils.deduplicate", "--raw_data_path", d + "/extracted.jsonl", "--output_path", d + "/deduplicated.jsonl", "--query_data_path", query, *n],
                  ["-m", "utils.scrape", "--raw_data_path", d + "/deduplicated.jsonl", "--output_path", d + "/scraped.jsonl", *n],
                  ["-m", "utils.validate", "--raw_data_path", d + "/scraped.jsonl", "--output_path", d + "/validated.jsonl", "--query_data_path", query, *n],
                  ["-m", "utils.stat", "--input_path", d + "/validated.jsonl", "--output_path", d + "/fact_result.txt"]]
    for name in ["race", "fact"]:
        (args.bench / "results" / name / args.model_name).mkdir(parents=True, exist_ok=True)
    for step in steps:
        print("$ python -u " + " ".join(step), flush=True)
        subprocess.check_call([str(python), "-u", *step], cwd=args.bench, env=env)
    print(f"results in {args.bench / 'results'}/{{race,fact}}/{args.model_name}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=["fetch", "run", "check", "export", "score"])
    parser.add_argument("--bench", type=Path, default=DEFAULT_BENCH)
    parser.add_argument("--out", type=Path)
    parser.add_argument("--api", default="http://127.0.0.1:8080")
    parser.add_argument("--workers", type=int, default=2)
    parser.add_argument("--ids", default="", help="comma-separated DRB ids for a pilot")
    parser.add_argument("--language", choices=["zh", "en"], default="")
    parser.add_argument("--limit", type=int, default=0)
    parser.add_argument("--model-name", default="")
    parser.add_argument("--judge-workers", type=int, default=10)
    parser.add_argument("--race-only", action="store_true", help="skip FACT (no Jina key needed)")
    parser.add_argument("--yes", action="store_true", help="confirm paid judge calls")
    parser.add_argument("--allow-partial", action="store_true", help="pilot export; not a leaderboard result")
    args = parser.parse_args()
    if args.command not in {"fetch", "score"} and not args.out:
        parser.error("--out is required")
    if args.command in {"export", "score"} and not args.model_name:
        parser.error(args.command + " needs --model-name")
    if not 1 <= args.workers <= 8:
        parser.error("workers must be between 1 and 8")
    if args.api != "http://127.0.0.1:8080":
        parser.error("this adapter uses the local Compose product and database")
    {"fetch": fetch, "run": run, "check": check, "export": export, "score": score}[args.command](args)


if __name__ == "__main__":
    main()
