# Evidence and task workflow

## Evidence checklist

Before answering a manuscript question, inspect Story's retrieval metadata.

| Field or condition | Required response |
| --- | --- |
| `truncated`, size limit, or next cursor | State the limitation; request another page or a narrower scope when useful. |
| stale source, context, or selection signature | Treat evidence as historical; synchronize or retrieve current state before a current claim. |
| `missing_analysis` or prerequisites | Say which analysis is absent; offer or request a scoped plan. Do not treat absence as a negative fact. |
| author-context result | Label it as author intent/context, not manuscript support. |
| unsynchronized Markdown | Explain that source-derived evidence may be out of date and offer synchronization. |
| no results | Describe what was searched, not that the narrative fact is false. |

Use only returned typed revision references in citations. When evidence supports multiple
interpretations, give the supported alternatives and uncertainty rather than producing a single
unsupported conclusion.

## External task loop

The supported goals are `scene-analysis`, `chapter-summary`, `book-summary`,
`character-map`, `role-analysis`, and `semantic-review`. Lower-level layers remain available
where Story exposes them. A goal plan reports requested outputs, reuse candidates, missing or
stale prerequisites, source scope, and the task kinds it would create.

1. Plan with a goal/layer and explicit chapter or whole-book scope.
2. If the plan reports scope expansion, show the affected scope and reason. Start only after the
   user accepts the expansion.
3. Start the plan, save the run ID, and call `next` for its outstanding task.
4. Build a candidate solely from that task's bounded evidence and contract. Retain task IDs,
   input signatures, and evidence references exactly as provided.
5. Submit through Story. On validation feedback, revise the candidate; on freshness conflict,
   retrieve current state and obtain a fresh task.
6. Check status after every submission. It tells you whether the run needs another submission,
   source synchronization, author resolution, candidate selection, cancellation, or is complete.

Do not create autonomous background work, concurrent task leases, synthetic task IDs, or a
general execution graph. Cancellation preserves history. A paused/interrupted run is resumed by
its ID after rechecking status and signatures.

## Candidate and author decisions

- A retry with the identical submission is idempotent; do not manufacture a duplicate.
- An intentional new interpretation is an alternative candidate. Compare it with the existing
  one before asking the author to select it.
- `selection_required` means dependent work cannot use an implicit winner. Ask for an explicit
  selection or leave the alternatives available.
- Author acceptance, rejection, and editorial decisions are separate review actions. Never
  mark a candidate accepted because it is structurally valid, selected, or agent-reviewed.

## Suggested response shape

For a manuscript-facing answer, use this compact distinction when applicable:

1. **Manuscript evidence:** the supported observation with typed citations.
2. **Author context:** any relevant declared intent, separately labeled.
3. **Current analysis:** selected/current candidate status and material uncertainty.
4. **Limits or next step:** missing scope, stale state, truncation, or a useful scoped task.

