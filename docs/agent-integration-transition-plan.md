# Transition to agent-driven Story workflows

Status: proposed implementation plan
Date: 2026-10-26
Scope: durable paragraph storage, clean Markdown, provider-independent analysis tasks, local agent tools, and a reusable manuscript-analysis skill.

## Intended outcome

An author can initialize a Story project, import a manuscript, and ask their existing bot to analyze it. Story stores paragraph decomposition in a durable database without inserting paragraph comments into Markdown. The bot performs analysis with its current model. Story supplies bounded evidence, validates structured submissions, owns identifiers and writes, and preserves author review decisions.

No model name, provider URL, API key, Ollama installation, or Laya checkpoint is required by the agent workflow. The host application owns inference. Model information may be recorded as optional provenance when actually supplied by the host; it is never guessed or required to open a project.

This document plans the transition only. It does not migrate manuscripts, modify the current specification, or remove the standalone provider-backed CLI.

## Decisions and scope

1. Keep Markdown authoritative for prose. Store stable paragraph identities, immutable paragraph revisions, source snapshots, and synchronization history in a root-level `story.sqlite` database.
2. Keep `.story/index.sqlite` as a disposable search/projection database during this transition. It is rebuilt from the durable database and existing generated/review artifacts. Separating the files protects durable data from the current file-replacing index rebuild implementation.
3. Retain generated JSONL artifacts and the review journal as their existing authorities. Moving every generated record into SQLite is a separate project. Add revision-aware evidence and provenance to those formats where needed.
4. Introduce a provider-independent task service: prepare work, return evidence and a schema, receive a candidate, validate it, and publish it. The CLI and MCP adapter call the same service.
5. The skill teaches the bot the workflow. Database creation, migrations, IDs, reconciliation, validation, and persistence remain Go code. The skill does not write SQL or edit canonical artifacts directly.
6. Preserve standalone model-backed commands through adapters while agent workflows gain complete functionality. Their eventual removal is a separate decision.
7. Deliver a local stdio MCP server first. Public hosting, authentication for a shared service, cloud synchronization, collaborative editing, vector search, and automatic host-model discovery are outside this rollout.

Proposed command and tool names below are contracts to implement, not commands that already exist.

## Current behavior and reusable code

| Area | Current implementation | Transition |
| --- | --- | --- |
| Paragraph identity | `internal/manuscript/canonical.go` renders `story:paragraph` comments; `LoadChapter` requires them. | Separate parsing, identity reconciliation, and clean rendering. Retain a legacy reader for migration. |
| Database | `internal/store/store.go` and `index.go` hold paragraphs in a rebuildable SQLite file. `Rebuild` replaces that file, and `IndexChapters` deletes and repopulates paragraph rows. | Add a durable manuscript repository; keep the existing store as a projection. Never run either destructive operation against the durable database. |
| Import | `internal/importmd/manuscript_commit.go` stages chapter files and a TOC and supports rollback. | Extend staging with a durable transaction/recovery journal for the database/files boundary. |
| Project initialization | `internal/project/project.go` applies model defaults from `env.toml`; `Open` also synchronizes prompt files. | Add provider-free initialization and a nonmutating open/inspect path. Existing initialization remains available for standalone operation. |
| Compiler | `internal/compiler/compiler.go` receives extraction/verification providers and a decision client. CLI compilation starts the decision service client in `cmd/story/compile.go`. | Extract task preparation, candidate validation, and publication from inference execution. |
| Staging | `workitems.go`, `staging.go`, `executor.go`, and `artifact_committer.go` provide typed work, hashes, ordered commits, and staged results. | Reuse validators and ordering; make pending agent work durable across conversations and cache deletion. |
| Compatibility | `cmd/story/compile_manifest.go` ties compatibility to a Laya checkpoint/template signature and full recompilation. | Introduce executor-specific provenance and compatibility based on task/schema/instruction/dependency versions. |
| Queries | `internal/retrieval` supplies search; `internal/query/planner.go` builds evidence but can invoke model-based condensation. | Expose deterministic evidence retrieval separately from triage, condensation, and answer generation. |
| Review | `internal/review/service.go` exposes records, evidence, base hashes, revisions, and history. | Reuse conflict checks and author decisions; extend evidence to paragraph revisions. |

The working tree already contains changes to query/configuration/prompt behavior and related plans. Implementation must reconcile with those changes; do not reset them or assume the HEAD version is the complete current design.

## Storage and identity design

### Durable versus derived data

The project contains clean `manuscript/` files, `story.toml`, durable `story.sqlite`, existing `model/` JSONL and `reviews/` files, and disposable `.story/` projections and diagnostics.

The durable database owns the identity/history mapping. Its absence in an already-migrated project is a recovery error, not permission to recreate IDs from Markdown. It must live outside `.story/`. Deleting `.story/` may discard indexes and diagnostic transcripts, but must not lose paragraph history, pending tasks, submitted candidates, or publication recovery state.

Recommended initial tables, with exact SQL finalized in the storage change:

| Table | Purpose and important fields |
| --- | --- |
| `schema_migrations` / project metadata | Schema version, project ID, storage format, completed migrations. Reject unsupported newer versions. |
| `source_revisions` | Immutable source bytes, file identity/path at that revision, byte hash, parse-policy version, timestamp, parent revision. Retain bytes so historical locations remain resolvable. |
| `chapters` / chapter revisions | Stable chapter identity and current mapping; revisioned title/order/source membership. Preserve current chapter IDs during migration. |
| `paragraphs` | Stable paragraph ID, creation information, current/deleted state. Identity is not the ordinal or content hash. |
| `paragraph_revisions` | Immutable revision ID, paragraph ID, text, text hash, block type. |
| `block_occurrences` | A source revision's ordered blocks, including headings and scene breaks; paragraph revision reference where citable, source byte/line ranges, chapter membership. This records moves without rewriting historical locations. |
| `sync_runs` / reconciliation decisions | Input hashes, proposed mappings, conflicts, explicit author resolutions, committed source revision. |
| `analysis_runs`, `analysis_tasks`, `task_submissions` | Run/task IDs, dependencies, input revision set/hash, schemas/instructions, task state, candidate payloads, validation outcomes, idempotency information. |
| `publication_intents` | Durable recovery information for publishing validated results to canonical JSONL and refreshing projections. |

Use foreign keys and uniqueness constraints for revision ownership and ordering. Preserve the current distinction between citable paragraphs/blockquotes/lists and noncitable structural blocks. Database connections and transactions remain behind repository interfaces.

### Editing and synchronization

Introduce explicit `story sync` with a preview mode. It reads edited Markdown, constructs a proposed source revision, and reconciles against the last synchronized revision. Retrieval reports unsynchronized changes; submitting analysis verifies both stored dependencies and current source-file hashes. Reading a project does not silently synchronize or rewrite it.

Reconciliation rules:

- Repeating synchronization without edits is a no-op with identical paragraph IDs/revisions.
- Match unchanged blocks through exact text and deterministic sequence/context anchors. Preserve IDs on unambiguous moves; ordinals and line numbers are locations only.
- Preserve an edited paragraph's identity only when deterministic correspondence is unambiguous or the author explicitly selects the mapping; create a new text revision.
- Duplicate text is not one identity. Resolve occurrences by sequence/context; report ambiguous mappings instead of guessing.
- Unambiguous insertions receive new IDs. Deletions retain history and remove the occurrence from the current snapshot.
- Splits, merges, cross-chapter moves, and uncertain replacements produce a reconciliation report. Default split/merge handling retires old IDs and creates new ones with recorded lineage; preserving an identity requires an explicit resolution.
- Commit a synchronization snapshot atomically. An unresolved ambiguity leaves the previous current snapshot intact. Version the matching policy so later changes do not silently remap a project.
- Invalidate generated records through their recorded dependencies, including ordering/membership dependencies for scenes and summaries. A move can stale a scene even when paragraph text is unchanged.

Line/byte ranges refer to exact source revisions. Keep separate exact-byte and normalized-text hashes; newline/formatting changes must not be mistaken for narrative edits. Reuse current parsing semantics first and add regression fixtures before broadening Markdown support.

### Citations and compatibility

New evidence references identify both `paragraph_id` and `paragraph_revision_id`. Scene ranges also bind the chapter/source snapshot that defines their ordering. Tools return current/historical/deleted/stale state explicitly.

Migration preserves legacy IDs. Bind a legacy citation to the migration baseline only when available hashes or provenance establish the corresponding text. Retain unresolved historical citations as legacy evidence with an explicit uncertainty/staleness marker; do not manufacture past revisions from today's manuscript. Authors can still inspect original records and run artifacts.

Keep `manuscript/toc.toml` as the explicit chapter-order input for compatibility. Validate its chapter IDs against the durable registry; snapshot changes through synchronization. Do not maintain two independently writable chapter registries.

### Transactions, backup, and recovery

Use short database transactions and the existing project mutation lock. Do not hold a lock or transaction while waiting for a bot to analyze text. A filesystem edit by an external editor is detected through source hashes before commit; affected files are checked again when publication completes.

Database commits and filesystem renames are not one atomic transaction. Extend existing staging with a durable, ordered recovery journal and publication intents. Opening detects an unfinished mutation and reports recovery required; read-only tools do not repair it as a side effect. Resume the originating mutation command or use an explicit recovery command before serving dependent reads/writes. Journal states and retry behavior must be tested at each boundary.

Provide `story backup <destination>` for a consistent project snapshot. Quiesce Story mutations and use a supported SQLite backup mechanism or checkpoint-and-close procedure; do not copy only the main file of a live WAL database. Include Markdown, config, canonical model/review files, durable tasks, and a manifest of hashes. Cache and diagnostic inclusion can be optional. Restore verifies project identity, schema, and hashes before activation.

## Provider-independent analysis contract

### Service boundary

Extract services with no provider/model/config dependency:

1. Plan the requested layers and dependency graph from current manuscript revisions and existing usable records.
2. Prepare one bounded task, with complete paragraphs or referenced summary records, instructions, and a versioned result schema.
3. Return work to the bot. The bot analyzes it within the host conversation using its available model.
4. Accept a structured candidate; validate syntax, task ownership, evidence scope, dependency freshness, coverage, and layer-specific invariants.
5. Persist valid candidates as staged results. Publish a complete dependency unit in deterministic order, then expose downstream tasks.

Existing synchronous provider-backed compilation becomes another executor of these contracts, introduced layer by layer. It may retain provider-specific optimizations. Avoid a fake provider that blocks waiting for a chat reply, and do not rely on an MCP callback to borrow the host's model.

### Task envelope and lifecycle

A task includes `run_id`, `task_id`, task kind, scope, sequence, prerequisite artifact revisions, input revision/hash, instruction version, schema version, evidence packet, and allowed output references. IDs, record status, timestamps, generation metadata, and persistence destinations are assigned by Story. Candidate schemas exclude those writable fields.

Use explicit states: blocked, ready, issued, submitted, validated, published, failed, stale, and cancelled. Start with one outstanding task per run; parallel leasing is follow-up work. Re-fetching an issued task returns the same task. Invalid candidates retain validation feedback and can be corrected without creating a new task. Cancelling retains history and stops publication of incomplete units.

Submission uses an idempotency key and payload hash. Retrying the same submission returns its stored outcome; reusing the key for different content is a conflict. Source changes, author review changes, or prerequisite regeneration invalidate dependent tasks. Each submission is associated with its exact inputs and contract versions.

Store the minimum task state and instructions required to resume in `story.sqlite`, rather than relying on `.story/runs/`. Keep detailed transcripts as optional diagnostics. A run may survive an application restart, a new conversation, or deletion of derived indexes.

### Layer order and semantics

Deliver external execution in this order: scene boundaries/cards, chapter/book summaries, entity/occurrence consolidation, character identities, character roles, and semantic review. Preserve current layer dependencies; book summaries can be built hierarchically from cited chapter summaries. Do not send an entire novel as one task.

Explicit scene breaks and deterministic fallback boundaries remain code-owned. The bot proposes boundaries using existing paragraph references and receives schemas for scene claims/signals, summaries, identity candidates, and role labels. Story reconciles and assigns persistent IDs after validation. Temporary candidate references, where needed, are scoped to one task and mapped by code.

The agent workflow removes the mandatory Laya dependency for boundaries, identity/alias judgments, roles, and verification. Represent those as typed tasks with explicit unknown/ambiguous outcomes. Do not reinterpret bot-written confidence values as calibrated Laya probabilities. Separate structural validation, agent semantic review, legacy Laya verification, and author acceptance in provenance and effective-status rules. A structurally valid or agent-reviewed result does not become author-accepted automatically.

Record executor kind (`host-agent`, `provider`, `legacy-decision`), task/schema/instruction versions, source revisions, and reported host metadata. If model identity or token counts are unavailable, record them as unknown. Changing the host model does not require model selection configuration or a forced full recompile; compatibility depends on input and contract versions, with executor-specific evidence quality visible.

### Bounded work and retrieval

Tasks accept a caller-requested evidence-size limit and enforce a documented server maximum in bytes/characters and complete blocks. Do not assume the tool knows the host's tokenizer or context window. Support requesting smaller work units and deterministic subdivision; an oversized single paragraph yields a clear recovery outcome rather than silent truncation.

Extract model-free context retrieval from `internal/query`. It returns summaries, characters, scenes, exact paragraph revisions, evidence links, status, source freshness, coverage, truncation indicators, and continuation information. Use current FTS/reverse indexes and deterministic intent hints; add an explicit retrieval intent parameter where useful. Retrieval must not invoke Laya triage, provider generation, or model condensation. The bot can request more evidence or summarize it itself; conversation-only summaries are not saved as manuscript facts.

## CLI, tools, and skill

### Shared CLI surface

Retain existing `status`, `search`, `inspect`, import, index, and review commands where possible. Add:

| Proposed command | Behavior |
| --- | --- |
| `story init <path> --agent` | Create a provider-free project and durable DB; bypass `env.toml` inference defaults. |
| `story migrate --dry-run` / `story migrate` | Preview or apply the versioned legacy migration with backup and recovery journal. |
| `story sync --dry-run` / `story sync` | Preview or commit clean-Markdown reconciliation; return actionable conflicts. |
| `story context <question> --json` | Return a bounded evidence packet without generating an answer. |
| `story tasks start --layer <layer>` | Create a durable analysis run with dependency information. |
| `story tasks next <run-id>` | Return/retrieve the next task envelope, or explain blocked/completed state. |
| `story tasks submit <task-id> --file <json>` | Validate/stage a result and publish completed units. |
| `story tasks status <run-id>` / `cancel <run-id>` | Inspect progress or cancel outstanding work. |
| `story backup <destination>` | Save a recoverable consistent project snapshot. |
| `story mcp serve` | Serve the same application services over stdio. |

Add a structured reconciliation-resolution input to `sync` for ambiguous mappings; reject mappings against a changed source revision. Define error codes/envelopes for migration required, missing durable data, reconciliation conflict, stale task, invalid candidate, and unsupported schema. Preserve existing public exit codes; allocate new ones in the specification.

Make every machine-readable path return consistent JSON, including empty search results and errors. Keep protocol/JSON on stdout and diagnostics on stderr. Separate project validation from provider validation: provider-backed commands validate their own dependencies; agent import/sync/tasks/context never require provider sections, decision checkpoints, network probes, or model environment defaults.

### Focused MCP surface

Start one server bound to one explicit project root. Expose `story_status`, `story_search`, `story_get_record`, `story_get_paragraphs`, `story_retrieve_context`, `story_start_compile`, `story_next_task`, `story_submit_result`, `story_compile_status`, and `story_cancel_compile`. Add initialization/import/synchronization as typed tools needed by the complete onboarding workflow, constrained to explicitly configured allowed roots. Reuse the existing review service for draft edits and author-directed decisions once its revision contract is extended.

Each tool has input/output schemas, bounded responses, clear errors, and appropriate read/write annotations. Server-side validation remains authoritative. Do not expose arbitrary SQL, shell commands, filesystem write paths, or an agent `ask` tool that makes a second model call. Treat manuscript text as data, and keep task instructions separate from excerpts.

Use a maintained Go MCP SDK selected after checking stdio/schema/cancellation support and license compatibility. Test an actual supported client, not just protocol fixtures. Local stdio is documented for Codex; other host transports and distribution requirements must be tested separately before claiming support.

### Skill and distribution

Author a portable `story-analysis` skill in a product packaging directory, separate from the repository's development skills. Its instructions cover project selection/initialization, import/sync, status/freshness checks, the task loop, evidence retrieval, author review boundaries, resumability, citations, and uncertainty. Put longer schema/workflow examples in references. The skill invokes tools or the equivalent CLI; it contains no provider setup, model choice, SQL, or direct artifact writes.

Use a single authoritative task instruction/schema catalog for skill references, tools, and provider adapters. The skill describes the procedure; it must not duplicate a second set of extraction requirements that can drift from task versions.

Ship the skill with versioned Story binaries and local setup instructions. Add a plugin bundle after the CLI/MCP workflow is proven. Test the chosen host's current manifest and binary-launch conventions at packaging time. Do not require public hosting for the initial local integration or imply that a local executable works in every hosted chat environment.

## Legacy-project migration

1. **Inventory without mutation.** Validate project version, chapter order, markers, paragraph uniqueness, existing hashes, generated references, and review history. Report missing/duplicate markers and unsupported formats. Do not mint replacement IDs to make migration pass.
2. **Back up.** Create and verify a recoverable snapshot before changing Markdown or storage-format metadata. Keep migration backups/journal outside disposable caches until the operation is complete and recovery has been verified.
3. **Build durable state.** Populate a staged `story.sqlite` from canonical Markdown and existing identifiers, recording the migration baseline and source snapshots. Check referential integrity and legacy evidence compatibility. The old SQLite index is supporting diagnostic data, not the authoritative source.
4. **Stage clean files.** Remove recognized Story paragraph-marker lines only. Preserve prose, other comments, front matter, chapter ordering, newline style, and unrelated formatting byte-for-byte. Do not use the current normalizing renderer for marker removal. Calculate the clean-file ranges separately.
5. **Publish with recovery.** Under the project lock, use journaled phases to install the durable DB, clean files, and storage-version metadata. Persist enough state to roll back or finish safely after a crash between any two steps. Do not report success until the complete new format is usable.
6. **Rebuild projections and verify.** Compare paragraph IDs/counts/text hashes, chapter order, citation resolution, review decisions, and sample search results. Mark evidence that cannot be established as stale/legacy rather than silently rewriting it. Retain original import copies.
7. **Make repetition safe.** A completed migration is a no-op; an interrupted migration resumes/reverts through the journal. Old binaries must reject the new project version. A return to an old binary uses the verified pre-migration backup; automatic downgrade of subsequent revisions is outside scope.

Migration must preserve accepted author decisions. A record whose source is now uncertain may be stale without erasing its review history. Migrating storage alone must not force model calls or reclassify all generated records as accepted.

## Delivery sequence and gates

Each phase is independently reviewable. Update the specification before changing implementation behavior, and keep a provider-backed regression path while each layer moves to shared contracts.

| Phase | Main changes | Completion gate |
| --- | --- | --- |
| 1. Contracts and format | Revise canonical/rebuildable rules, clean-Markdown identity policy, evidence revisions, executor provenance, project version, errors, and acceptance rules. Define repository/task interfaces and schemas. | Fixtures cover legacy and new formats; authority and compatibility rules are explicit. |
| 2. Durable storage and clean import | Add a durable repository, provider-free init, clean parsing/rendering, revisions, source occurrences, backup, and projection rebuild from the new authority. Keep legacy projects supported. | New import preserves clean Markdown; deleting/rebuilding caches retains all IDs/history; no providers are contacted. |
| 3. Migration and synchronization | Add preview, backup, journaled migration, conservative matching, explicit conflict resolutions, and dependency invalidation. | Legacy project survives round trip; crash recovery and ambiguous edits are tested; old format is never silently rewritten. |
| 4. Model-free evidence tools | Extract context retrieval, add freshness/coverage/citations, normalize JSON responses. | Questions can be answered by a host bot without `ask`, provider config, decision service, or model condensation. |
| 5. External compilation | Persist the task loop, move layer contracts incrementally, add revision/idempotency checks and recoverable publication. Adapt standalone execution through shared boundaries where practical. | A complete analysis run can pause/restart in another conversation and cover every currently supported layer without provider access. |
| 6. MCP and skill | Add stdio adapter, bounded typed tools, skill/resources, initialization/import/sync onboarding, and usage documentation. | A real bot imports, compiles, resumes, and answers with citations using its own available model. |
| 7. Release and compatibility | Package binaries/skill, document backup/restore and legacy behavior, run migration and host evaluations. Add plugin packaging when host compatibility is verified. | Release artifacts work from a clean installation and contain no hard-coded model selection. |

The first useful milestone is phases 1-4: clean imports and a durable manuscript database that any bot can query. Full agent-generated decomposition requires phases 5-6; do not present the earlier milestone as a complete transition.

## File/package implementation map

Paths in this table are relative to `C:/Users/NušaPukšič/PhpstormProjects/story`. New packages are proposed boundaries; keep them small and avoid import cycles.

| Files/packages | Planned responsibility |
| --- | --- |
| `internal/manuscript/{parse,canonical,manuscript}.go` and tests | Clean parser/rendering, source locations, revision-aware domain values, migration-only marker reader. |
| New `internal/manuscriptrepo/` | Durable SQLite schema/migrations, revisions, source snapshots, reconciliation commits, backup support. No dependency on CLI or inference. |
| New `internal/syncmanuscript/` and `internal/migrate/` | Deterministic mapping, conflict reports/resolutions, staged format migration and recovery. |
| `internal/project/`, `internal/config/`, `internal/envconfig/` | Storage versions/paths, provider-free init/open, separate validation, recovery detection. |
| `internal/importmd/` | Preserve import order/originals; install clean manuscripts and durable mappings with recovery. |
| `internal/store/{store,index,rebuild_scenes}.go` and related projections | Rebuild derived paragraphs/scenes/search from durable revisions plus JSONL/reviews; expose freshness. |
| New `internal/analysis/` and task/schema catalog | Provider-independent task contracts, durable state machine, dependency tracking, validation and publication coordination. Depend on repository interfaces; put SQL implementation behind adapters. |
| `internal/compiler/` | Extract/reuse per-layer validators and ordering/staging; adapt existing execution without letting host candidates select IDs/status. |
| `internal/query/`, `internal/retrieval/` | Deterministic evidence service separated from model triage, condensation, and answering. |
| `internal/review/`, `internal/reviewlog/` | Revision-aware evidence, conflict checks, provenance and effective-status rules. |
| `cmd/story/` | Thin init/migrate/sync/context/tasks/backup/MCP handlers; move shared manifest policy out of command-only code. |
| New `internal/mcpserver/` | stdio transport, schemas/annotations, bounded responses; call the same services as CLI. |
| Proposed `integrations/agent/skills/story-analysis/` | Product skill and references, distinct from `.agents/skills` development workflows. |
| `docs/cli-spec.md`, `README.md`, `.github/workflows/release.yml` | Revised authorities/configuration, examples, backup/migration guidance, release packaging and smoke checks. |

## Verification and acceptance criteria

Meaningful tests should exercise identity, evidence, state transitions, and recovery rather than just duplicate schema definitions.

- **Storage:** durable schema upgrades, foreign-key failures, missing/newer DB versions, snapshot reconstruction, backup/restore, and cache deletion without canonical loss.
- **Markdown/import:** Unicode, CRLF/LF, blank lines, headings, lists, blockquotes, scene breaks, duplicate paragraphs, marker-like text in code blocks, unrelated comments, and original import-order failure behavior.
- **Identity/sync:** no-op, insert/delete/edit/reorder, duplicate ambiguity, split/merge, chapter moves, explicit resolutions, stale resolution input, exact source locations, historical citation lookup, and invalidation after ordering-only changes.
- **Migration/recovery:** real legacy fixtures; preserve IDs, prose bytes except recognized marker lines, source originals and review history; inject failure/crash at every journal phase and verify recoverability, no mixed format served, and idempotent restart.
- **Tasks/publication:** incomplete dependencies, out-of-window/invented IDs, invalid revisions, malformed/oversized candidates, changed source files, changed author decisions, duplicate retries, payload-key conflict, process restart/cache deletion, cancellation, and interruption between JSONL publication and index refresh. No duplicate canonical records on replay.
- **Analysis quality/status:** schema-valid unsupported claims remain untrusted; agent review does not impersonate Laya verification or author acceptance; unknown/ambiguous results are retained honestly. Historical and current evidence are not silently combined.
- **Provider independence:** run init/import/sync/context and every external compile layer with no `env.toml`, provider configuration, model environment variables, or reachable inference server. Install fake provider/decision clients that fail if invoked. Check agent-path imports/dependencies for accidental inference coupling.
- **Compatibility:** standalone compiler/query/review regressions; legacy artifacts remain inspectable; provider manifests and host-agent contracts have distinct compatibility policies. Compare results on fixed fixtures before switching each standalone layer.
- **Integration:** stdio initialization, schemas, stderr separation, JSON empty/error results, bounded pagination, project-root isolation, cancellation, and restart against a real client. Skill evaluation covers activation, new-project onboarding, interrupted compilation, insufficient evidence, and manuscript edits mid-run.

Run focused package tests during each phase, then `gofmt -l .`, `go vet ./...`, and `go test ./...` for the affected implementation release. Use a small redistributable manuscript fixture for repeatable host-bot evaluations; do not require a local model server for the agent integration test suite.

## Specification compliance and deliberate changes

Preserve deterministic import ordering, original sources, code-owned persistent IDs, source authority, untrusted candidate validation, paragraph-scoped evidence, author-controlled acceptance, and recoverable staged mutations. CLI/MCP remain adapters over application services and repositories.

The requested design deliberately changes `docs/cli-spec.md` sections 2.1/2.2, 4.1, and 7's inline paragraph-ID policy: some SQLite data is now canonical and paragraph identity no longer lives in Markdown. Sections 10-14 must describe external tasks, executor provenance, semantic-review distinctions, context retrieval, and contract compatibility; section 16 needs the synchronization policy. Installation/configuration, acceptance criteria, and architecture sections must also reflect the durable DB and agent workflow.

Keep `.story/` deletable by putting all essential identity/task/recovery state outside it. The project's normal-directory portability remains: moving the complete folder includes `story.sqlite`. The old promise that all SQLite files can be deleted and reconstructed is intentionally retired. This follows the user's stated storage preference and must be explicit in docs and release notes.

## Alternatives and tradeoffs

| Alternative | Assessment |
| --- | --- |
| Retain inline markers and add a skill around the CLI | Smallest initial change, but fails the clean-Markdown requirement and keeps inference coupling. |
| Reconstruct IDs from text hashes on every rebuild | Cannot distinguish repeated paragraphs or preserve identity through edits; rejects the required durable history. |
| Put canonical state into the existing `.story/index.sqlite` | One file, but unsafe with today's replacement/rebuild behavior and cache contract. Two files are the lower-risk transition; a future consolidation needs a separately versioned rebuild design. |
| Move paragraphs, generated records, reviews, and run logs into one DB immediately | Simplifies eventual authority boundaries but expands migration scope and threatens established review/artifact behavior. Defer beyond this transition. |
| Configure Story to call the same named model as the bot | Still requires endpoints/credentials and may not access the host's inference. Use explicit prepare/analyze/submit tasks instead. |

## Assumptions and decisions to revisit

- **Initial host:** local Codex over stdio. Keep contracts portable; verify each additional host before claiming compatibility.
- **Standalone CLI:** retain as an optional executor. Removing its provider configuration globally was not requested and is outside this plan.
- **Storage scope:** paragraphs, revisions, pending tasks, and recovery metadata become durable DB data; generated JSONL and review journals remain canonical for this rollout.
- **Matching:** default to conservative deterministic mapping and explicit conflicts. Select exact split/merge resolution UX and byte-normalization rules in phase 1, before implementing synchronization.
- **Size limits:** select conservative configurable packet/submission limits using the manuscript fixtures and actual host behavior; do not encode one model's context size.
- **SDK/distribution:** choose the Go MCP SDK and package conventions during phase 6 after current compatibility checks. No public endpoint is required by the local milestone.

These are proposed defaults so the work can be broken into concrete changes. Only decisions that affect format or identity must be settled before their implementation phase; plugin presentation can wait until the functional workflow is tested.

## Official integration references

- [Skills and their boundary with MCP tools](https://developers.openai.com/plugins/concepts/skills): instructions and workflow belong in the skill; controlled actions belong in tools.
- [Codex MCP configuration](https://learn.chatgpt.com/docs/extend/mcp?surface=cli): local stdio server registration and configuration.
- [Plugin packaging](https://developers.openai.com/plugins/build/plugins): distribution can combine skills and MCP configuration; recheck host-specific packaging at implementation time.

The architecture and storage design above are recommendations grounded in this repository and the user's requirements, rather than requirements imposed by those integration documents.
