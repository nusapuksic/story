import json
import tempfile
import unittest
from pathlib import Path

from compare_compile_runs import check_assessments, completed_summary, server_decision_timing


class CompareCompileRunsTests(unittest.TestCase):
    def test_completed_summary_rejects_incomplete_run(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "summary.json"
            path.write_text(json.dumps({"status": "failed", "wall_clock_duration_ms": 1, "total_provider_calls": 1}))
            with self.assertRaisesRegex(ValueError, "completed"):
                completed_summary(path)

    def test_labeled_gate_finds_false_positive_and_role_regression(self):
        data = {"cases": [
            {"id": "identity-1", "kind": "identity", "expected": "different", "baseline": "different", "candidate": "same"},
            {"id": "role-1", "kind": "role", "expected": "principal", "baseline": "principal", "candidate": "supporting"},
        ]}
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "assessment.json"
            path.write_text(json.dumps(data))
            failures = check_assessments(path)
            self.assertEqual(len(failures), 2)

    def test_labeled_gate_accepts_uncertain_negative(self):
        data = {"cases": [
            {"id": "support-1", "kind": "support", "expected": "unsupported", "baseline": "uncertain", "candidate": "uncertain"},
            {"id": "role-1", "kind": "role", "expected": "principal", "baseline": "supporting", "candidate": "principal"},
        ], "review": {"total": 2, "baseline": 1, "candidate": 1}}
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "assessment.json"
            path.write_text(json.dumps(data))
            self.assertEqual(check_assessments(path), [])

    def test_labeled_gate_rejects_missing_gold_cases(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fixture = root / "fixture.json"
            assessed = root / "assessed.json"
            fixture.write_text(json.dumps({"cases": [
                {"id": "a", "kind": "identity", "expected": "different"},
                {"id": "b", "kind": "support", "expected": "unsupported"},
            ]}))
            assessed.write_text(json.dumps({"cases": [
                {"id": "a", "kind": "identity", "expected": "different", "baseline": "different", "candidate": "different"},
            ]}))
            with self.assertRaisesRegex(ValueError, "exactly match"):
                check_assessments(assessed, fixture)

    def test_ollaya_timing_reads_response_audits(self):
        with tempfile.TemporaryDirectory() as directory:
            raw = Path(directory) / "raw-responses"
            raw.mkdir()
            (raw / "one.decision.json").write_text(json.dumps({"response": {
                "total_duration": 8_000_000,
                "load_duration": 2_000_000,
                "eval_duration": 5_000_000,
            }}))
            timing = server_decision_timing(Path(directory) / "summary.json")
            self.assertEqual(timing["server_load_ms"], 2)
            self.assertEqual(timing["server_queue_and_other_ms"], 1)


if __name__ == "__main__":
    unittest.main()
