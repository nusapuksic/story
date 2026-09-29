#!/usr/bin/env python3
"""Evaluate labeled Laya cases from captured /api/decide responses.

No network is used unless --capture-url is explicitly supplied. This probes
the decision checkpoint directly; compiler integration remains covered by Go
tests and full manuscript benchmarks.
"""

import argparse
import json
import math
import sys
import urllib.error
import urllib.request
from pathlib import Path


THRESHOLDS = {"typo": 0.95, "identity": 0.95, "boundary": 0.85,
              "support": 0.95, "role": 0.85, "consistency": 0.95}
LABELS = {
    "typo": ("typo", "variant", "uncertain"),
    "identity": ("same", "different", "uncertain"),
    "boundary": ("break", "continue"),
    "support": ("supported", "unsupported", "uncertain"),
    "overstatement": ("accurate", "overstated", "uncertain"),
    "role": ("principal", "major_supporting", "supporting", "minor", "uncertain"),
    "consistency": ("consistent", "inconsistent", "uncertain"),
}
FUNCTION_LABELS = ("protagonist", "antagonist", "deuteragonist", "ally", "mentor", "foil", "other", "uncertain")


def read_json(path):
    with Path(path).open(encoding="utf-8") as stream:
        return json.load(stream)


def write_json(path, value):
    Path(path).write_text(json.dumps(value, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def load_cases(path):
    cases = read_json(path).get("cases")
    if not isinstance(cases, list) or not cases:
        raise ValueError("fixture must contain nonempty cases")
    seen = set()
    for case in cases:
        case_id, kind = case.get("id"), case.get("kind")
        if not isinstance(case_id, str) or not case_id or case_id in seen:
            raise ValueError(f"missing or duplicate fixture ID {case_id!r}")
        if kind not in THRESHOLDS or case.get("expected") not in LABELS[kind]:
            raise ValueError(f"{case_id}: invalid kind or expected label")
        seen.add(case_id)
    return cases


def request_for(case, model):
    kind = case["kind"]
    paragraphs = case.get("paragraphs")
    scenes = case.get("scenes")
    if kind == "support":
        if not isinstance(paragraphs, dict) or not paragraphs:
            raise ValueError(f"{case['id']}: support case needs cited paragraphs")
        evidence = "\n".join(f"{key}: {value}" for key, value in paragraphs.items())
        state = f"Assertion: {case['claim']}\nCited manuscript paragraphs:\n{evidence}"
        questions = {
            "support": {"type": "choice", "instructions": "Do the cited paragraphs support the exact factual assertion? Distinguish direct evidence, overstatement, and unsupported invention.",
                        "criteria": {"supported": "The assertion is explicitly or clearly supported by cited text", "unsupported": "The assertion contradicts or is absent from cited text", "uncertain": "The cited text is insufficient to decide"}},
            "overstatement": {"type": "choice", "instructions": "Does the assertion say more than its cited evidence warrants?",
                              "criteria": {"accurate": "Wording stays within evidence", "overstated": "Wording adds unsupported certainty or details", "uncertain": "Cannot tell"}},
        }
    elif kind == "boundary":
        if not isinstance(paragraphs, dict) or len(paragraphs) != 2:
            raise ValueError(f"{case['id']}: boundary case needs exactly two adjacent paragraphs")
        ids = list(paragraphs)
        state = "Adjacent manuscript paragraphs, in source order:\n" + "".join(
            f"{key}: {value}\n" for key, value in paragraphs.items())
        questions = {ids[0]: {"type": "choice", "instructions": f"Is there a scene boundary after {ids[0]} and before {ids[1]}? Judge a change of narrative time, place, viewpoint, or dramatic action; ordinary paragraph continuation stays together.",
                              "criteria": {"break": "A new scene begins at the second paragraph", "continue": "Both paragraphs belong to the same scene"}}}
    elif kind in {"typo", "identity"}:
        names = case.get("names")
        if not isinstance(names, list) or len(names) != 2 or not all(isinstance(name, str) and name for name in names):
            raise ValueError(f"{case['id']}: pair case needs two names")
        if kind == "typo":
            state = [{"pair": 0, "a": names[0], "b": names[1], "a_scenes": ["sc-a"], "b_scenes": ["sc-b"]}]
            questions = {
                "same_0": {"type": "choice", "instructions": "Do names in pair 0 refer to the same character?",
                           "criteria": {"same": "same referent", "different": "different referents", "uncertain": "insufficient evidence"}},
                "typo_0": {"type": "choice", "instructions": "Is one spelling in pair 0 likely a typo of the other?",
                           "criteria": {"typo": "likely typographic error", "variant": "legitimate variant", "uncertain": "insufficient evidence"}},
            }
        else:
            context = list(paragraphs.values()) if isinstance(paragraphs, dict) else []
            state = [{"pair": 0, "a": names[0], "a_aliases": [], "a_scenes": ["sc-a"], "a_context": context[0] if context else "",
                      "b": names[1], "b_aliases": [], "b_scenes": ["sc-b"], "b_context": context[-1] if context else ""}]
            questions = {
                "identity_0": {"type": "choice", "instructions": "Are the two named characters in pair 0 one story identity?",
                               "criteria": {"same": "same person or character", "different": "different people or characters", "uncertain": "evidence insufficient"}},
                "typo_0": {"type": "choice", "instructions": "Does pair 0 include a misspelled name?",
                           "criteria": {"typo": "one spelling is a likely typo", "variant": "legitimate names or aliases", "uncertain": "evidence insufficient"}},
            }
    elif kind == "role":
        if not isinstance(scenes, dict) or not scenes:
            raise ValueError(f"{case['id']}: role case needs scene evidence")
        pov_scenes = set(case.get("pov_scenes", []))
        signals = [{"id": scene_id, "pov": scene_id in pov_scenes, "participant": True, "summary": summary[:160]}
                   for scene_id, summary in scenes.items()]
        state = {"character": case["character"], "aliases": [], "linked_scene_count": len(scenes),
                 "book_scene_count": case.get("book_scene_count", len(scenes)), "pov_scene_count": len(pov_scenes),
                 "participant_scene_count": len(scenes), "sample_scenes": signals[:3]}
        questions = {
            "prominence": {"type": "choice", "instructions": "Classify this character's importance to the whole book, using narrative agency and change as well as participation.",
                           "criteria": {"principal": "central to the book's main action or arc", "major_supporting": "substantial recurring support with agency", "supporting": "meaningful but secondary contribution", "minor": "small or incidental appearance", "uncertain": "insufficient evidence"}},
            "function": {"type": "choice", "instructions": "Choose the character's dominant narrative function from the supplied evidence.",
                         "criteria": {label: label for label in FUNCTION_LABELS}},
        }
    else:
        raise ValueError(f"{case['id']}: unsupported kind {kind}")
    return {"model": model, "state": state, "questions": questions, "keep_alive": "10m"}


def probability(response, question, label, valid_labels):
    answers = response.get("answers")
    answer = answers.get(question) if isinstance(answers, dict) else None
    if not isinstance(answer, dict) or answer.get("type") != "choice":
        raise ValueError(f"missing choice answer {question}")
    probabilities = answer.get("probabilities")
    if not isinstance(probabilities, dict) or set(probabilities) != set(valid_labels):
        raise ValueError(f"invalid probability labels for {question}")
    for value in probabilities.values():
        if not isinstance(value, (int, float)) or isinstance(value, bool) or not math.isfinite(value) or not 0 <= value <= 1:
            raise ValueError(f"invalid probability in {question}")
    if answer.get("choice") not in valid_labels:
        raise ValueError(f"invalid choice in {question}")
    return probabilities[label]


def selected_probability(response, question, label, valid_labels):
    value = probability(response, question, label, valid_labels)
    return value if response["answers"][question]["choice"] == label else 0


def predict(case, response):
    kind = case["kind"]
    if response.get("state_truncated"):
        return "uncertain"
    if not isinstance(response.get("model"), str) or not response["model"]:
        raise ValueError("response omits answering model")
    threshold = THRESHOLDS[kind]
    if kind == "support":
        supported = probability(response, "support", "supported", LABELS["support"])
        unsupported = probability(response, "support", "unsupported", LABELS["support"])
        accurate = probability(response, "overstatement", "accurate", LABELS["overstatement"])
        overstated = probability(response, "overstatement", "overstated", LABELS["overstatement"])
        if unsupported >= threshold or overstated >= threshold:
            return "unsupported"
        return "supported" if supported >= threshold and accurate >= threshold else "uncertain"
    if kind == "typo":
        same = selected_probability(response, "same_0", "same", LABELS["identity"])
        typo = selected_probability(response, "typo_0", "typo", LABELS["typo"])
        if same >= threshold and typo >= threshold:
            return "typo"
        variant = selected_probability(response, "typo_0", "variant", LABELS["typo"])
        different = selected_probability(response, "same_0", "different", LABELS["identity"])
        return "variant" if variant >= threshold or different >= threshold else "uncertain"
    question = "prominence" if kind == "role" else "identity_0" if kind == "identity" else next(iter(case["paragraphs"]))
    positive, negative = LABELS[kind][:2]
    if selected_probability(response, question, positive, LABELS[kind]) >= threshold:
        return positive
    if selected_probability(response, question, negative, LABELS[kind]) >= threshold:
        return negative
    if kind == "role":
        for label in LABELS[kind][2:-1]:
            if selected_probability(response, question, label, LABELS[kind]) >= threshold:
                return label
    return "uncertain"


def capture(url, requests, timeout):
    responses = {}
    for case_id, request in requests.items():
        wire = urllib.request.Request(url.rstrip("/") + "/api/decide",
                                      data=json.dumps(request).encode("utf-8"),
                                      headers={"Content-Type": "application/json"}, method="POST")
        with urllib.request.urlopen(wire, timeout=timeout) as stream:
            responses[case_id] = json.load(stream)
    return {"model": next(iter(requests.values()))["model"], "responses": responses}


def evaluate(cases, captured, baseline):
    responses = captured.get("responses")
    predictions = baseline.get("predictions")
    if not isinstance(responses, dict) or not isinstance(predictions, dict):
        raise ValueError("capture requires responses and baseline requires predictions maps")
    expected_ids = {case["id"] for case in cases}
    if set(responses) != expected_ids or set(predictions) != expected_ids:
        raise ValueError("capture and baseline IDs must exactly match fixture IDs")
    assessed = []
    for case in cases:
        case_id = case["id"]
        before = predictions[case_id]
        if before not in LABELS[case["kind"]]:
            raise ValueError(f"{case_id}: invalid baseline label {before!r}")
        after = predict(case, responses[case_id])
        assessed.append({"id": case_id, "kind": case["kind"], "expected": case["expected"],
                         "baseline": before, "candidate": after})
    return {"model": captured.get("model"), "cases": assessed}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--fixtures", default="benchmarks/laya_cases.json")
    parser.add_argument("--model", default="laya:en")
    parser.add_argument("--emit-requests", help="write inspectable request JSON and exit")
    source = parser.add_mutually_exclusive_group()
    source.add_argument("--responses", help="previously captured response JSON")
    source.add_argument("--capture-url", help="explicitly call this Ollaya server after benchmarks finish")
    parser.add_argument("--capture-output", help="save responses when --capture-url is used")
    parser.add_argument("--baseline", help="JSON map of baseline predictions by fixture ID")
    parser.add_argument("--output", help="write assessments for compare_compile_runs.py")
    parser.add_argument("--timeout", type=int, default=60)
    args = parser.parse_args()
    try:
        cases = load_cases(args.fixtures)
        requests = {case["id"]: request_for(case, args.model) for case in cases}
        if args.emit_requests:
            write_json(args.emit_requests, {"model": args.model, "requests": requests})
            return 0
        if args.responses:
            captured = read_json(args.responses)
        elif args.capture_url:
            if not args.capture_output:
                raise ValueError("--capture-url requires --capture-output")
            captured = capture(args.capture_url, requests, args.timeout)
            write_json(args.capture_output, captured)
        else:
            raise ValueError("provide --responses or --capture-url, or use --emit-requests")
        if not args.baseline or not args.output:
            raise ValueError("assessment requires --baseline and --output")
        assessed = evaluate(cases, captured, read_json(args.baseline))
        write_json(args.output, assessed)
        print(f"evaluated {len(cases)} cases; wrote {args.output}")
        return 0
    except (OSError, ValueError, KeyError, TypeError, urllib.error.URLError, json.JSONDecodeError) as error:
        print(f"error: {error}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
