# Story portable export format

Version: `story-portable-v1`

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
