#!/usr/bin/env python3
"""Compare completed Story compile runs and optional labeled decision results.

This reads run artifacts only. Invoke the baseline and candidate binaries on
separate copies of the same canonical project before running this script.
"""

import argparse
import json
import sys
from pathlib import Path


METRICS = (
    ("wall_clock_duration_ms", "wall time (ms)"),
    ("total_provider_calls", "text LLM calls"),
    ("total_provider_call_duration_ms", "text LLM call time (ms)"),
    ("total_decision_calls", "decision calls"),
    ("total_decision_questions", "decision questions"),
    ("total_decision_call_duration_ms", "decision call time (ms)"),
    ("decision_truncated_responses", "truncated decisions"),
)


def read_json(path):
    with Path(path).open(encoding="utf-8") as stream:
        return json.load(stream)


def completed_summary(path):
    data = read_json(path)
    if data.get("status") != "completed":
        raise ValueError(f"{path}: run status must be completed")
    for key in ("wall_clock_duration_ms", "total_provider_calls"):
        if not isinstance(data.get(key), int) or data[key] < 0:
            raise ValueError(f"{path}: missing or invalid {key}")
    return data


def metric(data, key):
    value = data.get(key, 0)
    if not isinstance(value, int) or value < 0:
        raise ValueError(f"invalid {key}: {value!r}")
    return value


def server_decision_timing(summary_path):
    """Sum Ollaya nanosecond timings in archived decision response audits."""
    raw = Path(summary_path).parent / "raw-responses"
    total_ns = load_ns = eval_ns = count = 0
    if not raw.is_dir():
        return None
    for path in raw.glob("*.decision.json"):
        response = read_json(path).get("response", {})
        if not isinstance(response, dict):
            continue
        values = [response.get(key) for key in ("total_duration", "load_duration", "eval_duration")]
        if any(not isinstance(value, int) or value < 0 for value in values):
            continue
        total_ns += values[0]
        load_ns += values[1]
        eval_ns += values[2]
        count += 1
    if not count:
        return None
    return {"server_total_ms": round(total_ns / 1_000_000),
            "server_load_ms": round(load_ns / 1_000_000),
            "server_queue_and_other_ms": round(max(0, total_ns - load_ns - eval_ns) / 1_000_000),
            "audited_decisions": count}


def check_assessments(path, fixtures_path=None):
    data = read_json(path)
    cases = data.get("cases")
    if not isinstance(cases, list) or not cases:
        raise ValueError("assessments require a nonempty cases array")
    if fixtures_path is not None:
        fixtures = read_json(fixtures_path).get("cases")
        if not isinstance(fixtures, list) or not fixtures:
            raise ValueError("quality fixture is empty")
        expected = {case["id"]: (case["kind"], case["expected"]) for case in fixtures}
        actual = {case.get("id"): (case.get("kind"), case.get("expected")) for case in cases}
        if len(actual) != len(cases) or actual != expected:
            raise ValueError("assessment IDs, kinds, and gold labels must exactly match the quality fixture")
    seen = set()
    role_before = role_after = role_total = 0
    failures = []
    for case in cases:
        case_id = case.get("id")
        kind = case.get("kind")
        expected = case.get("expected")
        before = case.get("baseline")
        after = case.get("candidate")
        if not isinstance(case_id, str) or not case_id or case_id in seen:
            raise ValueError(f"missing or duplicate case ID: {case_id!r}")
        seen.add(case_id)
        if kind not in {"typo", "identity", "role", "boundary", "support"}:
            raise ValueError(f"{case_id}: unknown kind {kind!r}")
        if any(not isinstance(value, str) or not value for value in (expected, before, after)):
            raise ValueError(f"{case_id}: expected, baseline, and candidate must be filled in")
        if kind == "role":
            role_total += 1
            role_before += before == expected
            role_after += after == expected
        elif kind in {"typo", "identity", "support"}:
            # A positive candidate call must never be made against a negative gold label.
            positive = {"typo": "typo", "identity": "same", "support": "supported"}[kind]
            if expected != positive and after == positive:
                failures.append(f"{case_id}: false-positive {kind} decision")
    if role_total and role_after < role_before:
        failures.append(f"role accuracy regressed: {role_after}/{role_total} vs {role_before}/{role_total}")
    print(f"labeled cases: {len(cases)}; role accuracy: baseline {role_before}/{role_total}, candidate {role_after}/{role_total}")
    review = data.get("review")
    if review is not None:
        total = review.get("total")
        before = review.get("baseline")
        after = review.get("candidate")
        if not isinstance(total, int) or total <= 0 or any(
            not isinstance(count, int) or count < 0 or count > total for count in (before, after)
        ):
            raise ValueError("review requires positive total and baseline/candidate counts from 0 to total")
        print(f"review rate: baseline {before / total:.1%}, candidate {after / total:.1%} ({total} cards)")
    return failures


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", help="baseline .story/runs/<id>/summary.json")
    parser.add_argument("candidate", help="candidate .story/runs/<id>/summary.json")
    parser.add_argument("--assessments", help="JSON with labeled baseline/candidate outcomes")
    parser.add_argument("--fixtures", default=str(Path(__file__).resolve().parent.parent / "benchmarks" / "laya_cases.json"),
                        help="gold fixture required when --assessments is supplied")
    parser.add_argument("--require-improvement", action="store_true", help="fail unless candidate full compile is faster")
    args = parser.parse_args()
    try:
        baseline = completed_summary(args.baseline)
        candidate = completed_summary(args.candidate)
        print(f"{'metric':<32} {'baseline':>12} {'candidate':>12} {'change':>12}")
        for key, label in METRICS:
            before, after = metric(baseline, key), metric(candidate, key)
            print(f"{label:<32} {before:>12} {after:>12} {after - before:>+12}")
        before_timing = server_decision_timing(args.baseline)
        after_timing = server_decision_timing(args.candidate)
        if before_timing or after_timing:
            for key, label in (("server_load_ms", "Ollaya load time (ms)"),
                               ("server_queue_and_other_ms", "Ollaya queue/other time (ms)")):
                before = (before_timing or {}).get(key, 0)
                after = (after_timing or {}).get(key, 0)
                print(f"{label:<32} {before:>12} {after:>12} {after - before:>+12}")
        failures = []
        if args.require_improvement and candidate["wall_clock_duration_ms"] >= baseline["wall_clock_duration_ms"]:
            failures.append("candidate wall time did not improve")
        if args.assessments:
            failures.extend(check_assessments(args.assessments, args.fixtures))
        for failure in failures:
            print(f"FAIL: {failure}", file=sys.stderr)
        return 1 if failures else 0
    except (OSError, ValueError, json.JSONDecodeError) as error:
        print(f"error: {error}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
