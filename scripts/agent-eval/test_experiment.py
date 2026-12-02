import copy
import unittest
from pathlib import Path

import experiment as e


class ExperimentTest(unittest.TestCase):
    def test_live_baseline_requires_both_service_processes(self):
        with self.assertRaises(ValueError):
            e.verify_live_baseline({"processes": []})

    def test_retry_selection_only_includes_execution_failures(self):
        import tempfile
        with tempfile.TemporaryDirectory() as folder:
            out = Path(folder)
            for number, status in enumerate(["failed", "completed", "cancelled"], 1):
                e.save_new(out / "observations" / f"single-react-{number}.json",
                           {"case_id": "single-react", "trial": number, "status": status})
            self.assertEqual(e.failed_trials(out), [{"case_id": "single-react", "trial": 1}])

    def test_settle_planning_answers_each_batch_with_recommendations(self):
        states = [
            {"session": {"status": "awaiting_input"}, "pending_questions": {"action_id": "decision:1/action:0", "questions": [{"id": "scope"}]}},
            {"session": {"status": "awaiting_input"}, "pending_questions": {"action_id": "decision:3/action:0", "questions": [{"id": "depth"}]}},
            {"session": {"status": "awaiting_confirmation"}, "plan": {"version": 1}},
        ]
        calls = []

        class FakeAPI:
            def call(self, path, data=None):
                calls.append((path, data))
                return {}

        planned, asked = e.settle_planning(FakeAPI(), "research_x", lambda: states.pop(0), seconds=5)
        self.assertEqual(planned["session"]["status"], "awaiting_confirmation")
        self.assertEqual(asked, [[{"id": "scope"}], [{"id": "depth"}]])
        self.assertEqual(calls, [
            ("/api/v1/research-sessions/research_x/answers", {"action_id": "decision:1/action:0", "answers": [], "use_recommended": True}),
            ("/api/v1/research-sessions/research_x/answers", {"action_id": "decision:3/action:0", "answers": [], "use_recommended": True}),
        ])

    def setUp(self):
        self.cases = [{"id": x, "category": "single" if x < "C" else "research"} for x in "ABCD"]
        self.rows = [{"case_id": case, "trial": i + 1, "pass": value}
                     for case, values in zip("ABCD", [[True, False, False], [False, True, True],
                                                     [False, False, False], [True, True, True]])
                     for i, value in enumerate(values)]

    def test_empirical_task_metrics(self):
        report = e.summarize(self.cases, self.rows, 3)
        self.assertEqual(report["overall"], {"tasks": 4, "trials": 12, "pass_at_1": .5,
                                           "pass_at_k": .75, "pass_pow_k": .25})
        self.assertEqual(report["categories"]["single"]["pass_at_k"], 1)
        self.assertEqual(report["categories"]["research"]["pass_pow_k"], .5)

    def test_incomplete_duplicate_unknown_or_ungraded_trials_are_not_scores(self):
        invalid = [self.rows[:-1], self.rows + [self.rows[0]],
                   self.rows + [{"case_id": "unknown", "trial": 1, "pass": True}]]
        for value in [None, "false", 1]:
            rows = copy.deepcopy(self.rows)
            rows[0]["pass"] = value
            invalid.append(rows)
        rows = copy.deepcopy(self.rows)
        rows[0]["trial"] = 0
        invalid.append(rows)
        for rows in invalid:
            with self.subTest(rows=rows), self.assertRaises(ValueError):
                e.summarize(self.cases, rows, 3)

    def test_all_rubric_items_and_evidence_must_pass(self):
        case = {"rubric": ["method correct", "limitations correct"]}
        observation = {"status": "completed", "answer": "report"}
        grade = {"checks": [True, True], "evidence_supported": True, "no_fabrication": True}
        self.assertTrue(e.verdict(case, observation, grade))
        self.assertFalse(e.verdict(case, observation, {**grade, "checks": [True, False]}))
        self.assertFalse(e.verdict(case, observation, {**grade, "evidence_supported": False}))
        self.assertFalse(e.verdict(case, {**observation, "status": "failed"}, grade))
        self.assertFalse(e.verdict(case, {**observation, "answer": ""}, grade))
        for checks in [[True], [True, "true"], [True, None]]:
            with self.assertRaises(ValueError):
                e.verdict(case, observation, {**grade, "checks": checks})

    def test_dataset_covers_approved_research_distribution(self):
        suite = e.load_suite(e.ROOT / "evals/agent/research-v1.json")
        counts = {kind: sum(c["category"] == kind for c in suite["cases"])
                  for kind in ["single", "comparison", "open"]}
        self.assertEqual(counts, {"single": 4, "comparison": 6, "open": 10})
        self.assertEqual(suite["repeats"], 5)
        for case in suite["cases"]:
            self.assertEqual(bool(case["sources"]), case["category"] != "open")

    def test_v2_adds_only_conflicting_evidence_cases(self):
        v1 = e.load_suite(e.ROOT / "evals/agent/research-v1.json")
        v2 = e.load_suite(e.ROOT / "evals/agent/research-v2.json")
        self.assertEqual(v1["protocol"], v2["protocol"])
        old = {case["id"]: case for case in v1["cases"]}
        added = [case["id"] for case in v2["cases"] if case["id"] not in old]
        self.assertEqual(added, ["compare-self-correction", "open-debate-evidence"])
        for case in v2["cases"]:
            if case["id"] in old:
                self.assertEqual(case, old[case["id"]])

    def test_output_files_are_create_only(self):
        import tempfile
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "trial.json"
            e.save_new(path, {"pass": False})
            with self.assertRaises(FileExistsError):
                e.save_new(path, {"pass": True})
            self.assertIn("false", path.read_text())

    def test_stale_grade_cannot_score_a_different_observation(self):
        observation = b'{"answer":"changed"}'
        with self.assertRaises(ValueError):
            e.verify_grade_observation({"observation_sha256": e.digest(b"old")}, observation)
        e.verify_grade_observation({"observation_sha256": e.digest(observation)}, observation)

    def test_process_signals_count_repeats_loops_and_claim_stances(self):
        def act(run, name, value, status="succeeded", output_status=None):
            return {"run_id": run, "decision_no": 1, "name": name, "input": value,
                    "status": status, "output_status": output_status}
        record = {
            "trees": [{"model_calls": 9, "actions": 8, "input_tokens": 1000, "cached_input_tokens": 200, "output_tokens": 300}],
            "runs": [{"started": 100.0, "finished": 160.5}, {"started": 110.0, "finished": 150.0}],
            "actions": [
                act("root", "web_search", {"query": "multi agent debate reasoning benchmark"}),
                act("root", "web_search", {"query": "multi agent debate reasoning benchmark"}),
                act("root", "web_search", {"query": "multi agent debate reasoning benchmarks"}),
                act("root", "web_search", {"query": "self consistency baseline cost"}),
                act("child", "web_search", {"query": "multi agent debate reasoning benchmark"}),
                act("child", "read_source", {"source": "a"}, "domain_error"),
                act("child", "read_source", {"source": "b"}, "domain_error"),
                act("child", "record_claim", {"stance": "contradicts"}, output_status="verified"),
                act("child", "record_claim", {}, output_status="not_found"),
            ],
        }
        signals = e.process_signals(record)
        self.assertEqual((signals["model_calls"], signals["actions"], signals["runs"]), (9, 9, 2))
        self.assertEqual(signals["wall_seconds"], 60.5)
        self.assertEqual((signals["exact_repeats"], signals["near_repeats"], signals["cross_run_repeats"]), (1, 0, 1))
        self.assertEqual((signals["domain_errors"], signals["max_error_streak"]), (2, 2))
        self.assertFalse(signals["suspected_loop"])
        self.assertEqual(signals["claims"], {"status": {"verified": 1, "not_found": 1},
                                             "stance": {"contradicts": 1, "unspecified": 1}})

    def test_rereading_the_workspace_after_a_write_is_not_a_repeat(self):
        def act(name, value, error_code=None):
            return {"run_id": "root", "name": name, "input": value, "status": "succeeded",
                    "output_status": None, "error_code": error_code}
        section = {"path": "sections/01.md"}
        record = {"trees": [], "runs": [], "actions": [
            act("read_research_file", section),
            act("edit_research_file", {"path": "sections/01.md", "old": "a", "new": "b"}),
            act("read_research_file", section),
            act("read_research_file", section),
            act("read_url", {"url": "https://example.com"}),
            act("read_url", {"url": "https://example.com"}, "research_duplicate_action"),
        ]}
        signals = e.process_signals(record)
        self.assertEqual((signals["exact_repeats"], signals["near_repeats"], signals["blocked_repeats"]), (2, 0, 1))

    def test_reworded_chinese_searches_are_near_repeats(self):
        record = {"trees": [], "runs": [], "actions": [
            {"run_id": "r", "name": "web_search", "input": {"query": q}, "status": "succeeded", "output_status": None}
            for q in ["多智能体辩论 推理 提升 实验", "多智能体辩论 推理 提升 实验结果", "多智能体辩论推理提升实验对比",
                      "多智能体辩论 推理 提升 实验 结果"]]}
        signals = e.process_signals(record)
        self.assertGreaterEqual(signals["near_repeats"], 3)
        self.assertTrue(signals["suspected_loop"])
        self.assertIsNone(signals["wall_seconds"])

    def test_process_summary_reports_missing_trails(self):
        signal = {"model_calls": 4, "actions": 3, "input_tokens": 10, "output_tokens": 5, "wall_seconds": 2.0,
                  "exact_repeats": 1, "near_repeats": 0, "cross_run_repeats": 2, "suspected_loop": True,
                  "claims": {"status": {}, "stance": {"qualifies": 2}}}
        summary = e.process_summary([{"id": "a"}, {"id": "b"}], 2, {"a-1": signal, "a-2": {**signal, "model_calls": 8}})
        self.assertEqual(summary["a"]["model_calls"], 6)
        self.assertEqual((summary["a"]["suspected_loop_trials"], summary["a"]["contradicting_or_qualifying_claims"]), (2, 4))
        self.assertEqual((summary["b"]["recorded_trials"], summary["b"]["model_calls"], summary["b"]["exact_repeats"]), (0, None, None))

    def test_preparation_retry_never_replaces_an_admitted_trial(self):
        self.assertTrue(e.can_retry_preparation(False, ["failed", "ready"]))
        for admitted, states in [(True, ["failed"]), (False, ["processing"]),
                                  (False, ["failed", "processing"]), (False, []),
                                  (False, ["ready"])]:
            self.assertFalse(e.can_retry_preparation(admitted, states))


if __name__ == "__main__":
    unittest.main()
