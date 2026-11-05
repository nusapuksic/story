# Story portable export format

Version: `story-portable-v2` (reads historical `story-portable-v1` exports)

`story export <directory>` writes an inspectable, database-independent
workspace snapshot. It is an interchange format; `story backup` is the
operational recovery copy.

## Layout

- `manifest.json` records the format, project and storage identities, SHA-256
  hashes for every payload file, and durable-table record counts.
- `durable/database.jsonl` contains one stable-order JSON object per durable
  database row. Every object has `table` and `row` fields. `source_bytes` is
  standard base64 so original bytes are not altered by JSON encoding.
- `story.toml`, canonical Markdown/TOC, original sources, model records,
  review journals, prompts, import records, and `author/` files (when present)
  are copied at their project-relative paths.

The export deliberately excludes `story.sqlite`, `.story/index.sqlite`, locks,
caches, and diagnostic transcripts. The database is recreated from JSONL on
restore.

## Durable records

The JSONL stream is ordered by this table sequence, followed by each table's
stable key order:

1. `project_metadata`, `source_revisions`, `chapters`, `chapter_revisions`
2. `paragraphs`, `paragraph_revisions`, `block_occurrences`
3. `analysis_runs`, `analysis_tasks`, `task_submissions`
4. `sync_runs`, `sync_run_chapters`

References retain their original IDs. A restore rejects malformed rows,
unsupported tables, count/hash mismatches, and foreign-key violations. It also
refuses a nonempty destination, creates a fresh `story.sqlite`, and rebuilds
the disposable index. Issued tasks therefore remain resumable under their
original IDs and signatures.

Task planning adds required `analysis_runs.plan_version` and
`analysis_tasks.contract_json` fields in `story-portable-v2`. The contract JSON
is preserved exactly, including issued evidence and dependency inputs. Older
readers reject the v2 format rather than silently discard task contracts.
Restoring an older v1 export that omits these fields assigns
`legacy-generic-v1` and an empty contract respectively; it never upgrades an
old generic task into a modern task contract. A v1-labeled export containing a
modern plan version or nonempty task contract is rejected. Other required
fields remain mandatory, and v2 never defaults missing contract fields.
Run/task IDs, statuses, instructions, and submission retry keys survive the
schema upgrade.

`sync_runs.content_signature` is also required in v2. It identifies the logical
manuscript snapshot; `input_signature` retains its unique operation key. A
reversion to previously synchronized prose creates a new operation with the
same content signature, preserving every earlier snapshot and revision.
For v1 exports only, an omitted content signature defaults to the historical
input signature. A v1-labeled export containing distinct operation and content
signatures is rejected so an older reader cannot confuse a reversion with a
retry of an earlier snapshot.

## Verification and compatibility

`story export verify <directory>` validates the manifest, all payload hashes,
record counts, project/storage metadata, and referential integrity by
reconstructing the durable database in a temporary location. Unknown export
format versions must be rejected rather than guessed or partially restored.

When `author/context.jsonl` is present, export and verification also validate its
versioned revision chain, authorization provenance, identifiers, and entry
semantics. Correct file hashes alone do not make an invalid journal restorable.
Its exact bytes and historical revisions survive export/restore. Projects without
an author-context journal remain valid. Author-context task dependencies are
preserved in each run's immutable `scope_json`; no new durable table is needed.

Candidate history (`model/analysis-candidates.jsonl`), proposal selections
(`reviews/analysis-selections.jsonl`), and exact candidate-bound review events
are also canonical payloads. Verification validates their versions, hashes,
ancestry and selection chains, then checks candidate/task contract bindings and
historical citations against the reconstructed durable repository. Reserved
candidate journals that exist but are omitted from the manifest are rejected.
Restore preserves candidate IDs, alternatives, selection revisions, review
acceptance and original retry bytes. Pending task completion after an already
published candidate remains replayable after restore. These additions keep
`story-portable-v2`; older v0.2 builds reject unsupported `story-plan-v2` execution
instead of interpreting it as a generic task.
