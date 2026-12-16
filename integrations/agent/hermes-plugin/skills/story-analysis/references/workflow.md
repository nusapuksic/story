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

## Read-only analysis and review tools

The Hermes MCP package can list, show, and compare analysis candidates; list author context and
history; and list or show review records. These tools inspect existing state. They do not create
tasks, submit candidates, update author context, select candidates, or record review decisions.

When a user asks for one of those state changes, describe the available CLI route only if Story
provides the command, and proceed only after the user explicitly authorizes that change. Never
imply that selecting or reviewing a candidate has occurred through these read-only tools.

## Suggested response shape

For a manuscript-facing answer, use this compact distinction when applicable:

1. **Manuscript evidence:** the supported observation with typed citations.
2. **Author context:** any relevant declared intent, separately labeled.
3. **Current analysis or review:** returned candidate and review status with provenance.
4. **Limits or next step:** missing scope, stale state, truncation, or a CLI action the user may authorize.
