# Evidence and review workflow

## Evidence checklist

Before answering a manuscript question, inspect Story's retrieval metadata.

| Field or condition | Required response |
| --- | --- |
| `truncated`, size limit, or next cursor | State the limitation; request another page or a narrower scope when useful. |
| stale source, context, or selection signature | Treat evidence as historical; retrieve current state before making a current claim. |
| `missing_analysis` or prerequisites | Say which analysis is absent. Do not treat absence as a negative fact. |
| author-context result | Label it as author intent/context, not manuscript support. |
| unsynchronized Markdown | Explain that source-derived evidence may be out of date. |
| no results | Describe what was searched, not that the narrative fact is false. |

Use only returned typed revision references in citations. When evidence supports multiple
interpretations, give the supported alternatives and uncertainty rather than producing a single
unsupported conclusion.

## Full-manuscript analysis

The supported goals are `scene-analysis`, `chapter-summary`, `book-summary`, `character-map`, `role-analysis`, and `semantic-review`. Call `story_compile_plan` with `goals` or `all_goals: true`. Omit `chapter_id` for whole-manuscript scope. A `book-summary` depends on chapter summaries across the manuscript. If a chapter request reports `required_scope_expansion`, explain the broader chapter set and obtain approval before replanning with `expand_scope: true`.

After the author approves the exact plan, call `story_compile_start` with the same `goals`, `all_goals`, `chapter_id`, `expand_scope`, `force`, and `author_context` arguments plus its exact `preview_token`. Save `run_id`. Story issues one task at a time. Read the issued contract, then follow every `story_tasks_read` cursor until evidence is complete. Analyze only that bounded evidence and use exact paragraph, paragraph revision, and source revision references.

Submit one JSON result matching the task’s `response_schema`. On a validation error, correct the result using the contract. Reuse an idempotency key only for a retry with identical submission bytes. Continue with `story_tasks_next` until `story_tasks_status` reports completion or a blocked state. Status returns counts and up to 32 task summaries per page; follow `next_cursor` to inspect the rest, restarting without a cursor if the run changes. Resume by the saved run ID and recheck status.

Analysis submissions create candidates. They do not update author context, select candidates, or record review decisions; those remain separate author-controlled actions. Hermes marks this MCP server untrusted and asks for user approval for each tool call.

## Suggested response shape

For a manuscript-facing answer, use this compact distinction when applicable:

1. **Manuscript evidence:** the supported observation with typed citations.
2. **Author context:** any relevant declared intent, separately labeled.
3. **Current analysis or review:** returned candidate and review status with provenance.
4. **Limits or next step:** missing scope, stale state, truncation, or a CLI action the user may authorize.
