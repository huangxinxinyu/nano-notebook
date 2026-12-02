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


if __name__ == "__main__":
    unittest.main()
