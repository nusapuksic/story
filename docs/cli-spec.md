Story CLI Specification

Version: 0.2 phase 5C
Status: normative implementation contract
Implementation language: Go
Primary purpose: Maintain a durable, local manuscript workspace and expose bounded evidence and explicit host-agent tasks without running inference.

## v0.2 normative contract

This section supersedes the v0.1 material below. The remainder is retained
only as a historical design appendix for legacy-project migration; it does not
specify v0.2 commands, configuration, storage, or runtime behavior.

### Purpose and inference boundary

Story owns project storage, persistent identifiers, source reconciliation,
evidence retrieval, validation, recovery, and task state. A host agent owns
reasoning and its model access. Story does not select a model, read model
credentials, contact an inference endpoint (including localhost), start a
model server, or invoke host-model sampling.

The executable and its shared services contain no embedded inference engine,
provider transport, or Ollaya client. Historical analysis records and review
overlays are read through a provider-free compatibility package. Historical
provider/model/checkpoint fields remain data and cannot enable execution.

The foundation includes clean Markdown import, durable paragraph/source
history, explicit sync, v0.1 migration, recovery, backup, portable
export/verification/restore, bounded manuscript evidence, and sequential
host-agent task issuance, authorized author-context journals, revision-aware
evidence paging, scoped dependency planning, versioned task contracts, immutable
candidate publication, and explicit selection with exact review binding.

`story --project <absolute-path> mcp serve` exposes the local stdio preview
for `scene-analysis` on one chapter of an existing project. It offers project
inspection, bounded manuscript evidence, a preview token that binds task
creation to its inputs, and issued task reads, submission, and resumption by
run ID. Initialize and import with the CLI first. The
[Hermes walkthrough](../integrations/agent/hermes.md) covers setup and a
completed task with revision citations.

### Authority and layout

Markdown is authoritative for current prose. Story assigns durable paragraph
identities in root-level `story.sqlite`; canonical Markdown must not contain
`story:paragraph` comments or other generated identity markers. The durable
repository retains paragraph revisions, source bytes, and source occurrences.

`story.sqlite` is canonical and must travel with the project. Do not edit or
delete it manually. `.story/index.sqlite` is a derived search/projection cache
and may be rebuilt. Existing generated `model/` artifacts and review journals
retain their legacy authority until a later format version changes that rule.

An initialized project contains `story.toml`, `story.sqlite`,
`manuscript/toc.toml`, clean files under `manuscript/chapters/`, imported
sources where applicable, generated `model/` data, review data, and a
rebuildable `.story/index.sqlite` projection. All mutations serialize project
access. Opening or querying a project never silently reconciles Markdown.

### Initialization, import, synchronization, and recovery

`story init <directory> --title <title>` creates a provider-free project and
durable database. It does not read `env.toml` or create provider defaults.
`story doctor` checks project state without probing model services.
New projects do not create inference prompts. Opening a project, including a
legacy project for inspection, does not create or upgrade prompt files.
Existing prompts and inference provenance remain preserved project data.
`story config validate` applies the same version-aware policy as project opening:
v0.2 validates project identity and task limits, ignoring semantic errors in
historical inference settings. Malformed TOML and invalid task limits still fail.

`story project inspect` reports initialization, recovery, durable storage upgrade,
and projection rebuild requirements without changing project files. Use
`story project upgrade` to apply supported migrations to an existing durable
database under the project lock. Use `story index rebuild` to repair a missing
or outdated projection. Read commands never apply these repairs automatically.

`story import md <source>` imports a Markdown file or ordered directory,
preserving deterministic chapter order and recording clean canonical Markdown,
source bytes, paragraphs, revisions, and mappings durably. Replacement imports
are journaled. Run `story recover` before further mutation when an interruption
leaves a recovery journal.

After editing `manuscript/`, use `story sync --dry-run` and then `story sync`.
The operation records unambiguous insertions, deletions, revisions, and moves
and rebuilds the derived projection. An ambiguous relationship is an error;
Story does not guess an identity change. Supply the explicit resolution the
command requests and rerun.

### Migration

Use `story migrate --dry-run` before converting a v0.1 project. It reports
whether migration is required, source/paragraph and marker counts, mappings,
and any ambiguous relationships. `story migrate` holds the project lock,
creates and verifies a pre-migration backup, removes only recognized marker
lines, preserves existing model/review history, creates durable records, and
writes a durable migration report including mappings and backup location. It
stops rather than partially rewrites a project when safe mapping cannot be
established. A v0.1 executable must never be pointed at a migrated project;
restore the verified pre-migration backup to roll back.

For duplicate legacy paragraph IDs, the preview emits a stable
`chapter-id/citable-block-ordinal` conflict key. Pass a JSON
`--resolutions` file whose entries specify that chapter, block ordinal, and
the sole supported action, `assign_new_id`. Story assigns the replacement ID;
the resolution file never controls persistent identifiers.

### Backup and portable interchange

`story backup <directory>` creates an operational backup while holding the
project mutation lock. Use it before upgrades and material edits.

```
story export <directory>
story export verify <directory>
story export restore <directory> --into <new-empty-project>
```

Portable export has a versioned `manifest.json`, canonical Markdown/config/TOC,
stable JSONL durable records, exact historical source bytes, and canonical
model/review files when present. The manifest carries format/storage versions,
hashes, and record counts. Verification checks versions, hashes, counts, and
references. Restore refuses a nonempty destination, preserves durable
identities/history and issued tasks, creates a fresh durable repository, and
rebuilds the derived projection. It never merges projects. The disposable index
and diagnostic transcripts are excluded by default. Export is documented
interchange; operational backup remains the recovery mechanism. The exact
layout and reference rules are in [project-export-format.md](project-export-format.md).

### Evidence and explicit host-agent tasks

`story context <query> [--chapter <id>] [--max-evidence <n>] [--max-bytes <n>]
[--basis manuscript|author-context|both] [--cursor <cursor>]` returns bounded
evidence, defaulting to manuscript basis. Manuscript evidence, author declarations,
and generated analysis are separate typed collections. Search uses case-insensitive
all-term substring matching; `*` requests all records. It never answers,
summarizes, infers absence from an empty response, or contacts a model.

JSON uses the `story-evidence-v1` envelope, including project and input signatures,
requested/searched chapter IDs, paragraph/source revision references, collection
counts, freshness/trust, unsynchronized Markdown warnings, and missing revision-bound
analysis. Limits count all returned records and their UTF-8 JSON bytes, excluding
envelope metadata. The default byte budget comes from `task.evidence_limit_bytes`
(96 KiB fallback); records are never silently clipped. An indivisible oversized
record yields `oversized_record` with a cursor; increase the byte budget to proceed.
An exhausted page has no cursor. Cursors bind the query, scope, basis, manuscript
snapshot, author journal, and model/review state; changed state fails with
`stale_cursor`. Legacy generated records have unknown revision freshness and do
not satisfy the missing-analysis inventory. Clients must not represent keyword
matches or a truncated search as complete manuscript coverage.

`author/context.jsonl` is a canonical, versioned journal of author declarations,
with code-owned entry and revision IDs. Kinds are `intent`, `world_rule`,
`timeline_fact`, `identity_note`, and `editorial_question`. It is separate from
manuscript authority; an uncited intent is never manuscript evidence.
Author declarations are project-wide; `--chapter` restricts manuscript and
analysis collections only. Author-only retrieval reports no searched manuscript
chapters or missing manuscript analysis.

```
story author context list
story author context show <entry-id> [--history]
story author context propose --file <proposal.json>
story author context apply --file <proposal.json> --authorized-by <author> --authorization-source <approval-reference>
```

A proposal contains `action`, `kind`, `text`, and, for existing entries,
`entry_id` and `base_revision_id`. `propose` validates without writing and may fill
the current base revision for approval. `apply` records explicit authorization
provenance and refuses a missing/stale base. `create`/`revise` supply text;
`resolve`/`retire` preserve it. These status transitions are terminal except that
a resolved entry may be retired. Doctor, projection rebuild, and portable
verification validate the entire journal. Operational backup preserves its bytes
even when recovery from corruption is needed.

```
story compile --plan --goal <goal> [--chapter <id>] [--author-context] [--expand-scope]
story compile --goal <goal> [--chapter <id>] [--author-context] [--expand-scope] [--force]
story compile --resume <run-id>
story tasks next <run-id>
story tasks submit <task-id> --file <result.json> [--key <idempotency-key>]
story tasks status <run-id>
story tasks cancel <run-id>
```

The fixed registry computes the minimum closure in deterministic dependency order:

| Goal | Scope | Prerequisites |
| --- | --- | --- |
| `scene-analysis` | One task per requested chapter | None |
| `chapter-summary` | One task per requested chapter | That chapter's scene analysis |
| `book-summary` | Complete manuscript | Every chapter summary |
| `character-map` | One task per requested chapter | That chapter's scene analysis |
| `role-analysis` | One task per requested chapter | That chapter's character map and summary |
| `semantic-review` | One task per requested chapter | That chapter's summary and role analysis |

Plain `compile` lists goals; `--plan` creates no run or task. A plan reports each
logical output as `fresh`, `missing`, `stale`, or explicit `refresh`, and lists
only required new tasks. A chapter-restricted book goal whose scope is narrower
than the manuscript returns `required_scope_expansion` and no tasks until
`--expand-scope` explicitly permits the complete manuscript, including with
`--all`. A one-chapter manuscript needs no expansion. Local goals keep their requested
chapter scope. Selectors `--goal`, `--layer`, and `--all` are mutually exclusive.

Matching requests resume their run even after partial progress. Every `--force`
start creates a distinct refresh run for the closure without deleting history;
its completed prerequisites feed later tasks in that run. At most one task per
run is issued. Submission never issues the next task automatically. Story has
no workers, timers, leases, background queues, or parallel task execution.

`--author-context` binds a new run to the exact current journal signature and
instructs the host to retrieve declarations separately. A later journal change
prevents issuing or submitting unfinished work from that run; re-plan explicitly.
Manuscript-only and legacy runs carry no author-context dependency. Identical
retries of completed submissions preserve their original idempotent behavior.

Each new issued task includes `contract` (`story-task-v1`), instruction version
`story-analysis-v1`, a goal-specific bounded `response_schema`, exact allowed
paragraph/revision/source triples, scoped source/context/selected-prerequisite
signatures, and the bound prerequisite payloads. Ready tasks may contain pending
prerequisite keys; code freezes their exact IDs, signatures, and canonical payload
hashes before issuance. Issued contracts are immutable. Task source signatures
cover the selected chapter(s), TOC metadata, parse policy, and paragraph revisions;
they differ from `context`'s whole-project signature. An unrelated chapter edit
or sync does not invalidate local work. Historical source-occurrence references
remain valid when the corresponding paragraph revision is unchanged.

The host submits a `story-task-result-v1` object with `kind`, `outcome`,
`citations`, and goal-specific `payload`; optional `executor` provenance may
identify host/name/version/model but no model is required or inferred. Payloads
are `scenes`, summary plus cited `claims`, `characters`, `roles`, or `findings`,
as specified by the issued schema. Concrete rows cite permitted exact revisions
and list those same citations at the top level. Supported scene ranges cover
the complete issued window contiguously in paragraph order. Uncertain outcomes
may preserve gaps. Story checks structure and references, not literary truth.

For example, an explicit unknown chapter summary can use:

```json
{"version":"story-task-result-v1","kind":"chapter-summary","outcome":"insufficient_evidence","citations":[],"payload":{"summary":"","claims":[]}}
```

Submissions reject unknown fields, duplicate JSON keys, invalid UTF-8, invented
IDs, wrong goal/version, out-of-window or unresolved historical references,
oversized values, and stale source/context/prerequisite signatures before state
advances. `task.submission_limit_bytes` defaults to 256 KiB and can be lowered;
arrays contain at most 256 result items, and individual text fields at most
16 KiB. Evidence windows plus prerequisite payloads obey
`task.evidence_limit_bytes` (96 KiB default, configurable to 16 MiB), with at
most 4096 evidence references. A scope that exceeds this budget fails explicitly
instead of silently clipping evidence. Contracts include schema/metadata overhead
beyond that evidence budget. All mutations use the same provider-free service.

Identical submissions with the same key are idempotent even after inputs change;
a same-key different-byte payload is a conflict. Without `--key`, Story derives
one from task ID and exact bytes. Invalid submissions leave issued work available
for correction. `tasks status` reports freshness without issuing work. Legacy
generic tasks retain their original contract and are not silently upgraded to
goal-specific validation.

New plans use `story-plan-v2` and consume published candidates. Historical
`story-plan-v1` contracts and generic runs retain their previous input/hash
conventions; they remain inspectable and resumable. Completing an issued v1
contract now also publishes its candidate. Previously completed v1 task results
are retained without being silently promoted into new canonical candidates.
`story ask` is retired; use evidence with the host agent.

`story compile status` retains its legacy model-artifact counters and JSON keys.
Those counters do not count host-agent candidates. Human output and help identify
that legacy scope and direct callers to `story analysis list` for candidates and
`story tasks status <run-id>` for current run state. Legacy inspection and review
remain available without inference or regeneration of historical artifacts.

### Immutable candidates, review, and explicit selection

`model/analysis-candidates.jsonl` is the canonical append-only journal of
`story-candidate-v1` envelopes. Code assigns each `candidate-<ULID>` and optional
parent, logical output key, run/task binding, versions, input signatures, timestamp,
and hashes. Keys are `<goal>:<chapter-id>` for chapter-local outputs and
`book-summary:book` for the complete manuscript. The payload is the full validated
task result in canonical JSON, with citations and optional host provenance copied
into the envelope. Its SHA-256 hash covers canonical bytes; a separate submission
hash and original submission string retain exact-byte retry behavior. Host output
cannot assign any envelope identifiers or publication destinations.

Submission validates before atomically publishing an immutable candidate, then
completes durable task state. A deliberate refresh uses a distinct task and
retains an alternative beside the original; retries do not append duplicate
candidates. If execution stops after the file commit, `tasks next`, compile
resume/start, or the exact original submit retry replays the canonical publication
into task state without republishing or rechecking current source freshness.
Publication history remains valid even if the prose has since changed. Rebuilding
the disposable index never rewrites candidate history. A missing canonical
publication for a completed v2 task is an integrity error; Story never reconstructs
canonical analysis silently from task payloads in SQLite.

The first candidate for a logical output is the effective unreviewed proposal.
Later publications stay alternatives until an explicit selection in
`reviews/analysis-selections.jsonl` (`story-selection-v1`). Selection events bind
the target ID/hash and the observed previous effective ID and selection revision.
They change the effective proposal and never confer review acceptance. A running
refresh may consume its own new prerequisites while its starting selection
revision remains unchanged; a later explicit choice takes precedence. Changed
consumed candidate identities stale only their dependents, and choosing the same
already-consumed candidate does not invalidate work merely because a new event
was recorded.

```
story analysis list [--kind <goal>] [--chapter <id>] [--key <logical-key>]
story analysis show <candidate-id>
story analysis compare <left-id> <right-id>
story analysis select <candidate-id> [--base-hash <hash>] [--expected-candidate <id>] [--expected-revision <revision>]
story review show candidate:<candidate-id>
story review accept candidate:<candidate-id>
```

List returns bounded summaries (`--max-records`, default 20, maximum 1000;
`--max-bytes`, default 1 MiB, maximum 32 MiB) with an optional `--cursor`.
Show bounds the compact serialized view with `--max-bytes` at the same byte
defaults/ceiling. Cursors pin filters, canonical publications, selection/review
journals, manuscript state, and author context. Exact exhaustion emits no cursor;
an oversized indivisible summary is reported without clipping. Comparison has a
1 MiB compact JSON ceiling and deterministic field differences for payload,
citations, contracts, signatures, provenance, review, selection, and freshness.
It makes no quality judgment. List byte accounting covers compact summary
records, excluding envelope metadata. Selection preconditions default to the
currently observed state when omitted; supplied values must match exactly.

Candidate review targets are `candidate:<candidate-id>` with a base hash bound
to the exact immutable payload. Acceptance of A survives selecting B and never
accepts B. All alternatives remain independently reviewable, including historical
source revisions. Candidate payloads cannot be drafted/edited or superseded through
legacy review editing; submit a new task alternative and explicitly select it.
Review state and source freshness are separate: an accepted old candidate can
remain accepted while its inputs are stale. Rejected or stale-review effective
outputs are not usable prerequisites without another choice, undo, or an explicit
refresh.

Planning reports `selection_required` when an effective proposal cannot safely
satisfy work but usable alternatives exist, or its review prevents reuse. It does
not silently choose a newer or supposedly better candidate. Context returns only
the effective canonical proposal as generated interpretation, with exact candidate
ID, review status and checked freshness; fresh selected outputs satisfy the
missing-analysis inventory. Direct retrieval callers without the application
freshness checker receive `requires_freshness_check`. Empty or uncertain published
results still do not establish manuscript absence.

Legacy model/review records are available as read-only `legacy-<hash>` wrappers.
IDs depend on relative origin, logical record identity and canonical payload hash,
so reordering lines or rebuilding an index does not change them. Their original
review decisions and corrections remain visible; revision freshness remains
unknown and they do not automatically satisfy new task prerequisites. Doctor,
rebuild, portable verification and restore validate the new journals; portable
verification also binds publications to the reconstructed durable task/evidence
history before installing a destination.

Synchronization compares the complete semantic manuscript, including noncitable
blocks, metadata and moves. A changed Markdown title that disagrees with its TOC
title requires explicit alignment; inconsistent TOC entry/order values also fail
with an actionable conflict. Reverting to an earlier source records a new current
snapshot while retaining historical revisions and idempotent current retries.

### Compatibility and non-goals

Legacy provider/Ollaya configuration is historical provenance only. It is not
required or activated for v0.2. The v0.2 foundation deliberately excludes
embedded OpenAI-compatible providers, Ollaya, model health checks, public/hosted
MCP, autonomous scheduling,
collaboration, and automatic export synchronization.

---

## Historical v0.1 appendix (non-normative)

The following text is retained to explain legacy records. Provider, Ollaya,
inline-marker, and v0.1 configuration requirements below must not be applied to
v0.2 projects.

1. Purpose

story is a local-first command-line application for importing, decomposing, indexing, and discussing long-form fiction.

It accepts Markdown manuscripts in either of two forms:

1. a folder of Markdown files, normally one file per chapter; or
2. one continuous Markdown file containing the full manuscript.

The imported manuscript is normalized into a canonical project folder. The application then uses deterministic parsing and a configured LLM to construct a layered representation of the novel:

* document structure;
* paragraphs;
* scenes;
* entities;
* events and claims;
* character knowledge and state changes;
* chapter and whole-book summaries;
* evidence links back to the exact manuscript paragraphs.

The LLM is treated as a fallible extraction and reasoning component. It does not control identifiers, source ordering, file writes, record status, or citation integrity.

⸻

2. Product principles

2.1 The project folder is canonical

A project is a normal directory that can be copied, backed up, inspected, version-controlled, and opened without the original application.

SQLite indexes and embeddings are rebuildable projections. They are not the sole copy of the project.

2.2 Source text remains authoritative

Generated summaries and structured records never replace the manuscript.

Every concrete generated claim must cite one or more source paragraph identifiers.

2.3 Import order must be deterministic

The application must never guess chapter order when multiple plausible orderings exist.

When source ordering or chapter boundaries are ambiguous, import fails and produces an actionable recovery artifact.

2.4 Deterministic code owns structure

Ordinary code controls:

* file discovery;
* chapter ordering;
* paragraph ordering;
* identifier generation;
* source hashes;
* database writes;
* record validation;
* approval status;
* retrieval filters.

The LLM proposes:

* scene boundaries where not explicitly marked;
* scene summaries;
* entities and aliases;
* events;
* character-state changes;
* interpretations and unresolved questions.

2.5 Generated material has provenance

Every model-generated record retains:

* provider;
* model name;
* prompt version;
* input source identifiers;
* generation time;
* verification status;
* originating compilation run.

2.6 Local operation is the default

The application must work with a model server running on localhost or a private local-network address.

Remote model providers may be supported, but must be explicitly configured.

⸻

3. Installation and invocation

The application is distributed as a single executable where practical:

story
story.exe

General syntax:

story [global-options] <command> [command-options]

Global options:

--project <path>    Project directory. Defaults to current directory.
--json              Emit machine-readable JSON.
--quiet             Suppress nonessential output.
--verbose           Include diagnostic information.
--no-color          Disable terminal colors.
--version           Print version.
--help              Print help.

Human-readable terminal output prefixes each non-empty line with a local timestamp in `YYYY-MM-DD HH:MM:SS` form. `--json` output remains raw machine-readable JSON without timestamp prefixes, and `--quiet` still suppresses nonessential human output.

The CLI should return stable exit codes and avoid interactive prompts unless explicitly requested.

⸻

4. Project structure

A project initialized with:

story init ./my-novel

produces:

my-novel/
  story.toml
  source/
    original/
    import-records/
  manuscript/
    toc.toml
    chapters/
  model/
    scenes.jsonl
    entities.jsonl
    occurrences.jsonl
    claims.jsonl
    events.jsonl
    character-states.jsonl
    unresolved.jsonl
    character_identities.jsonl
    character_roles.jsonl
    summaries.jsonl
  reviews/
    decisions.jsonl
  prompts/
    scene-boundaries.md
    scene-extraction.md
    entity-resolution.md
    principal-characters.md
    decision-questions.md
    record-verification.md
    chapter-summary.md
    book-summary.md
    answer-question.md
  .story/
    index.sqlite
    cache/
    runs/
    locks/
    logs/

4.1 Canonical and rebuildable content

Canonical project content:

story.toml
source/
manuscript/
model/
reviews/
prompts/

Rebuildable content:

.story/index.sqlite
.story/cache/
.story/runs/
.story/logs/

Deleting .story/ must not destroy the manuscript or accepted story model.

⸻

5. Project configuration

The root configuration file is story.toml.

Example:

version = 1
project_id = "01JZK3H0EJG6M8BTRXQTRMW5AZ"
title = "The Unopened Letter"
language = "en"
[manuscript]
canonical_format = "markdown"
chapter_boundary = "hard"
scene_break_markers = ["***", "* * *", "---", "§"]
[compile]
target_context_tokens = 12000
maximum_output_tokens = 0
window_overlap_paragraphs = 3
scene_detection = "hybrid"
scene_target_count = 0
scene_max_paragraphs = 0
scene_card_failure_policy = "retry-fallback"
scene_card_workers = 4
verification = true
verification_mode = "selective"
auto_accept_verified = false
temperature = 0.1

[decision]
base_url = "http://127.0.0.1:11435"
api_key_env = ""
english_model = "laya:en"
multilingual_model = "laya:multilingual"
request_timeout_seconds = 60

[ask]
context_window_tokens = 4096
output_reserve_tokens = 768

# Set maximum_output_tokens to 0 to omit max_tokens and use the provider default.
[llm]
default_provider = "local"
[llm.providers.local]
type = "openai-compatible"
base_url = "http://127.0.0.1:11434/v1"
api_key_env = ""
request_timeout_seconds = 300
[llm.roles.extraction]
provider = "local"
model = "configured-extraction-model"
prompt_profile = "conservative"
[llm.roles.verification]
provider = "local"
model = "configured-verification-model"
prompt_profile = "strict-evidence"
[llm.roles.discussion]
provider = "local"
model = "configured-discussion-model"
prompt_profile = "literary-analysis"
[embeddings]
enabled = false
provider = "local"
model = ""

API keys must not be stored directly in story.toml. Remote credentials are referenced through environment variables or operating-system credential storage.

`[decision]` is required for compilation and is independent of the text LLM provider. The compiler chooses `english_model` for `en` language tags and `multilingual_model` for other project languages. Before compilation it checks the Ollaya server and selected installed checkpoint, reporting how to start the server or install the missing checkpoint. It never pulls a model implicitly. An existing project must add this section before compiling. Ask uses it for best-effort question triage and falls back to the discussion model if the service is unavailable. `[ask]` controls the discussion-model prompt budget independently of compile settings; omitted values use the shown 4K window and 768-token output reserve. The budget uses conservative estimates because OpenAI-compatible providers do not expose a shared tokenizer.

5.1 Environment configuration

An optional environment config seeds new project configuration before story.toml is written. The default file name is env.toml. Release archives and source checkouts include this editable template at the root.

Config lookup order:

1. STORY_ENV_CONFIG, when set to the full path of a TOML file
2. env.toml in the current working directory
3. env.toml beside the story executable

Missing environment config files are ignored and built-in fallbacks are used.

Template:

# story environment config
#
# This file seeds new project story.toml files. Edit default_model to match
# the exact model id returned by your OpenAI-compatible server's /v1/models.

[llm]
default_model = "llama3.1:8b"
base_url = "http://127.0.0.1:11434/v1"
api_key_env = ""
request_timeout_seconds = 300

story init and story import md copy default_model into all generated LLM roles and copy base_url, api_key_env, and request_timeout_seconds into the generated default provider. Explicit command options take precedence over the environment config. Missing environment config files are ignored.

⸻

6. Canonical manuscript representation

Regardless of source format, the working manuscript is normalized to:

manuscript/
  toc.toml
  chapters/
    ch-0001.md
    ch-0002.md
    ch-0003.md

The source files remain preserved under source/original/.

6.1 Table of contents

manuscript/toc.toml is authoritative.

version = 1
[[chapter]]
id = "ch-0001"
order = 1
title = "The Road"
file = "chapters/ch-0001.md"
source_key = "01-the-road.md"
[[chapter]]
id = "ch-0002"
order = 2
title = "The House"
file = "chapters/ch-0002.md"
source_key = "02-the-house.md"

Chapter identifiers are stable after import.

6.2 Paragraph identifiers

Every canonical manuscript paragraph receives a stable local identifier.

<!-- story:paragraph id="p-01JZK47F6T42NDB9V0DNE3BB3P" -->
Mara placed the unopened letter beneath the stove.

Paragraph metadata stored in SQLite includes:

{
  "id": "p-01JZK47F6T42NDB9V0DNE3BB3P",
  "chapter_id": "ch-0007",
  "ordinal": 34,
  "text_hash": "sha256:...",
  "source_file": "chapters/ch-0007.md",
  "source_line_start": 91,
  "source_line_end": 92
}

The identifier is independent of the paragraph’s current ordinal. Reordering a paragraph must not automatically change its identifier.

6.3 Structural block types

The parser recognizes:

heading
paragraph
blockquote
list
scene_break
epigraph
embedded_document
unknown

The MVP must preserve:

* plain text;
* chapter headings;
* ordinary paragraphs;
* basic emphasis;
* blockquotes;
* explicit scene-break markers.

Complex layout, floating text boxes, footnotes, tracked changes, and images may be preserved as source attachments without full semantic import in v0.1.

⸻

7. Import commands

7.1 Initialize a project

story init <directory>

Options:

--title <title>
--language <code>
--model <model-id>    Use one model for all generated LLM roles.
--llm-base-url <url>  Set the generated default LLM provider base URL.
--force

Behavior:

1. create the project directory;
2. generate project_id;
3. write default configuration, populating LLM role models and provider base URL from the environment config and then explicit options when provided;
4. create canonical directories;
5. initialize SQLite;
6. copy default prompts.

The command must fail when the destination is nonempty unless --force is provided.

⸻

7.2 Import Markdown

story import md <path>

The path may point to either:

* a directory of Markdown files, normally one file per chapter; or
* a single continuous Markdown file containing the full manuscript.

Common options:

--title <title>
--model <model-id>    Used only when import initializes a missing project.
--llm-base-url <url>  Used only when import initializes a missing project.
--replace
--dry-run

Folder options:

--toc <path>
--pattern <glob>

Single-file options:

--chapter-heading-level <1-6>
--chapter-regex <regex>
--ignore-before-first-chapter, default true
--single-chapter

Markdown import procedure

1. Validate that the input path is a readable Markdown file or readable directory.
2. Copy the original source file or source files to source/original/.
3. Determine chapter boundaries using deterministic rules only.
4. Produce an import plan.
5. Reject ambiguous plans.
6. Normalize accepted chapters to canonical Markdown.
7. Assign chapter and paragraph identifiers.
8. Write manuscript/toc.toml.
9. Build the source index.
10. Write an import report.

The LLM is never used to determine import order, split chapters, or assign identifiers.

7.2.1 Markdown folder mode

story import md <folder>

The expected directory input is one Markdown file per chapter.

Authoritative manifest mode

The importer first looks for:

toc.toml
book.toml

An explicit --toc path takes precedence.

Example source manifest:

version = 1
title = "The Unopened Letter"
[[chapter]]
file = "prologue.md"
title = "Prologue"
[[chapter]]
file = "01-road.md"
title = "The Road"
[[chapter]]
file = "02-house.md"
title = "The House"

The listed order is authoritative.

Every listed file must exist. Unlisted Markdown files produce a warning and are not imported.

Unambiguous implicit ordering

Without a manifest, automatic ordering is allowed only when all eligible files have unique numeric prefixes:

001-prologue.md
010-the-road.md
020-the-house.md

Accepted prefix pattern:

^([0-9]+)[-_. ]+

Ordering is numeric, not lexicographic.

These names are valid:

1-introduction.md
02-house.md
003_finale.md

These are ambiguous:

chapter-one.md
chapter-two.md
afterword.md

These are also ambiguous:

01-road.md
1-house.md

when both normalize to the same numeric order.

Ambiguous folder behavior

When ordering is ambiguous:

1. import fails;
2. no canonical manuscript is changed;
3. the tool writes a proposed manifest:

source/import-records/<run-id>/proposed-toc.toml

The proposal lists discovered files in lexicographic order but clearly marks the order as unconfirmed.

The user may edit it and run:

story import md ./chapters \
  --toc source/import-records/<run-id>/proposed-toc.toml

Files ignored by default

hidden files
README.md
LICENSE.md
files outside the selected glob
subdirectories unless explicitly listed in the manifest

7.2.2 Continuous Markdown file mode

story import md <file.md>

The expected file input is one Markdown document containing the complete manuscript.
The importer splits the file into canonical chapter files before indexing.

Chapter-boundary precedence

The importer checks, in order:

1. --single-chapter, which imports the entire file as ch-0001;
2. explicit --chapter-regex, matched against individual source lines;
3. Markdown headings at --chapter-heading-level, defaulting to level 1 (#).

When --chapter-regex contains a capture group, the first capture group is used
as the chapter title. Otherwise the full matched line is normalized as the title.

Default heading mode

By default, level-one headings are treated as hard chapter boundaries:

# Prologue
# Chapter One
# Chapter Two

Each detected chapter is written to:

manuscript/chapters/ch-0001.md
manuscript/chapters/ch-0002.md

The source_key for each chapter records the original file and the detected
chapter position, for example:

manuscript.md#chapter-0001

Single-chapter mode

story import md manuscript.md --single-chapter

This imports the entire Markdown file as one canonical chapter. The chapter title
comes from --title, then from the first level-one heading if present, then from
the source filename.

Ignoring front matter

story import md manuscript.md --chapter-regex '^# Chapter .+'

By default, non-empty body text before the first detected chapter boundary is
treated as front matter and excluded from the canonical manuscript. Pass
--ignore-before-first-chapter=false to reject that prefix instead. The default
front-matter behavior is intended to be paired with a deterministic chapter
selector such as --chapter-heading-level or --chapter-regex.

Ambiguity policy

Single-file import must fail when:

* no chapter boundaries are found and --single-chapter was not supplied;
* non-empty manuscript body text appears before the first detected chapter and
  --ignore-before-first-chapter=false was supplied;
* duplicate or empty chapter headings make the split unclear;
* a chapter boundary regex matches overlapping or zero-length sections;
* the detected chapter order cannot be represented deterministically.

When single-file chapter detection is ambiguous:

1. import fails;
2. no canonical manuscript is changed;
3. the tool writes an import report and warnings under:

source/import-records/<run-id>/
  report.json
  warnings.txt

The recovery command should identify the least ambiguous next step, normally one
of:

story import md manuscript.md --single-chapter
story import md manuscript.md --chapter-heading-level 2
story import md manuscript.md --chapter-regex <regex>

⸻

8. Import record

Every import creates a record:

{
  "run_id": "import-01JZK...",
  "type": "md",
  "source_path": "/home/user/book.md",
  "source_hash": "sha256:...",
  "imported_at": "2026-07-19T15:00:00+02:00",
  "chapters": 24,
  "paragraphs": 4821,
  "warnings": [],
  "status": "completed"
}

The record is written to:

source/import-records/<run-id>/report.json

⸻

9. Layered story representation

The compiler constructs the representation incrementally.

Layer 0: Source snapshot

Contains:

* original imported files;
* source hashes;
* import reports;
* source-to-canonical mappings.

No model generation occurs at this layer.

Layer 1: Document structure

Contains:

* book;
* chapters;
* structural blocks;
* paragraphs;
* paragraph ordering;
* explicit scene breaks.

This layer is deterministic.

Layer 2: Scenes

A scene is a contiguous paragraph range within one chapter.

{
  "record_type": "scene",
  "id": "sc-01JZK...",
  "chapter_id": "ch-0007",
  "paragraph_start": "p-...",
  "paragraph_end": "p-...",
  "ordinal": 3,
  "boundary_source": "explicit",
  "status": "verified"
}

Scenes are append-only records in model/scenes.jsonl. A committed chapter snapshot is
declared with an explicit marker that replaces the previous committed snapshot for
that chapter, including empty replacements:

{
  "record_type": "chapter_snapshot",
  "chapter_id": "ch-0007",
  "scene_count": 0,
  "committed_at": "2024-06-01T12:00:00Z"
}

boundary_source values:

explicit
model
manual

A chapter boundary is a hard scene boundary in v0.1. Scenes do not span chapters.

When deterministic fallback scene splitting is enabled, the preferred control is `[compile].scene_target_count`: `3` or `4` asks the compiler to divide otherwise unbroken chapter spans into roughly even scene-sized ranges. `scene_detection = "paragraph-count"` uses a default target of 4 when no target or max is set. `[compile].scene_max_paragraphs` remains available as a legacy cap, but it is converted into a balanced scene count so a chapter does not end with a dangling one-paragraph scene unless existing explicit/model boundaries already force one.

Layer 3: Scene cards

Each scene receives a compact structured record:

{
  "scene_id": "sc-01JZK...",
  "title": "Mara hides Elias's letter",
  "summary": "Mara receives a letter from Elias but hides it without opening it.",
  "pov": ["entity-mara"],
  "participants": ["entity-mara", "entity-elias"],
  "locations": ["entity-farmhouse-kitchen"],
  "story_time": {
    "description": "Three days after the funeral",
    "certainty": "explicit"
  },
  "events": [
    "event-01JZK..."
  ],
  "unresolved": [
    "Why Mara refuses to open the letter"
  ],
  "claims": [
    {
      "statement": "Mara hides Elias's letter without opening it.",
      "evidence": ["p-..."]
    }
  ],
  "generation": {
    "run_id": "compile-...",
    "model": "configured-extraction-model",
    "prompt_version": "scene-extraction-v3"
  },
  "status": "generated"
}

Each scene card links to its source scene by `scene_id`. Claims are concise factual assertions emitted in the extraction call. Each claim cites only paragraph IDs from that scene; the card has no separate top-level `evidence` field. The compiler validates those IDs and assigns no persistent ID to a model-produced claim; its order identifies it within the card. Fallback cards remain generated candidates.

Layer 4: Entities and occurrences

Entity consolidation uses deterministic reverse-index refs from scene-card `entities`, `participants`, `pov`, and `locations` fields. Code derives candidate name pairs from those signals. Laya decides whether supplied pairs refer to the same entity or a likely typo, using compact scene evidence. Only high-confidence, nonconflicting judgments can merge candidates. The compiler retains source spellings and flags suggested corrections for review.

Entity types:

character
location
object
organization
group
document
event-concept
unknown

Entity record:

{
  "record_type": "entity",
  "id": "entity-mara",
  "chapter_id": "ch-0001",
  "type": "character",
  "canonical_name": "Mara",
  "aliases": ["Maraa"],
  "evidence": ["sc-..."],
  "occurrences": [
    {
      "chapter_id": "ch-0001",
      "scene_id": "sc-...",
      "surface_texts": ["Mara", "Maraa"],
      "source_fields": ["entities", "participants"],
      "confidence": 0.91,
      "flags": [
        {
          "type": "possible_typo",
          "value": "Maraa",
          "suggested": "Mara",
          "confidence": 0.8
        }
      ]
    }
  ],
  "flags": [],
  "status": "generated"
}

Occurrence record:

{
  "record_type": "occurrence",
  "entity_id": "entity-mara",
  "chapter_id": "ch-0001",
  "scene_id": "sc-...",
  "surface_texts": ["Mara", "Maraa"],
  "source_fields": ["entities", "participants"],
  "confidence": 0.91,
  "status": "generated"
}

Entity resolution must preserve ambiguity. Two possible aliases are not merged solely because the model considers the merge plausible. Occurrences must use only supplied reverse-index scene IDs and surface texts; uncertain variants should be flagged instead of silently corrected.

Layer 4a: Character identity resolution

Character identity resolution runs after entity consolidation and before principal character classification. Code supplies cross-chapter candidate pairs and compact linked evidence for Laya to classify. Only confident, nonconflicting same-identity decisions merge the supplied canonical character entity IDs; uncertain variants stay separate. The layer writes `model/character_identities.jsonl`; IDs are generated in code as `char-<ULID>` values and reused when a rerun produces the same sorted source-entity set. Invalid decision output cannot change accepted artifacts.

Layer 4b: Principal character classification

Principal character classification runs after character identity resolution and before whole-book summaries. It consumes only resolved character identity candidates and their linked narrative evidence, including aliases, POV assignments, scene participation, scene-card summaries, actions, decisions, relationships, unresolved threads, turning points, and resolution evidence. It does not redo entity resolution, and aliases must never become separate candidates.

The stage classifies narrative function rather than occurrence count. Supported classifications are `principal`, `major_supporting`, `supporting`, `minor`, and `uncertain`; the classifier must not force a fixed number of principal characters.

Character role record:

{
  "record_type": "character_role",
  "character_id": "char-01JZK...",
  "source_entity_ids": ["entity-mara"],
  "canonical_name": "Mara Vale",
  "aliases": ["Mara"],
  "classification": "principal",
  "role": "protagonist",
  "confidence": 0.92,
  "classification_probabilities": {"principal": 0.92, "major_supporting": 0.05, "supporting": 0.02, "minor": 0.01, "uncertain": 0.0},
  "function_probabilities": {"protagonist": 0.87, "antagonist": 0.02, "deuteragonist": 0.03, "ally": 0.02, "mentor": 0.01, "foil": 0.01, "other": 0.02, "uncertain": 0.02},
  "evidence": [
    {
      "scene_id": "sc-..."
    }
  ],
  "generation": {
    "run_id": "compile-...",
    "model": "laya:en",
    "prompt_version": "principal-role-v1"
  },
  "status": "generated"
}

Every role record must reference an existing resolved character identity, and every source character entity appears in exactly one identity before role classification. Laya chooses bounded prominence and narrative-function labels from book-relative participation and compact scene evidence. Principal records require valid scene-scoped evidence; paragraph IDs are optional for this layer. The confidence and probability fields record the bounded decision result. `model/character_roles.jsonl` is the persisted source of truth for downstream principal use. Principal-only views are projections over this artifact and must not contain additional classification logic.

Layer 5: Narrative records

Narrative records use a common envelope:

{
  "id": "claim-01JZK...",
  "record_type": "character_belief",
  "statement": "Mara believes Elias caused the archive fire.",
  "subject": "entity-mara",
  "object": "event-archive-fire",
  "valid_from": "sc-...",
  "valid_until": null,
  "certainty": "explicit",
  "evidence": ["p-...", "p-..."],
  "contradicted_by": [],
  "status": "generated"
}

Initial record types:

event
world_fact
character_belief
character_knowledge
character_intention
relationship_change
reveal
contradiction
unresolved_thread
interpretation

The distinction between fact, belief, dialogue claim, rumor, and interpretation must be retained.

Layer 6: Synthesis

Contains:

* chapter summaries;
* character timelines;
* relationship progressions;
* unresolved-thread index;
* whole-book editorial summary;
* tentative motifs and themes.

Chapter summaries cite source paragraphs. Whole-book editorial summaries cite chapter summary records only; narrower expansion passes may bring in scene cards or source paragraphs for specific unresolved details.

⸻

10. Compilation pipeline

Compilation is initiated with:

story compile

Optional scope:

story compile --chapter ch-0007
story compile --layer scenes
story compile --from scenes --to claims
story compile --resume
story compile --force
story compile --strict-extraction

10.1 Pipeline stages

validate project
    ↓
index manuscript
    ↓
detect scene boundaries
    ↓
construct scenes
    ↓
extract scene cards
    ↓
verify evidence when enabled
    ↓
construct chapter synthesis
    ↓
consolidate entities and scene-scoped occurrences from reverse-index signals
    ↓
resolve character identities conservatively
    ↓
classify principal characters from resolved identities
    ↓
construct whole-book editorial summary
    ↓
extract narrative records
    ↓
construct whole-book indexes

Each stage is independently resumable.

10.2 Deterministic preparation

Before calling the LLM, the compiler:

1. reads canonical chapter order;
2. verifies paragraph IDs;
3. calculates text hashes;
4. detects explicit scene breaks;
5. calculates approximate token counts;
6. creates bounded model windows;
7. assigns immutable run-local task IDs.

10.3 Window construction

A model request must never split a paragraph.

Default target:

8,000–12,000 input tokens

Windows are scoped to one chapter.

When a chapter exceeds the configured context size:

* split on explicit scene breaks where available;
* otherwise split between paragraphs;
* include the configured paragraph overlap;
* preserve absolute paragraph IDs.

Example:

window 1: p-001 through p-085
window 2: p-083 through p-166

The overlap is used only for reconciliation. Duplicate extracted records must be deduplicated before promotion.

10.4 Scene-boundary detection

Boundary precedence:

1. explicit scene-break block;
2. manually recorded boundary;
3. Laya-proposed boundary;
4. chapter end.

For model detection, code sends compact pairs of adjacent, complete paragraphs with their existing IDs to Laya. A versioned question asks whether the pair crosses a scene boundary. The model may not rewrite paragraph text or generate paragraph identifiers. Explicit breaks win; an uncertain decision or a pair too large for the checkpoint uses the deterministic fallback. Code reconciles proposals by paragraph ID and threshold without permitting overlapping or out-of-chapter ranges.

10.5 Structured extraction

All extraction calls request JSON matching a versioned schema.

The text LLM extracts scene cards and summaries. It adds concise, paragraph-cited claims during the scene-card call; routine extraction does not add a second text LLM call. Laya performs bounded judgments for boundaries, entity/identity pairs, roles, claim support, and card consistency. Questions concerning one compact state are batched into one `/api/decide` request and calls to the same loaded checkpoint are serialized. Any response reporting truncated state is rejected. Responses are untrusted candidates even when every choice belongs to a fixed label set.

The application must:

1. parse the response;
2. validate it;
3. reject unknown required fields or malformed identifiers;
4. verify that every cited paragraph exists;
5. verify that cited paragraphs occur inside the input window;
6. store the raw response with the run record;
7. write valid records as candidates.

If a template decision remains ambiguous, the text LLM may propose at most four additional typed questions in one call, followed by one more decision call. Code validates their types, option labels, cited IDs, and size before forwarding them. Failure leaves the original result uncertain; it never promotes the candidate. The question templates and custom-question prompt are versioned for provenance and invalidation.

Invalid model output must never be written as accepted story state. For author-facing scene-card extraction, the default `retry-fallback` policy retries invalid structured output once with validation feedback, retries timed-out scene-card calls with a compact evidence packet, and may write a deterministic fallback scene card for semantic validation failures using only paragraphs from the scene. In a decision compile, generated cards must be single JSON objects with nonempty title, summary, and 1–4 claims citing paragraphs in the linked scene; collection wrappers and sparse objects fail validation. Incomplete or truncated JSON after retry is recorded as a skipped scene-card marker instead of an accepted fallback card. Oversized full-chapter scenes receive one scene-card attempt; successful cards are kept, while failed initial attempts are recorded as skipped scene-card markers that supersede older cards without entering the live index. A full decision compile stops after a chapter whose attempted cards all fell back or were skipped. Before verification, it checks that every scene has a card and that the cards contain some participant, POV, or entity signals. This prevents an empty entity pipeline from consuming hours in later summary generation. Normal terminal compile runs must surface timestamped live progress for selected layers, chapter-level work, and long-running scene-card/summary/entity/verification calls; `--json` output remains machine-readable and is never timestamp-prefixed. When scene detection produces a single scene spanning an entire chapter with enough paragraphs to split, terminal progress and `story compile status` must suggest adding an explicit scene break and rerunning `story compile --layer scenes --chapter <chapter-id> --force`. Recovery events must be surfaced in compile output, `story compile status`, and `.story/runs/<run-id>/summary.json`, including scene ID, chapter ID, recovery action, and a chapter-level regeneration hint. Strict failure is available with `story compile --strict-extraction` or `[compile].scene_card_failure_policy = "strict"`.

10.6 Evidence verification

During ordinary full compile, `[compile].verification_mode` selects which generated records enter the verification layer. Supported values are `off`, `recovered`, `selective`, and `all`; `selective` is the default for newly initialized projects. `recovered` verifies recovered scene cards, while `selective` verifies recovered cards plus deterministic suspicious cases such as missing claim citations or very short summaries. If `verification_mode` is omitted, legacy `[compile].verification = true` maps to `all` and `false` maps to `off`. `story compile --layer verification` runs the explicit verification layer over all otherwise eligible unverified records regardless of the full-compile mode.

For every selected generated scene card, Laya receives each material claim and its cited paragraphs, then a compact card-level consistency packet. Oversized or invalid evidence stays generated and marked for review. A task receives:

* the proposed record;
* the cited paragraphs;
* limited neighboring context;
* the required epistemic classification.

Verification output includes per-claim support, unsupported, and overstatement probabilities, the answering model, and a card consistency probability. For example:

{
  "supported": true,
  "support_level": "explicit",
  "epistemic_type": "scene_card",
  "decision_status": "verified",
  "consistency_probability": 0.97,
  "claim_decisions": [{"statement": "Mara hides the letter.", "evidence": ["p-..."], "support_probability": 0.98}]
}

Verification statuses:

unverified
verified
rejected
needs_review

A card is verified only when every material claim is sufficiently supported and the card is consistent. Clearly unsupported claims reject the generated card; ambiguous or oversized evidence remains generated with `needs_review`. Laya never grants author acceptance.

The interactive author review flow presents the generated record, verification
result, and cited source paragraphs together. A saved author correction is a
draft until the author explicitly accepts it. Editing a record invalidates the
verification result for its previous contents.

10.7 Record status

Canonical statuses:

generated
verified
accepted
rejected
superseded

Meaning:

* generated: valid model output with valid source references;
* verified: a verification pass found the cited evidence adequate;
* accepted: explicitly approved by the user;
* rejected: explicitly rejected or unsupported;
* superseded: replaced by a later record.

By default, query operations use:

accepted
verified
source text

Generated but unverified records may be included only with an explicit option.

⸻

11. LLM provider interface

The core defines an internal provider interface independent of any one runtime.

type Provider interface {
    Health(ctx context.Context) error
    Models(ctx context.Context) ([]ModelInfo, error)
    Capabilities(ctx context.Context, model string) (Capabilities, error)
    Generate(ctx context.Context, req GenerationRequest) (GenerationResponse, error)
    Embed(ctx context.Context, req EmbeddingRequest) (EmbeddingResponse, error)
}

The first provider implementation is:

openai-compatible

Required configuration:

base URL
model name
optional API-key environment variable
timeout
context limit

The implementation should work with compatible local model servers without depending on provider-specific model management.

11.1 LLM health check

story llm doctor

Checks:

* endpoint availability;
* model listing where supported;
* configured model existence;
* structured-output capability;
* embedding availability when enabled;
* context configuration;
* localhost/local-network versus remote endpoint.

11.2 Model roles

Different roles may use different models:

extraction
discussion
embeddings

The legacy `llm.roles.verification` key may still appear in existing configuration, but compile verification uses `[decision]`. The text LLM remains available for bounded custom-question generation when a template decision is ambiguous.

⸻

12. Core CLI commands

12.1 Project commands

story init <directory>
story status
story doctor
story config show
story config validate

story status reports:

project title
source import
chapter count
paragraph count
scene compilation progress
candidate record count
verified record count
accepted record count
last completed run
configured model availability

⸻

12.2 Import commands

story import md <folder>
story import md <file.md>
story import report [<run-id>]

⸻

12.3 Compilation commands

story compile
story compile --chapter <chapter-id>
story compile --from <layer>
story compile --to <layer>
story compile --resume
story compile --force
story compile --strict-extraction
story compile status
story compile --layer character-identities
story compile principals
story compile principals --force

Supported layer names:

structure
scenes
scene-cards
entities
character-identities
principals
records
verification
synthesis

⸻

12.4 Inspection commands

story inspect chapter <id>
story inspect paragraph <id>
story inspect summary book
story inspect summary <chapter-id>
story inspect index <theme|entity|participant|pov|location|unresolved> <term-or-prefix>
story inspect character-identities
story inspect name-variants
story inspect principals
story inspect character-roles
story inspect scene <id>
story inspect entity <id>
story inspect claim <id>
story inspect event <id>
story inspect run <id>

Reverse-index inspection reads the rebuildable SQLite index built from scene-card themes, entities, participants, POVs, locations, and unresolved questions. Exact term lookups return supporting scene-card refs; otherwise the query is treated as a literal prefix over stored values. Values are not normalized in v0.1.6.

Example:

story inspect claim claim-01JZK...

Output:

Claim: Mara believes Elias caused the archive fire.
Type: character_belief
Status: verified
Valid from: Scene 6.1
Evidence:
  ch-0006 / p-...:
  “...”
Generated by:
  provider: local
  model: configured-verification-model
  run: compile-...

⸻

12.5 Review commands

`story review` opens a terminal queue over the current effective project model.
It shows scene cards, summaries, and character identities, prioritizing fallback
cards and verification results that need review. The queue may contain records
from several compile runs; each item shows its own provenance. Review actions
do not call a model or edit manuscript prose. When input or output is not an
interactive terminal, the command reports the noninteractive alternatives.

story review list
story review show <record-id>
story review accept <record-id>
story review reject <record-id>
story review supersede <old-id> <new-id>

The review UI also supports saving corrected records as drafts, adding notes,
and undoing a decision. A draft does not grant author acceptance. Review targets
are `scene_card:<scene-id>`, `chapter_summary:<chapter-id>`, `book_summary`, and
`character_identities` (the complete identity snapshot). The original generated
record remains inspectable after an edit. Edited claims cite only paragraphs in
the scene, and edited identity groups assign each source character entity
exactly once. Persistent IDs are assigned by code.

Filters:

--status generated
--status verified
--type character_belief
--chapter ch-0007
--entity entity-mara

Review decisions are appended to:

reviews/decisions.jsonl

They are never represented only by destructive database updates.
Each versioned decision names its target, exact base-record hash, parent review
revision, action, optional replacement record, timestamp, and optional note.
The journal is replayed when the SQLite index is rebuilt. A later compile that
changes the base record makes the earlier decision stale; a new scene ID is a
new review target. Acceptance never transfers silently across revisions.
Queries use the current effective reviewed record and exclude rejected records
and stale downstream projections from trusted context.

⸻

12.6 Query command

story ask "<question>"

Options:

--mode recall
--mode continuity
--mode interpretation
--mode style
--mode development
--chapter <id>
--character <id>
--include-generated
--max-evidence <count>
--json

Example:

story ask \
  --mode continuity \
  "What does Mara know when she enters the farmhouse?"

Human-readable output:

Mara knows that the archive fire was deliberate, but she does not yet
know that Elias survived.
Uncertainty:
  The manuscript does not establish whether she has connected the seal
  on the warning to Elias at this point.

Machine-readable output:

{
  "answer": "Mara knows ...",
  "mode": "continuity",
  "uncertainties": [
    "The manuscript does not establish ..."
  ],
  "model_run": "query-...",
  "run_dir": ".story/runs/query-..."
}

12.7 Query workflow

The query engine:

1. asks the configured Ollaya decision model to classify the question, mode, and chapter scope as bounded, open-ended, or uncertain, with one brief capped compiled book summary, or the matching chapter summary when `--chapter` is set, if available; otherwise the state identifies the book domain without a summary. This triage call selects only the answer route and receives no paragraph evidence packet;
2. routes a high-confidence bounded question to a separate compact evidence decision with code-supplied choices, including an unknown option; ambiguous or unavailable triage uses the discussion path;
3. classifies retrieval scope into a narrow, summary, character, character-arc, theme/style, ending, or broad intent;
4. retrieves relevant paragraphs and trusted higher-level records under the chapter, generated-card, and stale-context policies;
5. enforces a total packet budget before either answer call, preserving output headroom on the discussion path;
6. validates a bounded decision and renders its answer and uncertainties deterministically, or calls the discussion model with a budgeted packet;
7. rejects length-truncated model output, reducing the discussion packet for a bounded retry rather than accepting even parseable incomplete output;
8. returns the answer and any uncertainties; run artifacts preserve every triage, decision, and discussion call for diagnostics.

A query answer is never promoted into the story model automatically. Ollaya triage is best-effort for projects without a usable decision service: those projects continue through the discussion path. Only validated, untruncated, sufficiently confident bounded choices can produce a definitive answer; missing evidence is unknown, never an inferred no. Summary-shaped questions should use existing summaries when available. Character inventory/profile/development questions should use compiled entity and character-role context as much as possible. Retrieved paragraphs and higher-level records guide the answer, but the response contains only the answer and genuine uncertainties; it does not repeat the evidence packet or list source IDs. Condensed evidence digests are ephemeral query-run artifacts generated from validated paragraph packets; they are not persisted into the story model and do not create durable manuscript facts. When keyword retrieval misses an ending-shaped question, the fallback uses the tail of the scene-card timeline rather than the full scene-card set. Each query writes local run artifacts under `.story/runs/<query-id>/`, including latest request/prompt/response mirrors, per-model-call artifacts under `calls/`, response metadata, and errors when present. `.story/logs/runs.jsonl` receives the terminal status for both successful and failed query runs.

⸻

13. Search and retrieval

SQLite provides the operational index.

Minimum tables:

projects
imports
documents
chapters
blocks
paragraphs
scenes
entities
occurrences
records
evidence
record_edges
model_runs
review_decisions

SQLite FTS indexes:

paragraph text
scene summaries
record statements
entity names and aliases
unresolved questions

Embeddings are optional in v0.1.

The initial retrieval strategy may combine:

* exact entity matching;
* full-text ranking;
* chapter and scene filters;
* record-edge traversal;
* chronology filters;
* optional vector similarity.

A separate graph database is not required.

⸻

14. Compilation runs and resumability

Every compilation creates:

.story/runs/<run-id>/
  run.json
  tasks.jsonl
  prompts/
    <task-id>.md
  raw-responses/
    <task-id>.json
    <task-id>.meta.json
  errors.jsonl
  summary.json

Every query creates:

.story/runs/<query-id>/
  run.json
  request.json
  prompt.md
  raw-response.txt
  raw-response.meta.json
  errors.jsonl

Task states:

pending
running
completed
failed
skipped
cancelled

Task records include `started_at`, `finished_at`, and `duration_ms`. Compile prompt transcripts are written before provider calls. Raw response metadata includes finish reason, token counts, content size, empty-content status, and provider-call duration. Decision request and response audits also record the question/template version, probabilities, actual answering model, routing, durations, truncation, and fallback or clarification outcomes. `summary.json` includes `started_at`, `finished_at`, `wall_clock_duration_ms`, `total_tasks`, `total_provider_calls`, `total_prompt_tokens`, `total_output_tokens`, `total_provider_call_duration_ms`, `max_observed_provider_concurrency`, `task_type_counts`, `retry_tasks`, `recovery_tasks`, `total_decision_calls`, `total_decision_questions`, `total_decision_call_duration_ms`, and `decision_truncated_responses`. Scene-card provider calls use the bounded `[compile].scene_card_workers` limit (default `4`; legacy omitted/zero values remain serial) and commit in deterministic scene order; decision calls to a loaded checkpoint are serialized.

A run interrupted by process termination can resume:

story compile --resume

The application must not repeat completed model calls unless:

* input hashes changed;
* prompt versions changed;
* model configuration changed;
* --force was supplied.

The cache key includes:

task type
input text hashes
prompt version
model provider
model name
generation settings
schema version

Decision-dependent snapshots include the selected decision checkpoint and template versions. The compiler stages each affected layer and promotes its complete result only after that layer succeeds. `model/compile-manifest.json` identifies the compatible compile version, selected checkpoint, and template signature covering decision questions and scene-card extraction instructions. Existing compiled manuscripts without a compatible manifest, or whose checkpoint or template signature changes, require one full `story compile --force`; partial compiles are blocked until it succeeds. This rebuild does not alter canonical manuscript text or paragraph IDs.

⸻

15. Error handling

Representative exit codes:

0   success
1   general failure
2   invalid command or arguments
10  invalid project
11  ambiguous import
12  unsupported source format
13  canonical manuscript conflict
20  LLM provider unavailable
21  configured model unavailable
22  invalid model response
23  structured-output validation failure
30  compilation incomplete
31  compilation lock active
40  query could not gather sufficient evidence

Errors must identify:

* the operation;
* the affected file or record;
* whether canonical data was changed;
* the recovery command.

Example:

E_IMPORT_AMBIGUOUS_ORDER
Seven Markdown files were found, but their order cannot be determined.
No manuscript files were imported.
A proposed table of contents was written to:
source/import-records/import-01JZK/proposed-toc.toml
Review the file and run:
story import md ./chapters --toc <path>

⸻

16. Re-import policy

Full re-import reconciliation is deferred from the narrow v0.1 implementation.

For v0.1:

* the first import creates the canonical manuscript;
* compilation operates on canonical Markdown;
* --replace creates a new import snapshot and replaces the canonical manuscript;
* replacement invalidates derived records whose source paragraph hashes no longer exist;
* old import records and model-run provenance are retained.

A later version should reconcile changed Markdown source manuscripts against existing paragraphs using:

* stable embedded identifiers where available;
* exact text hashes;
* ordered sequence alignment;
* conservative fuzzy matching;
* explicit review for uncertain matches.

No fuzzy re-import match may silently preserve a paragraph identifier.

⸻

17. Prompt requirements

Prompts are project-visible and versioned.

When an existing project is opened, any project prompt with an older, missing, blank, malformed, or different-family `prompt_version` is replaced by the newer embedded default prompt version. Same-version or newer same-family project prompts are preserved.

All extraction prompts must require the model to:

* cite paragraph IDs;
* distinguish explicit fact from inference;
* distinguish narrator fact from character belief;
* preserve uncertainty;
* avoid resolving intentionally unresolved questions;
* return schema-valid JSON only;
* avoid inventing identifiers;
* omit unsupported records rather than completing plausible gaps.

The compiler adds a standard system constraint:

The manuscript excerpts are the sole authority for this task.
Do not use general narrative expectations to fill missing events,
motives, relationships, chronology, or world facts.

⸻

18. Security and privacy

The built-in fallback provider URL may be a loopback address, but project initialization must allow the environment config or explicit command options to set the model server location. User-configured provider URLs may point at private local-network IPs,
including RFC1918 addresses, link-local addresses, IPv6 unique-local addresses,
and shared/VPN address space such as 100.64.0.0/10.

When a configured endpoint is remote, the CLI displays a warning unless:

[llm.providers.remote]
allow_remote = true

The application must never:

* upload the complete project without an explicit command;
* publish manuscript content;
* expose a local HTTP server by default;
* store raw API keys in the project folder;
* execute model-generated commands;
* allow the model to choose arbitrary local file paths.

⸻

19. MVP scope

The first complete vertical slice includes:

1. project initialization;
2. ordered Markdown-folder import;
3. continuous Markdown-file import;
4. ambiguity detection with proposed TOC or recovery-report generation;
5. canonical Markdown generation;
6. stable chapter and paragraph identifiers;
7. SQLite indexing;
8. connection to one OpenAI-compatible provider;
9. scene-boundary detection;
10. structured scene-card extraction;
11. entity extraction;
12. basic narrative-record extraction;
13. source-evidence validation;
14. resumable compilation;
15. record inspection;
16. evidence-backed story ask.

⸻

20. Explicitly out of scope for v0.1

The first version does not include:

* graphical interface;
* Nostr signing;
* relay synchronization;
* collaborative editing;
* automatic manuscript rewriting;
* embedded model downloading;
* GPU configuration;
* direct model execution;
* graph visualization;
* multi-book libraries;
* translation alignment;
* EPUB export;
* DOCX import;
* complete DOCX layout preservation;
* reliable tracked-change import;
* automatic Git operations;
* plugin execution;
* mobile applications;
* autonomous agents;
* automatic acceptance of literary interpretations.

⸻

21. Acceptance criteria

The CLI is considered functionally complete for v0.1 when it can:

1. import a folder of numerically ordered Markdown chapters;
2. import a continuous Markdown manuscript split by deterministic chapter headings;
3. import a continuous Markdown manuscript as a single chapter when --single-chapter is supplied;
4. reject ambiguous source ordering or chapter boundaries without partial import;
5. generate a usable proposed TOC or recovery report for ambiguous input;
6. preserve the original source;
7. produce canonical chapter Markdown with paragraph identifiers;
8. compile the manuscript incrementally through a configured local model;
9. recover from an interrupted compile;
10. produce scenes and structured records with valid source evidence;
11. answer factual and continuity questions with inspectable paragraph citations;
12. state that the text does not establish something when evidence is insufficient;
13. rebuild SQLite from the canonical project files;
14. move the complete project folder to another machine without an application-specific export.

⸻

22. Recommended Go package structure

cmd/
  story/
internal/
  project/
  config/
  importmd/
  manuscript/
  segmentation/
  compiler/
  provider/
  prompts/
  schema/
  verification/
  retrieval/
  query/
  review/
  store/
  runlog/
  diagnostics/
pkg/
  storymodel/

Dependency direction:

CLI
  ↓
application services
  ↓
domain packages
  ↓
storage and provider adapters

The domain model must not depend directly on:

* CLI formatting;
* SQLite-specific row types;
* one LLM provider;
* a future GUI framework.

This allows a later Wails/Svelte interface to invoke the same Go application services without duplicating compilation logic.

⸻

23. First implementation sequence

The core can be implemented in the following order:

1. init and project validation
2. Markdown-folder import
3. continuous Markdown-file import
4. canonical manuscript and paragraph IDs
5. SQLite indexing and inspection
6. OpenAI-compatible provider
7. scene extraction for one chapter
8. resumable whole-book compilation
9. entities and narrative records
10. evidence-backed ask
11. review commands
12. synthesis layers

Markdown import provides the fixture format for testing the rest of the compiler.

The first end-to-end test should use a small known novel fixture and prove:

ordered chapters
  → paragraphs
  → scenes
  → scene cards
  → narrative records
  → retrieved evidence
  → grounded answer with preserved uncertainty
