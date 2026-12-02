import unittest

import quality as q

N = len(q.DEPTH_RUBRIC)


class QualityTest(unittest.TestCase):
    def test_single_paper_reports_skip_cross_source_synthesis(self):
        single, comparison = {"category": "single"}, {"category": "comparison"}
        synthesis = [item["id"] for item in q.DEPTH_RUBRIC].index("cross_source_synthesis")
        self.assertFalse(q.applicable(single)[synthesis])
        self.assertTrue(all(q.applicable(comparison)))
        good = {"checks": [True] * N, "basis": ["ok"] * N}
        q.validate_depth(good, comparison)
        with self.assertRaises(ValueError):
            q.validate_depth(good, single)
        checks = [True] * N
        checks[synthesis] = None
        q.validate_depth({"checks": checks, "basis": ["ok"] * N}, single)

    def test_depth_verdict_must_be_complete_and_justified(self):
        case = {"category": "open"}
        good = {"checks": [True] * N, "basis": ["ok"] * N}
        for bad in [{**good, "checks": [True] * (N - 1)}, {**good, "checks": [None] * N},
                    {**good, "checks": ["true"] * N}, {**good, "basis": ["ok"] * (N - 1)},
                    {**good, "score": 5}]:
            with self.assertRaises(ValueError):
                q.validate_depth(bad, case)

    def test_only_order_consistent_preferences_count(self):
        first = ["A", "B", "tie", "A", "B", "tie"]
        swapped = ["B", "A", "tie", "A", "tie", "B"]
        self.assertEqual(q.combine_orders(first, swapped),
                         ["A", "B", "tie", "inconsistent", "inconsistent", "inconsistent"])
        with self.assertRaises(ValueError):
            q.validate_compare({"winners": ["A"] * N, "basis": ["ok"] * N, "score": 1})
        with self.assertRaises(ValueError):
            q.validate_compare({"winners": ["C"] * N, "basis": ["ok"] * N})

    def test_summaries_exclude_inapplicable_and_skipped(self):
        cases = [{"id": "s", "category": "single"}, {"id": "o", "category": "open"}]
        synthesis = q.applicable({"category": "single"}).index(False)
        single = [True] * N
        single[synthesis] = None
        grades = {"s-1": {"checks": single}, "o-1": {"checks": [False] * N}, "o-2": {"checks": [True] * N}}
        summary = q.depth_summary(cases, grades)
        self.assertEqual(summary["overall"]["cross_source_synthesis"], {"graded": 2, "rate": .5})
        self.assertEqual(summary["single"]["cross_source_synthesis"], {"graded": 0, "rate": None})
        pairs = {"a-1": {"winners": ["A"] * N}, "a-2": {"winners": ["inconsistent"] * N}, "a-3": {"winners": None}}
        self.assertEqual(q.compare_summary(pairs)["key_data"], {"A": 1, "B": 0, "tie": 0, "inconsistent": 1})

    def test_calibration_reports_agreement_and_kappa(self):
        labels = {f"k-{n}": [h] + [None] * (N - 1) for n, h in enumerate([True, True, False, False], 1)}
        grades = {f"k-{n}": {"checks": [j] + [None] * (N - 1)} for n, j in enumerate([True, False, False, False], 1)}
        result = q.calibration(labels, grades)
        first = result[q.DEPTH_RUBRIC[0]["id"]]
        self.assertEqual((first["labeled"], first["agreement"]), (4, .75))
        self.assertAlmostEqual(first["kappa"], .5)
        self.assertEqual(result[q.DEPTH_RUBRIC[1]["id"]], {"labeled": 0, "agreement": None, "kappa": None})


    def test_jev_asks_only_applicable_items_and_maps_back_in_order(self):
        single = {"category": "single"}
        questions = q.jev_questions(single)
        self.assertNotIn("cross_source_synthesis", questions)
        self.assertEqual({v["type"] for v in questions.values()}, {"noul"})
        answers = {key: {"type": "noul", "noul": 0.8} for key in questions}
        probabilities = q.validate_jev({"answers": answers}, single)
        self.assertEqual(len(probabilities), N)
        self.assertIsNone(probabilities[q.applicable(single).index(False)])
        for bad in [{}, {"answers": {**answers, "extra": {"type": "noul", "noul": 1}}},
                    {"answers": {**answers, "key_data": {"type": "noul", "noul": 1.2}}},
                    {"answers": {**answers, "key_data": {"type": "score", "score": 1}}}]:
            with self.assertRaises(ValueError):
                q.validate_jev(bad, single)

    def test_jev_depth_stores_probabilities_beside_llm_grades(self):
        import argparse, json, tempfile
        from pathlib import Path
        import experiment as e
        case = {"id": "o", "category": "open", "prompt": "task"}
        suite = {"protocol": {"open_instruction": "inst", "fixed_source_instruction": "x"}}
        seen = {}

        def fake_ask(state, questions, key, model):
            seen.update(state=state, key=key, model=model)
            return {"model": "jev-1.13.0", "usage": {"input_tokens": 10, "output_tokens": 1},
                    "answers": {k: {"type": "noul", "noul": 0.3} for k in questions}}

        original, q.ask_jev = q.ask_jev, fake_ask
        try:
            with tempfile.TemporaryDirectory() as folder:
                out = Path(folder)
                e.save_new(out / "observations" / "o-1.json", {"status": "completed", "answer": "报告"})
                args = argparse.Namespace(out=out, backend="jev", jev_key="k", judge_model="jev-1.13.0")
                q.depth_one(case, 1, suite, args)
                saved = json.loads((out / "depth-jev" / "o-1.json").read_text())
                self.assertFalse((out / "depth").exists())
        finally:
            q.ask_jev = original
        self.assertEqual(saved["probabilities"], [0.3] * N)
        self.assertEqual(saved["checks"], [False] * N)
        self.assertEqual(seen, {"state": {"task": "task\n\ninst", "report": "报告"}, "key": "k", "model": "jev-1.13.0"})

    def test_jev_rejects_reports_beyond_its_context(self):
        with self.assertRaises(ValueError):
            q.ask_jev({"report": "字" * (q.JEV_MAX_STATE_CHARS + 1)}, {}, "k")

    def test_probability_calibration_reports_auc_and_threshold(self):
        self.assertEqual(q.auc([(True, .9), (True, .6), (False, .6), (False, .1)]), .875)
        self.assertIsNone(q.auc([(True, .9)]))
        self.assertEqual(q.best_threshold([(True, .9), (True, .7), (False, .6), (False, .2)]),
                         {"threshold": .7, "agreement": 1.0})
        labels = {"k-1": [True] + [None] * (N - 1), "k-2": [False] + [None] * (N - 1)}
        grades = {"k-1": {"checks": [True] + [None] * (N - 1), "probabilities": [.9] + [None] * (N - 1)},
                  "k-2": {"checks": [False] + [None] * (N - 1), "probabilities": [.2] + [None] * (N - 1)}}
        first = q.calibration(labels, grades)[q.DEPTH_RUBRIC[0]["id"]]
        self.assertEqual((first["auc"], first["agreement"]), (1.0, 1.0))


if __name__ == "__main__":
    unittest.main()
