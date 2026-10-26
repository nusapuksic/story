# Ask question triage plan

## Problem and outcome

Before triage, `story ask` sent every question to the discussion model. The packet was
bounded by paragraph count, not by total prompt size. A recorded run sent 4,076
prompt tokens to a server that appears to have a 4,096-token context window; the
answer stopped after 20 tokens with `finish_reason: length`. Simple yes/no and
fixed-category questions also pay for a general text-generation call.

The goal is to classify the question with brief book context in Ollaya first. A confident,
supported bounded question gets a second Ollaya call with a compact manuscript
packet. Open-ended, ambiguous, and unsupported bounded questions use the
discussion model with a packet that reserves room for its answer. The public
answer remains prose plus genuine uncertainties, without source-ID lists.

## Routing contract

1. Create one query run ID and audit record before any model call. Send Ollaya a
   state containing the question, mode, optional chapter scope, and one brief
   capped compiled book summary, or the matching chapter summary when
   `--chapter` is set, if available. Without a compiled summary, send the
   question and identify the book domain only. Do
   not send a paragraph evidence packet in this triage call; it only selects
   the answer route. Use a versioned `choice` question with `bounded`,
   `open_ended`, and `uncertain` labels.
2. Route to the bounded path only when Ollaya chooses `bounded`, its validated
   bounded probability and confidence both clear conservative thresholds, and
   the decision state was not truncated. Start with 0.85 for each threshold;
   keep the values in named constants and calibrate them against an evaluation
   set before changing them. All other results take the discussion path.
3. An unavailable, invalid, or truncated triage response falls back to the
   discussion path and is recorded as a routing failure. Existing projects
   without usable `[decision]` retain their current discussion behavior.
4. Retain the existing deterministic query-intent classifier for *retrieval
   scope*. Ollaya triage answers a different question: whether a bounded
   decision can answer the user. `--mode`, `--chapter`, `--include-generated`,
   and `--max-evidence` still constrain retrieval on either route.

## Bounded answer path

- Support yes/no propositions and fixed-label classifications whose options
  can be constructed from the question or validated compiled candidates. Do
  not ask Ollaya to invent arbitrary answer labels or persistent identifiers.
  If a question cannot be converted into a well-formed bounded task, use the
  discussion path.
- Retrieve and pack only the relevant trusted records and source paragraphs.
  Apply the same chapter and generated/stale-context rules as current `ask`.
  Enforce a total decision-state budget rather than only a paragraph count.
- Send a separate Ollaya `choice` call with explicit options, including
  `unknown`/`insufficient_evidence`. For yes/no, absence of support is unknown,
  never no. For classification, candidate IDs and labels come from code-owned
  records; validate the selected candidate against that supplied set.
- Accept a substantive choice only when the response is valid, untruncated,
  and its selected-label probability and confidence meet the answer threshold.
  Otherwise return an explicit uncertain answer or use the discussion path
  when the task is actually open-ended. A truncated evidence state must never
  produce a definitive answer.
- Render the validated choice deterministically into `answer` and
  `uncertainties`. Do not put probabilities, evidence, or record IDs into the
  user-facing answer. Keep decision details in run artifacts.

## Discussion path and context limit

- Refactor retrieval/packet construction so both answer paths reuse the
  existing summary, scene, entity, role, digest, status, and fallback logic.
  Load the discussion provider only when this path or a condensation call
  actually needs it.
- Add an ask-specific total prompt budget covering the system prompt, question,
  every context section, and a reserved output allowance. Do not reuse
  `[compile].target_context_tokens`, which controls a different pipeline.
  Expose the discussion context window in project configuration, defaulting
  conservatively for existing 4K servers; document that token estimates are
  approximate across providers. Prune redundant context in a fixed priority
  order while retaining the records most relevant to the question. If required
  evidence cannot fit, return an actionable insufficient-context error.
- Inspect `GenerationResponse.FinishReason` before accepting even syntactically
  valid JSON. On `length`, retry a bounded number of times with a smaller
  packet, using reported prompt/output tokens to guide reduction. Reject a
  second truncated response and record the failure. Apply the same rule to
  condensation calls, whose current chunks are also paragraph-count based.

## Code and contract changes

| Area | Planned change |
| --- | --- |
| `internal/query` | Separate question triage, shared retrieval/packet planning, bounded task construction, decision answer mapping, and discussion execution. Inject a `decision.Decider` so routing can be tested without a server. |
| `cmd/story/ask.go` | Construct the optional decision client from `[decision]`, defer discussion-provider loading, and pass both dependencies to the query service. Keep human and `--json` answer shapes unchanged. |
| `cmd/story/ask_run.go` | Audit triage and bounded decision calls alongside text-model calls under one run ID and ordered call sequence. Record stage, route, model, probabilities, confidence, truncation, fallback reason, and timing. Keep the final answer model distinct from the triage model. |
| `internal/config` and project defaults | Add an ask-specific discussion context-window setting and output reserve, with a safe legacy default and validation. No canonical manuscript or index migration. |
| `internal/query` decision templates | Version the triage and bounded-answer questions in code, matching existing compiler decision-template conventions; retain the existing answer/uncertainty schema for discussion responses. |
| `docs/cli-spec.md`, README, CLI help | Replace the discussion-only ask workflow with the two routes and document fallback, budgeting, and run audits. |

## Delivery sequence

1. Add the routing interface and summary-aware triage with fake-decider tests.
   Keep all answers on the discussion path until routing audits are correct.
2. Add bounded task construction, compact evidence selection, decision-call
   validation, deterministic rendering, and route-specific tests.
3. Add total prompt budgeting and `finish_reason: length` recovery to the
   discussion and condensation paths. This is required before enabling auto
   routing, because open-ended questions otherwise retain the observed bug.
4. Enable automatic routing, update the CLI/spec/docs, and run the full Go
   suite plus a 4K-context smoke test using the reported question and a small
   set of yes/no, fixed-category, open-ended, ambiguous, and chapter-scoped
   questions.

## Acceptance criteria

- Triage sends only a brief capped compiled summary, when available, and no
  paragraph evidence packet; a confident bounded question receives a
  separate, budgeted Ollaya evidence call and no discussion call on success.
- Open-ended, low-confidence, invalid, unavailable, or truncated triage uses
  the discussion path. A malformed bounded task also falls back safely.
- `unknown` and low-confidence evidence never become an asserted `no` or an
  invented classification. The answer always preserves meaningful uncertainty.
- A `length` finish never yields a successful ask, even if its JSON parses.
  Retried discussion prompts leave configured output headroom.
- Existing `--json` fields and human output stay compatible; run artifacts
  identify each call and the chosen route. Query runs write no canonical story
  facts or persistent IDs.
- Tests cover chapter/status restrictions, stale entity context, ending
  retrieval, unavailable Ollaya, provider errors, all probability gates,
  truncated state, packet limits, and run-log failure status.

## Spec guard and assumptions

This changes the `docs/cli-spec.md` section 12.7 rule that every ask calls the
discussion model; that rule must be revised as part of implementation. It does
not change deterministic import, code-owned IDs, rebuildable SQLite state, or
the rule that model output is untrusted. Ollaya choices and source references
are validated before use, and ask results remain ephemeral query outputs. The
existing `--include-generated` and reviewed/stale context policies apply to
both routes.

Assumptions for implementation: triage is best-effort for older projects;
`bounded` initially means yes/no or code-supplied finite labels; thresholds
start conservative and are revisited using real query examples. The exact
default context budget and pruning order should be fixed from a representative
4K run before code is enabled, because provider tokenizers differ.
