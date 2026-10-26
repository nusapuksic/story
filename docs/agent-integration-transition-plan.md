# Story v0.2: transition to agent-driven workflows

Status: proposed implementation plan
Date: 2026-10-26
Target release: v0.2.0
Scope: durable paragraph storage, clean Markdown, retirement of embedded Ollaya/provider execution, host-agent analysis tasks, local agent tools, and a reusable manuscript-analysis skill.

## Intended outcome

An author can initialize a Story project, import a manuscript, and ask their existing bot to analyze it. Story stores paragraph decomposition in a durable database without inserting paragraph comments into Markdown. The bot performs analysis with its current model. Story supplies bounded evidence, validates structured submissions, owns identifiers and writes, and preserves author review decisions.

No model name, provider URL, API key, Ollama/Ollaya installation, Laya checkpoint, or inference-provider configuration is required anywhere in the v0.2 workflow. The host application owns inference. Model information may be recorded as optional provenance when actually supplied by the host; it is never guessed or required to open a project. Story itself performs no inference requests, including localhost requests.

This document plans the transition only. It does not migrate manuscripts, modify the current specification, or remove code now. The runtime retirement described below is implementation work for v0.2.

## v0.2 release boundary

Treat this work as the v0.2 product transition, with an explicit v0.1-to-v0.2 project migration. The v0.2 onboarding flow uses the host bot for inference and keeps Markdown free of paragraph-ID comments. The recommended release scope retires embedded provider-backed execution, including Ollaya. Preserve historical artifacts and provenance rather than maintaining an additional live inference path in v0.2. This supersedes the earlier plan to keep standalone provider-backed execution as an optional executor.

The v0.2.0 release includes all of the following:

- Durable paragraph identities, revisions, and source mappings in `story.sqlite`, plus clean import and explicit synchronization.
- Previewable, backed-up, recoverable migration of v0.1 projects, preserving IDs and author decisions where their source relationship can be established.
- Model-free evidence retrieval and resumable external compilation for every currently supported analysis layer.
- Provider-free default initialization, project health checks, task execution, and release packaging; no Ollaya service, automatic provider fallback, or model readiness gate.
- Local stdio MCP tools and a shipped `story-analysis` skill that complete initialization, import, analysis, resume, and question-answering workflows.
- Backup/restore, revision-aware citations, validation, freshness/conflict handling, documentation, and release smoke tests.
- Scoped, dependency-driven compilation; explicit author-context records; immutable analysis alternatives with comparison/selection; a documented portable export; and coverage/freshness metadata on evidence responses.

Phases 1-4 are an internal milestone or a clearly labeled v0.2 prerelease; they do not satisfy the v0.2.0 release contract. Public plugin publication, hosted transports, collaborative editing, moving all generated artifacts into SQLite, and an independently maintained inference adapter are follow-up work. Retiring the built-in inference runtime is part of v0.2, not deferred cleanup.

Keep application version, project/storage format, database schema migrations, and task/schema/instruction versions separate. Use `v0.2.0` for the release tag and the existing build-version injection; select an explicit new project format in phase 1 rather than deriving storage compatibility from the executable's version string.

The existing release workflow builds tags matching `v*.*.*`. Extend its archives with the skill, agent setup instructions, and v0.1 migration/recovery guidance. Replace generic automated notes with v0.2 release notes explaining the durable DB and changed backup requirements. If prerelease tags are used, explicitly mark their GitHub releases as prereleases; the current workflow does not do so automatically. Publishing/tagging is a separate release action after all gates pass.

Do not assume existing v0.1 binaries reject a new project-format field: the current config validator does not check the version. Verify actual old-binary behavior on a disposable migrated fixture. Backport a format guard to a maintenance release where practical; require v0.2 for migrated projects and document rollback through the pre-migration backup. A new version field alone cannot retrofit rejection into old executables.

## Decisions and scope

1. Keep Markdown authoritative for prose. Store stable paragraph identities, immutable paragraph revisions, source snapshots, and synchronization history in a root-level `story.sqlite` database.
2. Keep `.story/index.sqlite` as a disposable search/projection database during this transition. It is rebuilt from the durable database and existing generated/review artifacts. Separating the files protects durable data from the current file-replacing index rebuild implementation.
3. Retain generated JSONL artifacts and the review journal as their existing authorities. Moving every generated record into SQLite is a separate project. Add revision-aware evidence and provenance to those formats where needed.
4. Introduce a provider-independent task service: prepare work, return evidence and a schema, receive a candidate, validate it, and publish it. The CLI and MCP adapter call the same service.
5. The skill teaches the bot the workflow. Database creation, migrations, IDs, reconciliation, validation, and persistence remain Go code. The skill does not write SQL or edit canonical artifacts directly.
6. Retire runtime Ollaya/Laya and OpenAI-compatible provider execution from the v0.2 CLI, MCP server, and shared services. Preserve legacy data readers; any future inference runner must be an explicitly installed external adapter using the same task protocol.
7. Deliver a local stdio MCP server first. Public hosting, authentication for a shared service, cloud synchronization, collaborative editing, vector search, and automatic host-model discovery are outside this rollout.
8. Build only requested analysis and its necessary prerequisites. Keep manuscript evidence, author intent, and bot interpretation distinguishable; preserve alternatives instead of overwriting them. Make the durable workspace exportable without a running bot or Story-specific database tooling.

Proposed command and tool names below are contracts to implement, not commands that already exist.

## Concrete product guidelines

These six guidelines are part of the v0.2 design and acceptance criteria. Implement their smallest useful forms; the advanced follow-ups listed below are outside v0.2.

### 1. Compile the requested scope and prerequisites

Add `story compile --plan --goal <goal> --chapter <id>` as a nonmutating plan operation. A plan identifies requested outputs, source scope, reusable fresh records, missing/stale prerequisites, proposed task kinds, and any required expansion beyond that scope. Use a fixed dependency registry over supported layers, not a bot-invented execution graph. Starting the same plan rechecks its dependency signature and source snapshot.

Provide a small goal catalog that maps to existing layers: `scene-analysis`, `chapter-summary`, `book-summary`, `character-map`, `role-analysis`, and `semantic-review`. Existing `--layer` remains a lower-level selection. Require a goal/layer or an explicit `--all` for the whole pipeline; plain `compile` returns goal choices without creating a run. Reuse explicit run IDs for resume rather than implicitly resuming whichever run happens to be latest.

The minimal dependency closure determines the run. Example: `scene-analysis` for `ch-0003` prepares that chapter's boundaries/cards; it does not create whole-book identities, roles, or summaries. A book summary can reuse fresh chapter summaries and request only missing/stale ones. When a scoped request genuinely needs book-level context, return `required_scope_expansion` with the affected chapters and reason; require the caller to explicitly request the expanded scope before scheduling it. An explicit `--all` supplies that scope. Do not silently widen a chapter-local request.

`story context` remains a read operation. It returns `missing_analysis` with suggested goal/scope values rather than silently compiling. The bot can then start work when doing so is within the user's request. Source or selected-context changes stale dependent records; requesting that output rebuilds only its affected dependency closure. `--force` refreshes the selected closure while preserving earlier candidates and author decisions.

V0.2 provides deterministic reuse/invalidation and preview of available work. Cost prediction, semantic query planning by another model, and automatically compiling all missing layers are outside scope.

### 2. Represent author knowledge separately

Add a canonical append-only `author/context.jsonl` journal with versioned, code-assigned entries. The initial kinds are `intent`, `world_rule`, `timeline_fact`, `identity_note`, and `editorial_question`; use one shared schema rather than five subsystems. Each event includes entry/revision IDs, parent revision, action (`create`, `revise`, `resolve`, `retire`), kind, statement, scope, creator origin (`author` or `agent-proposal`), and optional manuscript evidence. Scope can identify the book, a chapter, or existing entity/character references. Questions can be resolved by linking a note or analysis revision without deleting the original question.

Author declarations need no invented manuscript citations. An intent such as "Mara has not read the letter yet" is an author-context premise even if the draft contradicts it. A bot-inferred assertion is an analysis candidate; it is not an author declaration. A bot may save a context proposal, but applying it as author context requires explicit author instruction through the author/review service. Existing session authorization can supply that instruction; routine updates do not need repeated confirmation. Preserve the supplied authorization provenance without pretending the journal independently authenticates the human.

Retrieval exposes separate `manuscript_evidence`, `author_context`, and `analysis` collections, each with typed references and status. Support a `basis` parameter (`manuscript`, `author-context`, `both`), defaulting to manuscript evidence for factual recall. Author context never substitutes for paragraph support in manuscript-claim validation. If both disagree, return both with their origins; a bot may flag a conflict, while Story does not silently choose which narrative is correct.

Task contracts declare whether author context is permitted and snapshot the exact active context revisions they consume. Updating a consumed note stales dependent work; it does not rewrite prose, change paragraph identity, or stale unrelated factual extraction. The journal is included in backups and exports and projected into rebuildable indexes. Automatic world simulation, timeline solving, and a separate ontology editor are follow-up work.

### 3. Preserve and compare analysis alternatives

Persist each valid generated result as an immutable candidate revision in the existing canonical `model/` artifacts. A code-owned envelope includes a logical output key (for example, scene card plus scene ID), `candidate_id`, optional parent candidate, run/task IDs, input revision/signature, contract versions, payload hash, and provenance. Use immutable artifact keys for downstream citations and task dependencies. A retry of the identical submission does not create another candidate; an intentional alternate analysis does.

Add bounded list/show/compare operations and an explicit selection event in the versioned review journal. The first valid candidate can be the effective unreviewed proposal. Later candidates are visible alternatives until explicitly selected; selection changes the effective proposal without granting author acceptance. Preserve any accepted candidate and its decision history. A review action remains bound to the exact candidate/base hash and cannot automatically carry acceptance to a different candidate. Downstream work that needs a new effective selection is blocked with reason `selection_required`; storing an alternative is not reported as completing a refresh of the effective analysis.

Comparison returns a deterministic structural diff of content, cited evidence, source revisions, freshness, schema/instruction versions, review state, and known executor provenance. It makes no automatic "better model" judgment. A selected stale candidate remains inspectable but is excluded from current trusted evidence under normal freshness rules. Selecting a different candidate invalidates only outputs that depended on that selection; already-issued tasks fail their signature check if the change affects them.

Extend the existing `base_hash`/parent-revision conflict checks in `internal/reviewlog` and `internal/review`; do not let old "last JSONL record wins" projections bypass the explicit selection. Legacy records receive stable wrapper identities during migration without rewriting their raw provenance. V0.2 supports comparing two revisions and selecting an alternative. Branches, automatic merges, model rankings, and collaborative conflict resolution are outside scope.

### 4. Export the complete workspace in a documented format

Add a versioned portable directory export with `manifest.json`, clean Markdown/config/TOC, JSONL for durable chapter/paragraph/revision/source/task data, exact historical source snapshots, and canonical analysis, review, and author-context journals. The manifest records export format, project/storage versions, file hashes, and table/record counts. Document each record type, reference rule, and which resources are essential. Do not export only the current paragraphs: that would lose historical citations, alternatives, and pending work.

Use stable ordering and encoding for JSONL so repeated exports of unchanged state have identical data payloads; allow export-time metadata to vary separately. Preserve IDs, unknown legacy fields, candidate selections, and task idempotency information. Canonical source bytes must not be altered by JSONL normalization. The durable DB file is unnecessary for portable restoration; search indexes and optional diagnostic transcripts are excluded by default. Pin a consistent project snapshot under the existing mutation boundary, like backup.

Provide `story export <directory>`, `story export verify <directory>`, and `story export restore <directory> --into <new-empty-project>`. Verification checks versions, file hashes, referential integrity, counts, and required resources. Restore creates a new durable DB preserving all identities/history, then rebuilds projections; it refuses a nonempty destination and does not merge projects. It must also preserve issued tasks so a restored run can resume under the same freshness rules.

Keep `backup` for operational recovery and `export` for a documented, inspectable interchange representation. Test both separately. Exports can be version-controlled as text where useful; live SQLite conflict merging, redacted exports, cross-project merging, and automatic two-way export synchronization are follow-up work.

### 5. Return limits and coverage as data

Define one shared result-metadata contract for evidence tools and corresponding CLI JSON responses. It includes `project_id`, current source snapshot, requested and actually searched chapter scope, returned counts by record type, active author-context/analysis selection signatures where used, freshness, missing analysis/prerequisites, evidence-size limit, actual size, truncation flags/reasons, and a next cursor when more data exists. Empty results still carry this metadata.

Distinguish search coverage from narrative completeness: a keyword search can execute against every requested chapter while returning only a few matches. Report those as different facts. Bound/page scope lists as well as evidence text, and pin cursors to the source/index/selection signature. If that state changes, return a cursor-stale error with a fresh retrieval action instead of mixing snapshots.

Every returned paragraph, author note, and candidate has a typed revision reference and trust/freshness status. `missing_analysis` is an inventory fact, not proof that an answer is impossible. Surface unsynchronized Markdown explicitly. Return a specific budget error for an indivisible paragraph that exceeds the limit; never silently clip it and imply complete support. Non-evidence tools return operation-specific status rather than meaningless search-coverage fields.

The skill reads these fields before answering, requests another page or narrower scope when useful, identifies author intent as such, and communicates material evidence limits to the user. An empty or truncated search never becomes a definitive negative manuscript fact. V0.2 does not score semantic recall or infer exhaustive coverage from a successful FTS query.

### 6. Keep execution explicit and small

Use the existing finite layer registry, a durable run/task state machine, one outstanding task per run, serialized project mutations, and idempotent submissions. A `next` call returns an existing issued task or the next ready one; `submit` validates and advances dependent work synchronously within bounded operations. Status is read-only and reports whether the run needs a bot submission, a source sync, or an author resolution.

There are no autonomous workers, daemon queues, timers, hidden provider calls, automatic subagent spawning, or parallel task leases in v0.2. Invalid submissions return bounded validation feedback and leave the task available for correction; clients choose whether to retry. Preserve pause-by-inactivity, explicit cancellation, and process/conversation restart. Multiple connections can inspect a project; mutations use the same lock and revision checks, and cannot concurrently publish incompatible snapshots.

This restricts the implementation scope while retaining durable task progress. Parallel execution, retry schedulers, distributed locks, and general-purpose workflow graphs require a separate workload-based proposal.

## Current behavior and reusable code

| Area | Current implementation | Transition |
| --- | --- | --- |
| Paragraph identity | `internal/manuscript/canonical.go` renders `story:paragraph` comments; `LoadChapter` requires them. | Separate parsing, identity reconciliation, and clean rendering. Retain a legacy reader for migration. |
| Database | `internal/store/store.go` and `index.go` hold paragraphs in a rebuildable SQLite file. `Rebuild` replaces that file, and `IndexChapters` deletes and repopulates paragraph rows. | Add a durable manuscript repository; keep the existing store as a projection. Never run either destructive operation against the durable database. |
| Import | `internal/importmd/manuscript_commit.go` stages chapter files and a TOC and supports rollback. | Extend staging with a durable transaction/recovery journal for the database/files boundary. |
| Project initialization | `internal/project/project.go` applies model defaults from `env.toml`; `Open` also synchronizes prompt files. | Make ordinary initialization provider-free, stop loading inference defaults, and add a nonmutating open/inspect path. |
| Compiler | `internal/compiler/compiler.go` receives extraction/verification providers and a decision client. CLI compilation starts the decision service client in `cmd/story/compile.go`. | Extract task preparation, candidate validation, and publication from inference execution. |
| Staging | `workitems.go`, `staging.go`, `executor.go`, and `artifact_committer.go` provide typed work, hashes, ordered commits, and staged results. | Reuse validators and ordering; make pending agent work durable across conversations and cache deletion. |
| Compatibility | `cmd/story/compile_manifest.go` ties compatibility to a Laya checkpoint/template signature and full recompilation. | Introduce executor-specific provenance and compatibility based on task/schema/instruction/dependency versions. |
| Queries | `internal/retrieval` supplies search; `internal/query/planner.go` builds evidence but can invoke model-based condensation. | Expose deterministic evidence retrieval separately from triage, condensation, and answer generation. |
| Review | `internal/review/service.go` exposes records, evidence, base hashes, revisions, and history. | Reuse conflict checks and author decisions; extend evidence to paragraph revisions. |

The working tree already contains changes to query/configuration/prompt behavior and related plans. Implementation must reconcile with those changes; do not reset them or assume the HEAD version is the complete current design.

## Retire Ollaya and embedded inference

### Rationale and runtime policy

Ollaya was an experiment in using a separate decision model for bounded judgments. The existence of probability fields or fixed-choice responses does not establish a quality benefit for the new host-agent workflow. Carrying it forward requires a second service/checkpoint, readiness checks, special configuration, probability thresholds, fallbacks, and model-specific manifest compatibility. The user does not want that setup burden or even a provider requirement.

V0.2 therefore uses deterministic Story code plus the existing host bot. This is an architectural simplification, not a claim that an arbitrary host model is more accurate than Laya. Preserve the useful judgment questions, evidence rules, schemas, and test cases; retire the separate inference transport and checkpoint gates.

Required behavior:

- Ordinary `story init` creates a complete provider-free project. An `--agent` flag is unnecessary to avoid inference configuration; it may temporarily remain as a compatibility alias but is not the documented default path.
- New configuration contains project/manuscript/storage/task policy only. Do not emit `[llm]`, `[decision]`, model roles, base URLs, API-key environment names, inference timeouts, temperature, host-tokenizer settings, or embedding-provider settings. Keep evidence-size and deterministic decomposition controls where they are useful.
- Startup, open, status, doctor, migration, sync, indexing, retrieval, task preparation/submission, and MCP initialization never discover models, read provider credentials, ping endpoints, pull checkpoints, or require provider health.
- Inference and reasoning occur in the bot's conversation. Story issues work and receives results; it does not call the bot's model, borrow credentials, or invoke MCP sampling. A host may itself use a local or remote model without Story knowing its provider.
- Without a bot executing a task, parsing, import, search, inspection, backup, and deterministic structure remain available. Semantic work stays ready/issued with an actionable next step. Do not silently call another provider, fabricate missing analysis, or present queued work as a completed compile.
- Existing standalone provider execution can remain on the v0.1 maintenance line. A future adapter must use the public task/result contract, be separately installed and explicitly invoked, and introduce no core configuration or runtime dependency. Building that adapter is not a v0.2 gate.

### Replace each model dependency explicitly

| Existing dependency | V0.2 replacement | Required distinction |
| --- | --- | --- |
| `cmd/story/compile.go` creates a decision client and calls `CheckReady` before any compile. | Compile starts a durable task run; deterministic preparation executes in code. | A task run can be started and resumed without any inference endpoint. |
| Scene-boundary Laya judgments and text-model clarification. | Explicit breaks and deterministic rules first; bounded host tasks propose remaining boundaries using existing references. | Unknown/ambiguous is an allowed result; Story validates chapter bounds and coverage. |
| Entity/alias and character-identity pair decisions. | Host tasks return typed identity proposals with cited evidence; Story consolidates valid candidates and assigns IDs. | Keep uncertain identities separate; require author action for acceptance under the review policy. |
| Principal/role classification through a checkpoint. | Host tasks classify against versioned role labels with scene evidence. | Classification is an attributed interpretation, not a calibrated probability or author decision. |
| Claim-support/card-consistency verification. | Deterministic schema/reference checks plus a separate host semantic-review task when requested. | Reusing the same bot for review is not independent verification; expose the reviewer/provenance and uncertainty honestly. |
| Ask triage and bounded answers in `internal/query/bounded.go`. | Retrieve evidence deterministically and let the bot decide how to answer. | Missing evidence remains unknown; no threshold-based yes/no claim is inferred from missing results. |
| Provider-backed extraction, summaries, condensation, and discussion. | Versioned host tasks for persisted analysis; direct bot reasoning for answers and ephemeral condensation. | A conversational answer or digest is not automatically a canonical manuscript record. |
| Model/checkpoint health utilities and `env.toml` defaults. | Project health checks for format, durable DB, synchronization, indexes, task state, and recoverable operations. | Provider absence is neither an error nor a degraded project-health result. |
| Global checkpoint/template compile manifest. | Per-artifact/task contract and dependency signatures; retain the old manifest as legacy provenance. | Reading/migrating old results never requires reinstalling their model or forcing a full Laya compile. |

### Preserve provenance, change verification semantics

Keep legacy decision probabilities, checkpoint IDs, template versions, and audit records readable and unchanged. They describe how old results were produced. They do not become required fields of new host submissions, and migration does not relabel old results as newly verified.

New schemas use explicit outcomes such as supported, unsupported, ambiguous, and insufficient evidence, with references and uncertainty details appropriate to each task. Do not require the bot to invent probabilities, convert self-reported confidence into the existing Laya thresholds, or count a schema pass as semantic support. Deterministic validation proves shape/reference/freshness properties, not truth or literary interpretation.

Retain existing author acceptance and rejection history. The effective view combines source freshness, structural validity, semantic-review method/result, and author status without conflating them. Imported legacy verification is labeled with its original method; host semantic review is labeled as agent review. No new inference checkpoint is needed to inspect either. Revise review filters that currently depend on verified/accepted statuses so structurally valid generated candidates can be analyzed and reviewed without a hidden Laya prerequisite, while answers still expose their trust status.

### Configuration and command migration

Before removing legacy config types, add a compatibility reader that preserves original `[llm]`, `[decision]`, `[ask]`, and `[embeddings]` sections in the migration backup/report. Do not validate their endpoints or environment variables, and do not activate them in a migrated project. Move only still-useful evidence-budget/decomposition policy into versioned task settings; report retired keys and their disposition. Required task instructions remain versioned project resources, independent of endpoint configuration.

The public CLI remains useful as a deterministic toolset. In v0.2, explicitly scoped `story compile` requests start external work and return a run ID/status plus the next-task instruction; resume identifies a run explicitly. Plain `compile` returns goal choices without mutation, while `--all` requests the complete pipeline. Final output must distinguish semantic work pending, alternatives awaiting selection, and effective analysis published. Preserve `--layer`, chapter scope, and force semantics where applicable. `story tasks` exposes the complete loop to bots and scripts. Retire direct model-answering `story ask` and LLM health/configuration commands with a structured migration error directing users to `story context` plus their bot, or the v0.1 backup workflow. Do not silently reuse the old command name to return a different response type. Remove old commands from the skill and primary help; a small tombstone handler may provide the actionable error during v0.2.

Remove `env.toml` from default release archives and initialization. Revise README quickstart and project config examples so no model server, checkpoint install, provider choice, or API key appears before a user can import and analyze through their bot. Historical instructions can remain clearly marked in v0.1 documentation.

### Removal sequence and related plans

First extract pure validators, task schemas/instructions, and legacy record readers. Then replace CLI and application-service call sites; only afterwards delete unreachable inference transport code. Candidate retirement areas include runtime code in `internal/decision`, `internal/provider`, `internal/envconfig`, `internal/compiler/laya_*.go`, decision clarification/version gates, provider-bound query routing/condensation, and LLM doctor/config commands. Preserve data types or move them to a legacy compatibility package when generated artifacts/review history still need them. Do not delete a whole package solely because its name mentions a model.

Reuse provider-independent schemas, validators, and fixtures from `docs/structured-output-migration-plan.md`; its provider transport, capability probes, and model-server smoke tests are not prerequisites for v0.2. `docs/ask-triage-plan.md` is historical input for reasoning about question shapes, not a mandate to retain Ollaya triage. Keep experimental benchmarks and scripts as clearly labeled historical/developer material where useful; they must not run in the v0.2 build, health checks, normal CI gates, or installation flow.

Use baseline fixtures from the old engine to characterize behavior and preserve validation invariants while extracting code. The v0.2 release gate is evidence integrity and a completed host-task workflow, not byte-for-byte equality with model-specific outputs or an unproven promise of equivalent calibrated judgments. Evaluate semantic quality and uncertainty on representative manuscripts; report regressions and limits instead of adding back an implicit provider requirement.

## Storage and identity design

### Durable versus derived data

The project contains clean `manuscript/` files, `story.toml`, durable `story.sqlite`, canonical `model/` JSONL and `reviews/` files extended for candidate history/selection, the new canonical `author/context.jsonl` journal, and disposable `.story/` projections and diagnostics.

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
| `analysis_runs`, `analysis_tasks`, `task_submissions` | Run/task IDs, requested goal/scope, dependency plan/signature, exact source/author-context/selected-candidate inputs, schemas/instructions, task state, submitted payloads, validation outcomes, idempotency information. Published candidate revisions remain canonical in `model/`. |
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

Provide `story backup <destination>` for a consistent project snapshot. Quiesce Story mutations and use a supported SQLite backup mechanism or checkpoint-and-close procedure; do not copy only the main file of a live WAL database. Include Markdown, config, canonical model/review/author-context files, candidate selections, durable tasks, and a manifest of hashes. Cache and diagnostic inclusion can be optional. Restore verifies project identity, schema, and hashes before activation. Portable export uses the same snapshot boundary but serializes durable data into the documented interchange format; it is not a live SQLite file copy. Export/restore paths are project-relative within the package; reject traversal and do not reopen historical external source paths during restore.

## Provider-independent analysis contract

### Service boundary

Extract services with no provider/model/config dependency:

1. Plan the minimal requested goal/layer/scope closure from current manuscript revisions, explicit author-context policy, selected candidates, and usable fresh records. Return a nonmutating plan before starting work when requested.
2. Prepare one bounded task, with complete paragraphs or referenced summary records, instructions, and a versioned result schema.
3. Return work to the bot. The bot analyzes it within the host conversation using its available model.
4. Accept a structured candidate; validate syntax, task ownership, evidence scope, dependency freshness, coverage, and layer-specific invariants.
5. Persist valid candidates as staged results. Publish a complete dependency unit in deterministic order, then expose downstream tasks.

Replace synchronous provider-backed compilation with these contracts, layer by layer. Preserve pure validators and historical readers, not a second built-in inference executor. An optional future external runner can consume the same protocol without becoming a dependency of Story. Avoid a fake provider that blocks waiting for a chat reply, and do not rely on an MCP callback to borrow the host's model.

### Task envelope and lifecycle

A task includes `run_id`, `task_id`, task kind, requested/effective scope, sequence, prerequisite candidate revisions, consumed author-context revisions, input revision/hash, plan signature, instruction version, schema version, evidence packet/coverage metadata, and allowed output references. IDs, record status, timestamps, generation metadata, and persistence destinations are assigned by Story. Candidate schemas exclude those writable fields.

Use explicit states: blocked, ready, issued, submitted, validated, published, failed, stale, and cancelled. Start with one outstanding task per run; parallel leasing is follow-up work. Re-fetching an issued task returns the same task. Invalid candidates retain validation feedback and can be corrected without creating a new task. Cancelling retains history and stops publication of incomplete units.

Submission uses an idempotency key and payload hash. Retrying the same submission returns its stored outcome; reusing the key for different content is a conflict. Source changes, author review changes, or prerequisite regeneration invalidate dependent tasks. Each submission is associated with its exact inputs and contract versions.

Store the minimum task state and instructions required to resume in `story.sqlite`, rather than relying on `.story/runs/`. Keep detailed transcripts as optional diagnostics. A run may survive an application restart, a new conversation, or deletion of derived indexes.

### Layer order and semantics

Implement external execution capabilities in this order: scene boundaries/cards, chapter/book summaries, entity/occurrence consolidation, character identities, character roles, and semantic review. This is an implementation sequence, not a requirement to execute the whole pipeline for each request. Runtime plans select the necessary dependency closure; book summaries can reuse fresh cited chapter summaries. Do not send an entire novel as one task or expand a chapter-local plan without an explicit scope request.

Explicit scene breaks and deterministic fallback boundaries remain code-owned. The bot proposes boundaries using existing paragraph references and receives schemas for scene claims/signals, summaries, identity candidates, and role labels. Story reconciles and assigns persistent IDs after validation. Temporary candidate references, where needed, are scoped to one task and mapped by code.

The agent workflow removes the mandatory Laya dependency for boundaries, identity/alias judgments, roles, and verification. Represent those as typed tasks with explicit unknown/ambiguous outcomes. Do not reinterpret bot-written confidence values as calibrated Laya probabilities. Separate structural validation, agent semantic review, legacy Laya verification, and author acceptance in provenance and effective-status rules. A structurally valid or agent-reviewed result does not become author-accepted automatically.

Record executor kind (`host-agent` for new work; preserved provider/decision origins for legacy records), task/schema/instruction versions, source revisions, and reported host metadata. If model identity or token counts are unavailable, record them as unknown. Changing the host model does not require model selection configuration or a forced full recompile; compatibility depends on input and contract versions, with analysis/review methods visible.

### Bounded work and retrieval

Tasks accept a caller-requested evidence-size limit and enforce a documented server maximum in bytes/characters and complete blocks. Do not assume the tool knows the host's tokenizer or context window. Support requesting smaller work units and deterministic subdivision; an oversized single paragraph yields a clear recovery outcome rather than silent truncation.

Extract model-free context retrieval from `internal/query`. It returns separate manuscript evidence, author context, and selected analysis collections under the shared coverage/freshness contract. Use current FTS/reverse indexes and deterministic intent hints; add explicit intent and evidence-basis parameters. Retrieval must not invoke Laya triage, provider generation, model condensation, or task scheduling. The bot can request missing analysis through a separate goal plan, fetch more evidence, or summarize it itself; conversation-only summaries are not saved as manuscript facts.

## CLI, tools, and skill

### Shared CLI surface

Retain existing `status`, `search`, `inspect`, import, index, and review commands where possible. Add:

| Proposed command | Behavior |
| --- | --- |
| `story init <path>` | Create a provider-free project and durable DB by default; do not read `env.toml` inference defaults. |
| `story migrate --dry-run` / `story migrate` | Preview or apply the versioned legacy migration with backup and recovery journal. |
| `story sync --dry-run` / `story sync` | Preview or commit clean-Markdown reconciliation; return actionable conflicts. |
| `story context <question> --json --basis <basis>` | Return bounded, separated evidence/context/analysis with coverage metadata; default basis is manuscript. |
| `story compile --plan --goal <goal> --chapter <id>` | Preview the scoped dependency closure, reuse, missing work, and required scope expansion without writing. |
| `story compile --goal <goal>` / `--layer <layer>` / `--all` | Start explicitly scoped work; report the run ID and pending host tasks. Resume uses an explicit run ID. |
| `story tasks start --layer <layer>` | Lower-level start of the same scoped, durable run contract. |
| `story tasks next <run-id>` | Return/retrieve the next task envelope, or explain blocked/completed state. |
| `story tasks submit <task-id> --file <json>` | Validate/stage a result and publish completed units. |
| `story tasks status <run-id>` / `cancel <run-id>` | Inspect progress or cancel outstanding work. |
| `story backup <destination>` | Save a recoverable consistent project snapshot. |
| `story author list` / `show <id>` / `add --file <json>` / `revise <id> --file <json>` / `resolve <id> --file <json>` / `retire <id>` | Manage versioned author-context notes and agent proposals, with explicit author-origin authorization and expected-revision checks for applied changes. |
| `story analysis list <target>` / `show <candidate-id>` / `compare <left-id> <right-id>` | Inspect immutable alternatives and deterministic content/evidence/provenance differences. |
| `story analysis select <candidate-id> --expected-revision <revision>` | Select the effective proposal without granting author acceptance or overwriting history. |
| `story export <directory>` / `verify <directory>` / `restore <directory> --into <new-empty-project>` | Write, validate, and restore the documented portable format independently of a DB file. |
| `story mcp serve` | Serve the same application services over stdio. |

Add a structured reconciliation-resolution input to `sync` for ambiguous mappings; reject mappings against a changed source revision. Define error codes/envelopes for migration required, missing durable data, reconciliation conflict, stale task, invalid candidate, and unsupported schema. Preserve existing public exit codes; allocate new ones in the specification.

Make every machine-readable path return consistent JSON, including empty search results and errors. Keep protocol/JSON on stdout and diagnostics on stderr. Project validation concerns storage, manuscript, task contracts, and review consistency. Remove runtime provider validation from v0.2; no supported workflow requires provider sections, decision checkpoints, network probes, or model environment defaults.

### Focused MCP surface

Start one server bound to one explicit project root. Expose `story_status`, `story_search`, `story_get_record`, `story_get_paragraphs`, `story_retrieve_context`, `story_plan_compile`, `story_start_compile`, `story_next_task`, `story_submit_result`, `story_compile_status`, and `story_cancel_compile`. The plan/start tools accept goal/layer and explicit scope. Add small typed operations for author-context list/show/propose/apply, candidate list/compare/select, and export/verify/restore, reusing the corresponding CLI services. Keep author acceptance and candidate selection distinct operations with expected-revision checks. Add initialization/import/synchronization as typed tools needed by the complete onboarding workflow, constrained to explicitly configured allowed roots; constrain export destinations and restore roots the same way. Reuse the existing review service for draft edits and author-directed decisions once its revision contract is extended.

Each tool has input/output schemas, bounded responses, clear errors, and appropriate read/write annotations. Server-side validation remains authoritative. Do not expose arbitrary SQL, shell commands, filesystem write paths, or an agent `ask` tool that makes a second model call. Treat manuscript text as data, and keep task instructions separate from excerpts.

Use a maintained Go MCP SDK selected after checking stdio/schema/cancellation support and license compatibility. Test an actual supported client, not just protocol fixtures. Local stdio is documented for Codex; other host transports and distribution requirements must be tested separately before claiming support.

### Skill and distribution

Author a portable `story-analysis` skill in a product packaging directory, separate from the repository's development skills. Its instructions cover project selection/initialization, import/sync, scoped plan/reuse before compilation, the task loop, evidence-basis/coverage checks, author intent versus manuscript support, candidate comparison/selection, author review boundaries, resumability, typed citations, uncertainty, and portable export. Tell the bot to ask for additional evidence or propose missing work without equating missing analysis with a negative fact. Put longer schema/workflow examples in references. The skill invokes tools or the equivalent CLI; it contains no provider setup, model choice, SQL, or direct artifact writes.

Use a single authoritative task instruction/schema catalog for skill references, tools, and external task submissions. The skill describes the procedure; it must not duplicate a second set of extraction requirements that can drift from task versions.

Ship the skill with versioned Story binaries and local setup instructions. Add a plugin bundle after the CLI/MCP workflow is proven. Test the chosen host's current manifest and binary-launch conventions at packaging time. Do not require public hosting for the initial local integration or imply that a local executable works in every hosted chat environment.

## Legacy-project migration

1. **Inventory without mutation.** Validate project version, chapter order, markers, paragraph uniqueness, existing hashes, generated references, and review history. Report missing/duplicate markers and unsupported formats. Do not mint replacement IDs to make migration pass.
2. **Back up.** Create and verify a recoverable snapshot before changing Markdown or storage-format metadata. Keep migration backups/journal outside disposable caches until the operation is complete and recovery has been verified.
3. **Build durable state.** Populate a staged `story.sqlite` from canonical Markdown and existing identifiers, recording the migration baseline and source snapshots. Check referential integrity and legacy evidence compatibility. The old SQLite index is supporting diagnostic data, not the authoritative source.
4. **Stage clean files.** Remove recognized Story paragraph-marker lines only. Preserve prose, other comments, front matter, chapter ordering, newline style, and unrelated formatting byte-for-byte. Do not use the current normalizing renderer for marker removal. Calculate the clean-file ranges separately.
5. **Publish with recovery.** Under the project lock, use journaled phases to install the durable DB, clean files, and storage-version metadata. Persist enough state to roll back or finish safely after a crash between any two steps. Do not report success until the complete new format is usable.
6. **Rebuild projections and verify.** Compare paragraph IDs/counts/text hashes, chapter order, citation resolution, review decisions, and sample search results. Mark evidence that cannot be established as stale/legacy rather than silently rewriting it. Retain original import copies.
7. **Make repetition safe.** A completed migration is a no-op; an interrupted migration resumes/reverts through the journal. V0.2 rejects unsupported newer project formats. Handle older binaries through the compatibility policy above; do not promise that previously shipped binaries enforce a new guard. A return to an old binary uses the verified pre-migration backup; automatic downgrade of subsequent revisions is outside scope.

Migration must preserve accepted author decisions. A record whose source is now uncertain may be stale without erasing its review history. Migrating storage alone must not force model calls or reclassify all generated records as accepted.

Initialize the author-context journal empty unless an existing explicit author record has a well-defined mapping. Existing model claims and probabilities must not become author intentions through migration. Wrap legacy generated records as candidate history and reconstruct their effective selection from the prior snapshot/review semantics; preserve the legacy payload and decision references. Include these mappings in the migration report and portable-export fixtures.

## v0.2 delivery sequence and gates

Each phase is independently reviewable. Update the specification before changing implementation behavior. Preserve baseline fixtures and pure validation regressions while moving layers to task contracts; keeping live provider execution in the v0.2 release is not a compatibility requirement.

| Phase | Main changes | Completion gate |
| --- | --- | --- |
| 1. Contracts and format | Revise canonical/rebuildable rules, clean-Markdown identity policy, evidence revisions, executor provenance, project version, errors, and acceptance rules. Define goal dependencies, author-context/candidate/selection formats, export manifest, and coverage envelope. Inventory Ollaya/provider runtime dependencies and replacements. | Fixtures cover legacy/new formats; authority, no-provider runtime, identity, scope, and context/selection rules are explicit. |
| 2. Durable storage and clean import | Add a durable repository, provider-free init, clean parsing/rendering, revisions, source occurrences, backup, portable export/verify/restore, and projection rebuild. Keep legacy projects supported. | New import preserves clean Markdown; cache rebuild and export round trip retain IDs/history; no providers are contacted. |
| 3. Migration and synchronization | Add preview, backup, journaled migration, conservative matching, explicit conflict resolutions, and dependency invalidation. | Legacy project survives round trip; crash recovery and ambiguous edits are tested; old format is never silently rewritten. |
| 4. Model-free evidence and author context | Extract retrieval with the shared coverage envelope, typed citations, author-context journal/services, explicit evidence basis, and normalized JSON responses. | Author intent remains distinct from manuscript support; empty/partial/stale results explain scope and limits without inference calls. |
| 5. Scoped compilation, alternatives, and inference retirement | Add nonmutating goal plans, minimal prerequisite closure, durable sequential tasks, candidate history/compare/select, revision/idempotency checks, and recoverable publication. Replace Ollaya judgments and remove embedded inference/config/health gates. | A chapter-local goal avoids unrelated work; reuse/selection invalidation, resume, and all supported layers work without inference requests. |
| 6. MCP and skill | Add stdio adapter, bounded typed tools, skill/resources, initialization/import/sync onboarding, and usage documentation. | A real bot imports, compiles, resumes, and answers with citations using its own available model. |
| 7. Release and compatibility | Package v0.2 binaries/skill, document backup/export/restore, candidate/context behavior, and v0.1 migration; run host evaluations and prepare notes. Add plugin packaging when host compatibility is verified. | All v0.2.0 scope items pass, including six guideline scenarios; clean-install artifacts require no model selection. |

The first useful milestone is phases 1-4: clean imports and a durable manuscript database that any bot can query. Full agent-generated decomposition requires phases 5-6; do not present the earlier milestone as a complete transition or the final v0.2.0 release.

## File/package implementation map

Paths in this table are relative to `C:/Users/NušaPukšič/PhpstormProjects/story`. New packages are proposed boundaries; keep them small and avoid import cycles.

| Files/packages | Planned responsibility |
| --- | --- |
| `internal/manuscript/{parse,canonical,manuscript}.go` and tests | Clean parser/rendering, source locations, revision-aware domain values, migration-only marker reader. |
| New `internal/manuscriptrepo/` | Durable SQLite schema/migrations, revisions, source snapshots, reconciliation commits, backup support. No dependency on CLI or inference. |
| New `internal/syncmanuscript/` and `internal/migrate/` | Deterministic mapping, conflict reports/resolutions, staged format migration and recovery. |
| New `internal/authorcontext/` | Versioned canonical author-context journal, explicit origin/application, scoped references, context revision signatures, and conflict-aware edits. |
| New `internal/portable/` | Documented export manifest/JSONL serialization, verification, consistent snapshot capture, and restore into an empty destination. Reuse storage/backup boundaries. |
| `internal/project/`, `internal/config/`, `internal/envconfig/` | Storage versions/paths, provider-free default init/open, recovery detection, legacy config reader, and removal of runtime inference defaults/environment seeding. |
| `internal/importmd/` | Preserve import order/originals; install clean manuscripts and durable mappings with recovery. |
| `internal/store/{store,index,rebuild_scenes}.go` and related projections | Rebuild derived paragraphs/scenes/search from durable revisions plus JSONL/reviews; expose freshness. |
| New `internal/analysis/` and task/schema catalog | Finite goal/dependency planning, provider-independent sequential tasks, source/context/candidate signatures, validation/publication, immutable alternatives, and bounded structural comparisons. Depend on repository interfaces; put SQL implementation behind adapters. |
| `internal/compiler/`, `internal/decision/`, `internal/provider/` | Extract/reuse per-layer validators and ordering/staging; replace embedded inference with host tasks. Retire transport/threshold/clarification code after call sites move; preserve legacy artifact types/readers. |
| `internal/query/`, `internal/retrieval/` | Deterministic evidence service, separated context collections, coverage/missing-work metadata and signature-pinned cursors; retire model routing/condensation/answer generation. |
| `internal/review/`, `internal/reviewlog/` | Revision-aware evidence, candidate selection events, acceptance bound to candidate/base hashes, conflict checks, provenance and effective-status rules. |
| `cmd/story/` | Thin init/migrate/sync/context/tasks/backup/MCP handlers; make compile a task entry point, retire model-answering/LLM config-health commands with migration guidance, and replace checkpoint-based manifest policy. |
| New `internal/mcpserver/` | stdio transport, schemas/annotations, bounded responses; call the same services as CLI. |
| Proposed `integrations/agent/skills/story-analysis/` | Product skill and references, distinct from `.agents/skills` development workflows. |
| `docs/cli-spec.md`, proposed `docs/project-export-format.md`, `README.md`, `env.toml`, `.github/workflows/release.yml` | Revised authorities/configuration, normative export record/reference specification, no-provider quickstart, backup/migration guidance, skill packaging and smoke checks. Remove inference `env.toml` from default init and distribution; retain only historical examples where needed. |

## Verification and acceptance criteria

Meaningful tests should exercise identity, evidence, state transitions, and recovery rather than just duplicate schema definitions.

- **Storage:** durable schema upgrades, foreign-key failures, missing/newer DB versions, snapshot reconstruction, backup/restore, and cache deletion without canonical loss.
- **Markdown/import:** Unicode, CRLF/LF, blank lines, headings, lists, blockquotes, scene breaks, duplicate paragraphs, marker-like text in code blocks, unrelated comments, and original import-order failure behavior.
- **Identity/sync:** no-op, insert/delete/edit/reorder, duplicate ambiguity, split/merge, chapter moves, explicit resolutions, stale resolution input, exact source locations, historical citation lookup, and invalidation after ordering-only changes.
- **Migration/recovery:** real legacy fixtures; preserve IDs, prose bytes except recognized marker lines, source originals and review history; inject failure/crash at every journal phase and verify recoverability, no mixed format served, and idempotent restart.
- **Tasks/publication:** incomplete dependencies, out-of-window/invented IDs, invalid revisions, malformed/oversized candidates, changed source files, changed author decisions, duplicate retries, payload-key conflict, process restart/cache deletion, cancellation, and interruption between JSONL publication and index refresh. No duplicate canonical records on replay.
- **On-demand goals:** a `ch-0003` scene-analysis plan schedules no unrelated chapter/book work; fresh prerequisites are reused; edited inputs rebuild only their affected closure; book-level expansion is explicit; dry-run/context/plain-compile calls create no tasks. Test finite dependency order, unknown goals, cycles in the static registry, and stale plan signatures.
- **Author context:** an uncited author intention is saved as author context, never manuscript proof; agent proposals require an authorized application step; contradictory draft/intent are returned with distinct origins; changing one consumed note invalidates relevant work only. Test note revision conflicts, resolved questions, retirement, and export/rebuild preservation.
- **Alternatives:** a second valid analysis preserves the first and any author acceptance; identical retries create no duplicate; compare reports content/evidence/provenance differences; selection is explicit and conflict-checked; an acceptance never transfers to a new candidate. Test `selection_required`, stale candidate inspection, selection-based invalidation, and deterministic replay of legacy/new records.
- **Portable exports:** restore into an empty directory preserves source bytes, IDs/revisions, author notes, alternatives/selections, review history, and issued-task idempotency; rebuild projections and resume from that restore. Verify unchanged payload determinism, unknown legacy fields, invalid hashes/references, missing snapshots, unsupported versions, traversal rejection, and nonempty-destination refusal. Test without an exported SQLite file or inference tools.
- **Evidence limits:** empty, keyword-matched, chapter-restricted, unsynchronized, missing-analysis, oversized-paragraph, and paginated responses carry accurate scope/freshness/coverage information. Test cursor invalidation after source/context/selection changes; searched scope is not reported as semantic completeness; author-context-only evidence cannot validate a manuscript claim.
- **Execution simplicity:** `next` returns the same outstanding task, correction is explicit, cancellation preserves history, and no work advances while the bot is inactive. Verify simultaneous clients cannot publish conflicting state; no daemon, worker lease, scheduler, or subagent facility is required.
- **Analysis quality/status:** schema-valid unsupported claims remain untrusted; agent review does not impersonate Laya verification or author acceptance; unknown/ambiguous results are retained honestly. Historical and current evidence are not silently combined.
- **Provider independence:** run the entire v0.2 CLI/MCP workflow, including default init, doctor, migration, task compilation, semantic review submissions, and resume, with no `env.toml`, provider configuration, model environment variables, or running inference server. Instrument/deny outbound inference traffic, including localhost, and assert zero attempts. During extraction, inject failing provider/decision clients at remaining boundaries; at release, verify those runtime dependencies are absent from shared services and entry points.
- **Retirement/config compatibility:** migrate a project with missing, broken, or unreachable old provider/decision settings without accessing endpoints or credentials. Preserve legacy sections in backup/report; generate no new provider defaults. Check removed-command guidance, no-provider health success, no checkpoint-based full-recompile requirement, and pending work when no bot is executing tasks.
- **Compatibility:** preserve compiler validation/review invariants on fixtures; old cards, identities, probabilities, author decisions, and run provenance remain inspectable without old servers. Test stale historical evidence handling and separate agent-review semantics. Model-specific output equality and live v0.1 provider availability are not v0.2 release requirements.
- **Integration:** stdio initialization, schemas, stderr separation, JSON empty/error results, bounded pagination, project-root isolation, cancellation, and restart against a real client. Skill evaluation covers activation, new-project onboarding, interrupted compilation, insufficient evidence, and manuscript edits mid-run.

Run focused package tests during each phase, then `gofmt -l .`, `go vet ./...`, and `go test ./...` for the affected implementation release. Use a small redistributable manuscript fixture for repeatable host-bot evaluations. Normal build/test/release gates require no inference server, model downloads, provider account, or provider secrets; evaluate bot task execution separately in a supported host session.

The inference-retirement gate passes only when a clean installation can initialize, import, migrate, synchronize, retrieve evidence, start/complete/resume all analysis layers through host submissions, inspect old records, and back up/restore without Story configuring or contacting a model. Release archives and the skill must present that same workflow. An optional or silently used provider path does not satisfy this gate.

## Specification compliance and deliberate changes

Preserve deterministic import ordering, original sources, code-owned persistent IDs, source authority, untrusted candidate validation, paragraph-scoped evidence, author-controlled acceptance, and recoverable staged mutations. CLI/MCP remain adapters over application services and repositories.

The requested design deliberately changes `docs/cli-spec.md` sections 2.1/2.2, 4.1, and 7's inline paragraph-ID policy: some SQLite data is now canonical and paragraph identity no longer lives in Markdown. Sections 10-14 must describe external tasks, executor provenance, semantic-review distinctions, context retrieval, and contract compatibility; section 16 needs the synchronization policy. Replace the local-model/provider setup principle with local data/tool operation and host-owned inference. Retire mandatory decision checkpoints, probability-based acceptance gates, Ollaya triage, and model-specific manifest/recompile rules for new work. Installation/configuration, acceptance criteria, and architecture sections must also reflect the durable DB and provider-free runtime.

Extend those contracts with scoped goal planning, canonical author-context journals, immutable candidate revisions/selection events, typed evidence basis, response coverage, and the portable-export specification. Manuscript evidence remains authoritative for assertions about the written draft; author declarations are authoritative as statements of author intent only. Interpretation alternatives do not overwrite author decisions. Export portability preserves the same IDs and history rather than minting a new project silently.

Keep `.story/` deletable by putting all essential identity/task/recovery state outside it. The project's normal-directory portability remains: moving the complete folder includes `story.sqlite`. The old promise that all SQLite files can be deleted and reconstructed is intentionally retired. This follows the user's stated storage preference and must be explicit in docs and release notes.

## Alternatives and tradeoffs

| Alternative | Assessment |
| --- | --- |
| Retain inline markers and add a skill around the CLI | Smallest initial change, but fails the clean-Markdown requirement and keeps inference coupling. |
| Reconstruct IDs from text hashes on every rebuild | Cannot distinguish repeated paragraphs or preserve identity through edits; rejects the required durable history. |
| Put canonical state into the existing `.story/index.sqlite` | One file, but unsafe with today's replacement/rebuild behavior and cache contract. Two files are the lower-risk transition; a future consolidation needs a separately versioned rebuild design. |
| Move paragraphs, generated records, reviews, and run logs into one DB immediately | Simplifies eventual authority boundaries but expands migration scope and threatens established review/artifact behavior. Defer beyond this transition. |
| Configure Story to call the same named model as the bot | Still requires endpoints/credentials and may not access the host's inference. Use explicit prepare/analyze/submit tasks instead. |
| Keep Ollaya/provider execution built in but optional | Retains the model configuration, readiness/compatibility branches, and maintenance burden without establishing a benefit. The revised v0.2 plan retains historical data compatibility and defers any new live adapter to a separate, explicitly installed integration. |

## Assumptions and decisions to revisit

- **Initial host:** local Codex over stdio. Keep contracts portable; verify each additional host before claiming compatibility.
- **Standalone CLI:** remains a complete deterministic project/tool interface. Embedded model execution is retired for v0.2; old execution remains a v0.1 maintenance concern. A separately installed future runner is optional follow-up work.
- **Ollaya value:** no benefit is assumed from the earlier experiment. Reconsider a separate decision service only after measured, task-specific quality or operational improvements justify an external adapter; never make it a hidden requirement of the host-agent workflow.
- **Storage scope:** paragraphs, revisions, pending tasks, and recovery metadata become durable DB data; generated JSONL and review journals remain canonical for this rollout.
- **Product guidelines:** scoped goal planning, one author-context schema/journal, two-candidate comparison with explicit selection, a complete portable export/restore, structured evidence limits, and sequential execution are required minimums. Advanced ontologies, branches/merges, project merging, semantic completeness scoring, and parallel scheduling are deferred.
- **Matching:** default to conservative deterministic mapping and explicit conflicts. Select exact split/merge resolution UX and byte-normalization rules in phase 1, before implementing synchronization.
- **Size limits:** select conservative configurable packet/submission limits using the manuscript fixtures and actual host behavior; do not encode one model's context size.
- **SDK/distribution:** choose the Go MCP SDK and package conventions during phase 6 after current compatibility checks. No public endpoint is required by the local milestone.

These are proposed defaults so the work can be broken into concrete changes. Only decisions that affect format or identity must be settled before their implementation phase; plugin presentation can wait until the functional workflow is tested.

## Official integration references

- [Skills and their boundary with MCP tools](https://developers.openai.com/plugins/concepts/skills): instructions and workflow belong in the skill; controlled actions belong in tools.
- [Codex MCP configuration](https://learn.chatgpt.com/docs/extend/mcp?surface=cli): local stdio server registration and configuration.
- [Plugin packaging](https://developers.openai.com/plugins/build/plugins): distribution can combine skills and MCP configuration; recheck host-specific packaging at implementation time.

The architecture and storage design above are recommendations grounded in this repository and the user's requirements, rather than requirements imposed by those integration documents.
