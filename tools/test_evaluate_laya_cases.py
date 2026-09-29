import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from evaluate_laya_cases import evaluate, predict, request_for


def answer(labels, selected, confidence):
    remainder = (1 - confidence) / (len(labels) - 1)
    probabilities = {label: (confidence if label == selected else remainder) for label in labels}
    return {"type": "choice", "choice": selected, "confidence": confidence,
            "probabilities": probabilities}


class EvaluateLayaCasesTests(unittest.TestCase):
    def test_direct_support_requires_accurate_claim(self):
        case = {"kind": "support"}
        response = {"model": "laya:en", "answers": {
            "support": answer(("supported", "unsupported", "uncertain"), "supported", .98),
            "overstatement": answer(("accurate", "overstated", "uncertain"), "overstated", .97),
        }}
        self.assertEqual(predict(case, response), "unsupported")

    def test_low_confidence_merge_abstains(self):
        case = {"kind": "identity"}
        response = {"model": "laya:en", "answers": {
            "identity_0": answer(("same", "different", "uncertain"), "same", .94),
        }}
        self.assertEqual(predict(case, response), "uncertain")

    def test_truncation_abstains(self):
        self.assertEqual(predict({"kind": "boundary"}, {"state_truncated": True}), "uncertain")

    def test_request_keeps_source_ids_and_fixed_labels(self):
        case = {"id": "x", "kind": "support", "paragraphs": {"p-a": "A letter remains sealed."},
                "claim": "The letter remains sealed.", "expected": "supported"}
        request = request_for(case, "laya:en")
        self.assertIn("p-a", request["state"])
        self.assertEqual(set(request["questions"]), {"support", "overstatement"})

    def test_offline_command_writes_assessment_without_network(self):
        case = {"id": "x", "kind": "identity", "names": ["Mara", "Dr. Vale"], "paragraphs": {"p-a": "Mara is Dr. Vale."},
                "question": "Are they the same?", "expected": "same"}
        captured = {"model": "laya:en", "responses": {"x": {"model": "laya:en", "answers": {
            "identity_0": answer(("same", "different", "uncertain"), "same", .99)}}}}
        self.assertEqual(evaluate([case], captured, {"predictions": {"x": "same"}})["cases"][0]["candidate"], "same")
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "fixtures.json").write_text(json.dumps({"cases": [case]}))
            (root / "responses.json").write_text(json.dumps(captured))
            (root / "baseline.json").write_text(json.dumps({"predictions": {"x": "same"}}))
            script = Path(__file__).with_name("evaluate_laya_cases.py")
            result = subprocess.run([sys.executable, str(script), "--fixtures", str(root / "fixtures.json"),
                                     "--responses", str(root / "responses.json"), "--baseline", str(root / "baseline.json"),
                                     "--output", str(root / "assessments.json")], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(json.loads((root / "assessments.json").read_text())["cases"][0]["candidate"], "same")


if __name__ == "__main__":
    unittest.main()
