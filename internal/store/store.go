// Package store implements the rebuildable SQLite operational index.
// The index is a projection of the canonical project files; deleting it
// must never destroy user data.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nusapuksic/story/internal/pathpolicy"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

var (
	ErrProjectionMissing         = errors.New("projection_missing: run story index rebuild")
	ErrProjectionUpgradeRequired = errors.New("projection_upgrade_required: run story index rebuild")
	ErrInvalidProjection         = errors.New("invalid projection")
)

// Store wraps the SQLite index database.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS projects (
	project_id TEXT PRIMARY KEY,
	title      TEXT NOT NULL,
	language   TEXT NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS paragraphs_fts USING fts5(id UNINDEXED, chapter_id UNINDEXED, text);
CREATE VIRTUAL TABLE IF NOT EXISTS scene_cards_fts USING fts5(scene_id UNINDEXED, title, summary);
CREATE VIRTUAL TABLE IF NOT EXISTS summaries_fts USING fts5(record_id UNINDEXED, summary, themes, unresolved);
CREATE VIRTUAL TABLE IF NOT EXISTS entities_fts USING fts5(id UNINDEXED, canonical_name, aliases, type);
CREATE TABLE IF NOT EXISTS imports (
	run_id      TEXT PRIMARY KEY,
	type        TEXT NOT NULL,
	source_path TEXT NOT NULL,
	imported_at TEXT NOT NULL,
	chapters    INTEGER NOT NULL,
	paragraphs  INTEGER NOT NULL,
	status      TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS chapters (
	id         TEXT PRIMARY KEY,
	ordinal    INTEGER NOT NULL UNIQUE,
	title      TEXT NOT NULL,
	file       TEXT NOT NULL,
	source_key TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS blocks (
	chapter_id   TEXT NOT NULL REFERENCES chapters(id),
	ordinal      INTEGER NOT NULL,
	block_type   TEXT NOT NULL,
	paragraph_id TEXT,
	PRIMARY KEY (chapter_id, ordinal)
);
CREATE TABLE IF NOT EXISTS paragraphs (
	id                TEXT PRIMARY KEY,
	chapter_id        TEXT NOT NULL REFERENCES chapters(id),
	ordinal           INTEGER NOT NULL,
	block_type        TEXT NOT NULL,
	text              TEXT NOT NULL,
	text_hash         TEXT NOT NULL,
	source_file       TEXT NOT NULL,
	source_line_start INTEGER NOT NULL,
	source_line_end   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS paragraphs_chapter ON paragraphs(chapter_id, ordinal);
CREATE TABLE IF NOT EXISTS scenes (
	id               TEXT PRIMARY KEY,
	chapter_id       TEXT NOT NULL REFERENCES chapters(id),
	paragraph_start  TEXT NOT NULL REFERENCES paragraphs(id),
	paragraph_end    TEXT NOT NULL REFERENCES paragraphs(id),
	ordinal          INTEGER NOT NULL,
	boundary_source  TEXT NOT NULL,
	status           TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS scenes_chapter ON scenes(chapter_id, ordinal);
CREATE TABLE IF NOT EXISTS scene_cards (
	scene_id         TEXT PRIMARY KEY REFERENCES scenes(id),
	title            TEXT NOT NULL,
	summary          TEXT NOT NULL,
	evidence_json    TEXT NOT NULL,
	generation_run   TEXT NOT NULL,
	generation_model TEXT NOT NULL,
	prompt_version   TEXT NOT NULL,
	status           TEXT NOT NULL,
	raw_json         TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS summaries (
	record_id                   TEXT PRIMARY KEY,
	record_type                 TEXT NOT NULL,
	chapter_id                  TEXT,
	chapter_title               TEXT NOT NULL,
	summary                     TEXT NOT NULL,
	themes_json                 TEXT NOT NULL,
	unresolved_json             TEXT NOT NULL,
	evidence_json               TEXT NOT NULL,
	source_records_json         TEXT NOT NULL,
	character_final_states_json TEXT NOT NULL,
	generation_run              TEXT NOT NULL,
	generation_model            TEXT NOT NULL,
	prompt_version              TEXT NOT NULL,
	generated_at                TEXT NOT NULL,
	character_roles_hash        TEXT NOT NULL,
	status                      TEXT NOT NULL,
	raw_json                    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS summaries_chapter ON summaries(chapter_id);
CREATE TABLE IF NOT EXISTS entities (
	id               TEXT PRIMARY KEY,
	chapter_id       TEXT NOT NULL REFERENCES chapters(id),
	type             TEXT NOT NULL,
	canonical_name   TEXT NOT NULL,
	aliases_json     TEXT NOT NULL,
	evidence_json    TEXT NOT NULL,
	generation_run   TEXT NOT NULL,
	generation_model TEXT NOT NULL,
	prompt_version   TEXT NOT NULL,
	status           TEXT NOT NULL,
	raw_json         TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS occurrences (
	entity_id          TEXT NOT NULL REFERENCES entities(id),
	chapter_id         TEXT NOT NULL REFERENCES chapters(id),
	scene_id           TEXT NOT NULL REFERENCES scenes(id),
	surface_texts_json TEXT NOT NULL,
	source_fields_json TEXT NOT NULL,
	confidence         REAL NOT NULL,
	generation_run     TEXT NOT NULL,
	generation_model   TEXT NOT NULL,
	prompt_version     TEXT NOT NULL,
	status             TEXT NOT NULL,
	raw_json           TEXT NOT NULL,
	PRIMARY KEY (entity_id, scene_id)
);
CREATE INDEX IF NOT EXISTS occurrences_chapter ON occurrences(chapter_id);
CREATE INDEX IF NOT EXISTS occurrences_scene ON occurrences(scene_id);
CREATE TABLE IF NOT EXISTS chapter_entity_snapshots (
	chapter_id       TEXT PRIMARY KEY REFERENCES chapters(id),
	entity_count     INTEGER NOT NULL,
	occurrence_count INTEGER NOT NULL,
	committed_at     TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS model_runs (
	run_id      TEXT PRIMARY KEY,
	run_type    TEXT NOT NULL,
	started_at  TEXT NOT NULL,
	finished_at TEXT,
	status      TEXT NOT NULL,
	model       TEXT NOT NULL,
	prompt_ver  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS chapter_scene_snapshots (
	chapter_id   TEXT PRIMARY KEY REFERENCES chapters(id),
	committed_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS reverse_index_terms (
	term_type        TEXT NOT NULL,
	term             TEXT NOT NULL,
	occurrence_count INTEGER NOT NULL,
	PRIMARY KEY (term_type, term)
);
CREATE TABLE IF NOT EXISTS reverse_index_refs (
	term_type    TEXT NOT NULL,
	term         TEXT NOT NULL,
	scene_id     TEXT NOT NULL REFERENCES scenes(id),
	chapter_id   TEXT NOT NULL REFERENCES chapters(id),
	source_field TEXT NOT NULL,
	weight       REAL NOT NULL,
	raw_value    TEXT NOT NULL,
	PRIMARY KEY (term_type, term, scene_id, source_field, raw_value)
);
CREATE INDEX IF NOT EXISTS reverse_index_refs_scene ON reverse_index_refs(scene_id);
CREATE INDEX IF NOT EXISTS reverse_index_refs_chapter ON reverse_index_refs(chapter_id);
`

// Open opens (creating if necessary) the SQLite index at path.
func Open(path string) (*Store, error) {
	dsn := path
	if path != ":memory:" {
		checked, err := pathpolicy.Resolve(filepath.Dir(path), filepath.Base(path))
		if err != nil {
			return nil, err
		}
		path = checked
		dsn = indexDSN(path, "rwc")
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open index %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable foreign keys for index %s: %w", path, err)
	}
	var foreignKeys int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		db.Close()
		return nil, fmt.Errorf("verify foreign keys for index %s: %w", path, err)
	}
	if foreignKeys != 1 {
		db.Close()
		return nil, fmt.Errorf("enable foreign keys for index %s: pragma remained disabled", path)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize index %s: %w", path, err)
	}
	if err := migrateSchema(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate index %s: %w", path, err)
	}
	return &Store{db: db}, nil
}

// OpenReadOnly opens a current projection without creating, migrating or
// repairing it. Projection repair belongs to an explicit Rebuild operation.
func OpenReadOnly(path string) (*Store, error) {
	checked, err := pathpolicy.Resolve(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return nil, err
	}
	path = checked
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("open index %s: %w", path, ErrProjectionMissing)
	}
	if err != nil {
		return nil, fmt.Errorf("stat index %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("index %s: %w: not a regular file", path, ErrInvalidProjection)
	}
	db, err := sql.Open("sqlite", indexDSN(path, "ro"))
	if err != nil {
		return nil, fmt.Errorf("open index %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	if err := checkProjectionSchema(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("open index %s: %w", path, err)
	}
	return &Store{db: db}, nil
}

func indexDSN(path, mode string) string {
	uriPath := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	return (&url.URL{Scheme: "file", Path: uriPath, RawQuery: "mode=" + mode}).String()
}

func checkProjectionSchema(db *sql.DB) error {
	var legacyMentions int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='mentions'`).Scan(&legacyMentions); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidProjection, err)
	}
	if legacyMentions != 0 {
		return ErrProjectionUpgradeRequired
	}
	// A projection has no durable schema version. Check the columns consumed by
	// all current read adapters, without running CREATE, ALTER or DROP statements.
	columnsByTable := map[string]string{
		"projects":                 "project_id,title,language",
		"imports":                  "run_id,type,source_path,imported_at,chapters,paragraphs,status",
		"chapters":                 "id,ordinal,title,file,source_key",
		"blocks":                   "chapter_id,ordinal,block_type,paragraph_id",
		"paragraphs":               "id,chapter_id,ordinal,block_type,text,text_hash,source_file,source_line_start,source_line_end",
		"scenes":                   "id,chapter_id,paragraph_start,paragraph_end,ordinal,boundary_source,status",
		"scene_cards":              "scene_id,title,summary,evidence_json,generation_run,generation_model,prompt_version,status,raw_json",
		"summaries":                "record_id,record_type,chapter_id,chapter_title,summary,themes_json,unresolved_json,evidence_json,source_records_json,character_final_states_json,generation_run,generation_model,prompt_version,generated_at,character_roles_hash,status,raw_json",
		"entities":                 "id,chapter_id,type,canonical_name,aliases_json,evidence_json,generation_run,generation_model,prompt_version,status,raw_json",
		"occurrences":              "entity_id,chapter_id,scene_id,surface_texts_json,source_fields_json,confidence,generation_run,generation_model,prompt_version,status,raw_json",
		"chapter_entity_snapshots": "chapter_id,entity_count,occurrence_count,committed_at",
		"model_runs":               "run_id,run_type,started_at,finished_at,status,model,prompt_ver",
		"chapter_scene_snapshots":  "chapter_id,committed_at",
		"reverse_index_terms":      "term_type,term,occurrence_count",
		"reverse_index_refs":       "term_type,term,scene_id,chapter_id,source_field,weight,raw_value",
		"paragraphs_fts":           "id,chapter_id,text",
		"scene_cards_fts":          "scene_id,title,summary",
		"summaries_fts":            "record_id,summary,themes,unresolved",
		"entities_fts":             "id,canonical_name,aliases,type",
	}
	tables := make([]string, 0, len(columnsByTable))
	for table := range columnsByTable {
		tables = append(tables, table)
	}
	sort.Strings(tables)
	for _, table := range tables {
		columns := columnsByTable[table]
		rows, err := db.Query("SELECT " + columns + " FROM " + table + " LIMIT 0")
		if err != nil {
			return fmt.Errorf("%w: %s: %v", ErrProjectionUpgradeRequired, table, err)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the underlying database.
func (s *Store) Close() error { return s.db.Close() }

func migrateSchema(db *sql.DB) error {
	if _, err := db.Exec(`DROP TABLE IF EXISTS mentions`); err != nil {
		return fmt.Errorf("drop legacy entity mentions table: %w", err)
	}
	reset, err := needsEntityProjectionReset(db)
	if err != nil {
		return err
	}
	if !reset {
		return nil
	}
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS occurrences`,
		`DROP TABLE IF EXISTS chapter_entity_snapshots`,
		`DROP TABLE IF EXISTS entities`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("reset entity projection: %w", err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("recreate entity projection schema: %w", err)
	}
	return nil
}

func needsEntityProjectionReset(db *sql.DB) (bool, error) {
	for _, check := range []struct {
		table  string
		column string
	}{
		{table: "entities", column: "chapter_id"},
		{table: "occurrences", column: "scene_id"},
		{table: "occurrences", column: "surface_texts_json"},
		{table: "chapter_entity_snapshots", column: "occurrence_count"},
	} {
		hasColumn, err := tableHasColumn(db, check.table, check.column)
		if err != nil {
			return false, err
		}
		if !hasColumn {
			return true, nil
		}
	}
	return false, nil
}

func tableHasColumn(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, fmt.Errorf("inspect table %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notNull, pk int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return false, fmt.Errorf("inspect table %s: %w", table, err)
		}
		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("inspect table %s: %w", table, err)
	}
	return false, nil
}
