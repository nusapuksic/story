# Laya compile benchmark

Historical v0.1 tooling: the v0.2 Story executable no longer contains the
provider/Ollaya compile runtime. These fixtures and scripts remain available for
archived-run inspection and explicit standalone comparisons; they are not part
of the v0.2 host-agent workflow.

Use two copies of the same canonical manuscript, with the baseline binary on one and the candidate binary on the other. Run full `story compile --force` on each, then compare their `.story/runs/<run-id>/summary.json` files:

```bash
python tools/compare_compile_runs.py baseline/summary.json candidate/summary.json --require-improvement
```

The script reports full compile wall time, text LLM calls and time, decision calls and questions, decision time, and truncation count. Where raw Ollaya response audits are available, it also reports server load time and an estimate of queue plus other server overhead. Run summaries alone cannot establish answer quality. `laya_cases.json` supplies gold labels for typo, identity, role, boundary, and claim support cases.

Record baseline labels in a JSON file using the actual old pipeline or a reviewed baseline run:

```json
{"predictions": {"typo-positive": "typo", "typo-negative": "variant"}}
```

The `predictions` map must contain every case ID from `laya_cases.json`. First inspect the exact bounded requests the evaluator will send:

```bash
python tools/evaluate_laya_cases.py --emit-requests requests.json
```

After timing the full compile, capture responses from the local checkpoint and produce the assessment file. This is the only command below that calls Ollaya:

```bash
python tools/evaluate_laya_cases.py --capture-url http://127.0.0.1:11435 --model laya:en --capture-output captured.json --baseline baseline-predictions.json --output assessments.json
```

The captured file contains every raw response and can be reevaluated offline without another model call:

```bash
python tools/evaluate_laya_cases.py --responses captured.json --baseline baseline-predictions.json --output assessments.json
```

The evaluator applies the compile thresholds, including requiring both same-entity and typo judgments for a typo action and both claim support and accurate wording for verification. It probes the checkpoint with source-addressable synthetic states shaped like runtime requests; full compiler integration and end-to-end quality still need their Go tests and fixed-manuscript run. Add `"review": {"total": N, "baseline": N, "candidate": N}` to `assessments.json` using counts of cards marked for review in the fixed manuscript set, if available. Run:

```bash
python tools/compare_compile_runs.py baseline/summary.json candidate/summary.json --assessments assessments.json --require-improvement
```

The quality gate requires every fixture case and fails for any false-positive typo merge, identity merge, or support decision on a negative gold case, or if candidate role accuracy falls below baseline. A small synthetic fixture cannot establish general accuracy; expand the labeled set with representative manuscripts before release. Keep model versions, text LLM settings, project language, hardware, and source hashes alongside each comparison.
