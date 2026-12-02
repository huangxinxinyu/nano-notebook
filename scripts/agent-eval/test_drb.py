import json
import tempfile
import unittest
from pathlib import Path

import drb


def bench_with(queries):
    folder = tempfile.TemporaryDirectory()
    path = Path(folder.name) / "data/prompt_data/query.jsonl"
    path.parent.mkdir(parents=True)
    path.write_text("".join(json.dumps(q, ensure_ascii=False) + "\n" for q in queries), encoding="utf-8")
    return folder


QUERIES = [{"id": 1, "topic": "Finance", "language": "zh", "prompt": "中文问题"},
           {"id": 2, "topic": "Science", "language": "en", "prompt": "English question"}]


class DRBTest(unittest.TestCase):
    def test_load_rejects_duplicate_ids(self):
        with bench_with(QUERIES + [QUERIES[0]]) as folder:
            with self.assertRaises(ValueError):
                drb.load_queries(Path(folder))

    def test_select_by_language_and_ids(self):
        self.assertEqual([q["id"] for q in drb.select(QUERIES, language="en")], [2])
        self.assertEqual([q["id"] for q in drb.select(QUERIES, ids="1")], [1])
        with self.assertRaises(ValueError):
            drb.select(QUERIES, ids="3")

    def test_export_withholds_incomplete_runs(self):
        observed = {1: {"article": "report https://a.example"}}
        with self.assertRaises(ValueError):
            drb.rows(QUERIES, observed)
        self.assertEqual(drb.rows(QUERIES, observed, allow_partial=True),
                         [{"id": 1, "prompt": "中文问题", "article": "report https://a.example"}])

    def test_failed_task_is_exported_with_empty_article(self):
        observed = {1: {"article": ""}, 2: {"article": "x"}}
        self.assertEqual([r["article"] for r in drb.rows(QUERIES, observed)], ["", "x"])


if __name__ == "__main__":
    unittest.main()
