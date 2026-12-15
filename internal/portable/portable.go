// Package portable creates verified, directory-based Story workspace exports.
//
// Exports deliberately contain only the durable project authorities.  The
// rebuildable .story index, locks, and caches are omitted; Restore recreates
// the index from the durable snapshot and canonical artifacts.
package portable

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/candidatebinding"
	"github.com/nusapuksic/story/internal/config"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/store"
)

const (
	FormatVersion       = "story-portable-v2"
	LegacyFormatVersion = "story-portable-v1"
)
const durableJSONLPath = "durable/database.jsonl"

var canonicalExportDirs = []string{
	project.SourceOriginalDir,
	project.ImportRecordsDir,
	project.ManuscriptDir,
	project.ModelDir,
	project.ReviewsDir,
	project.PromptsDir,
	"author",
}

// Manifest is intentionally small and deterministic.  File content, rather
// than export timestamps, is covered by hashes so unchanged projects export
// to identical payloads.
type Manifest struct {
	Format        string            `json:"format"`
	ProjectID     string            `json:"project_id"`
	StorageFormat string            `json:"storage_format"`
	Files         map[string]string `json:"files"`
	Counts        map[string]int    `json:"counts"`
}

var ErrInvalidExport = errors.New("invalid portable export")

// Export writes a verified portable snapshot to an empty directory.
func Export(p *project.Project, destination string) (Manifest, error) {
	if err := validateCopyBoundary(p, destination); err != nil {
		return Manifest{}, err
	}
	if err := authorcontext.Validate(p.Dir); err != nil {
		return Manifest{}, fmt.Errorf("export author context: %w", err)
	}
	if err := validateCandidateBindings(p.Dir, p.Path(project.StoryDBPath)); err != nil {
		return Manifest{}, fmt.Errorf("export analysis candidate bindings: %w", err)
	}
	if err := requireEmpty(destination); err != nil {
		return Manifest{}, err
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return Manifest{}, fmt.Errorf("create export directory: %w", err)
	}

	paths, err := exportPaths(p)
	if err != nil {
		return Manifest{}, err
	}
	metadata, err := durableMetadata(p)
	if err != nil {
		return Manifest{}, err
	}
	manifest := Manifest{Format: FormatVersion, ProjectID: p.Config.ProjectID, StorageFormat: metadata.StorageFormat, Files: map[string]string{}, Counts: map[string]int{}}
	for _, rel := range paths {
		source := p.Path(filepath.FromSlash(rel))
		destinationPath := filepath.Join(destination, filepath.FromSlash(rel))
		if err := copyFile(source, destinationPath); err != nil {
			return Manifest{}, fmt.Errorf("export %s: %w", rel, err)
		}
		hash, err := fileHash(destinationPath)
		if err != nil {
			return Manifest{}, err
		}
		manifest.Files[rel] = hash
	}
	counts, err := dumpDurable(p.Path(project.StoryDBPath), filepath.Join(destination, filepath.FromSlash(durableJSONLPath)))
	if err != nil {
		return Manifest{}, err
	}
	hash, err := fileHash(filepath.Join(destination, filepath.FromSlash(durableJSONLPath)))
	if err != nil {
		return Manifest{}, err
	}
	manifest.Files[durableJSONLPath] = hash
	manifest.Counts = counts
	if err := writeManifest(destination, manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// Verify checks the manifest, file hashes, and that the durable project can
// be opened without mutating it.
func Verify(directory string) (Manifest, error) {
	manifest, err := readExportManifest(directory)
	if err != nil {
		return Manifest{}, err
	}
	temporary, cleanUp, err := portableScratch("story-portable-verify-")
	if err != nil {
		return Manifest{}, err
	}
	defer cleanUp()
	if err := verifyExportPayload(directory, filepath.Join(temporary, project.StoryDBPath), manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func readExportManifest(directory string) (Manifest, error) {
	if err := pathpolicy.CheckTree(directory); err != nil {
		return Manifest{}, err
	}
	manifest, err := readManifest(directory)
	if err != nil {
		return Manifest{}, err
	}
	if (manifest.Format != FormatVersion && manifest.Format != LegacyFormatVersion) || manifest.ProjectID == "" || manifest.StorageFormat == "" {
		return Manifest{}, fmt.Errorf("verify export: %w: unsupported or incomplete manifest", ErrInvalidExport)
	}
	if len(manifest.Files) == 0 {
		return Manifest{}, fmt.Errorf("verify export: %w: no payload files", ErrInvalidExport)
	}
	for rel := range manifest.Files {
		if !portablePayloadPath(rel) {
			return Manifest{}, fmt.Errorf("verify export: %w: invalid payload path %q", ErrInvalidExport, rel)
		}
	}
	if _, ok := manifest.Files[durableJSONLPath]; !ok {
		return Manifest{}, fmt.Errorf("verify export: %w: missing %s", ErrInvalidExport, durableJSONLPath)
	}
	if _, ok := manifest.Files[config.FileName]; !ok {
		return Manifest{}, fmt.Errorf("verify export: %w: missing %s", ErrInvalidExport, config.FileName)
	}
	for _, rel := range []string{authorcontext.RelativePath, candidate.Path, candidate.SelectionsPath} {
		if _, err := os.Stat(filepath.Join(directory, filepath.FromSlash(rel))); err == nil {
			if _, listed := manifest.Files[rel]; !listed {
				return Manifest{}, fmt.Errorf("verify export: %w: unlisted canonical journal %s", ErrInvalidExport, rel)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return Manifest{}, fmt.Errorf("verify export: %w: canonical journal: %v", ErrInvalidExport, err)
		}
	}
	return manifest, nil
}

func verifyExportPayload(directory, databasePath string, manifest Manifest) error {
	for rel, expected := range manifest.Files {
		actual, err := fileHash(filepath.Join(directory, filepath.FromSlash(rel)))
		if err != nil {
			return fmt.Errorf("verify export %s: %w", rel, err)
		}
		if actual != expected {
			return fmt.Errorf("verify export %s: %w", rel, ErrInvalidExport)
		}
	}
	p, err := project.OpenInspect(directory)
	if err != nil {
		return fmt.Errorf("verify export: %w: %w", ErrInvalidExport, err)
	}
	if p.Config.ProjectID != manifest.ProjectID {
		return fmt.Errorf("verify export: %w: project configuration identity differs from manifest", ErrInvalidExport)
	}
	if err := authorcontext.Validate(directory); err != nil {
		return fmt.Errorf("verify export: %w: author context: %v", ErrInvalidExport, err)
	}
	if err := candidate.Validate(directory); err != nil {
		return fmt.Errorf("verify export: %w: analysis candidates: %v", ErrInvalidExport, err)
	}
	records, counts, err := decodeDurable(filepath.Join(directory, filepath.FromSlash(durableJSONLPath)), manifest.Format)
	if err != nil {
		return fmt.Errorf("verify durable JSONL: %w", err)
	}
	metadata, err := hydrateDurable(databasePath, manifest.ProjectID, manifest.StorageFormat, records)
	if err != nil {
		return fmt.Errorf("verify durable JSONL: %w", err)
	}
	if metadata.ProjectID != manifest.ProjectID || metadata.StorageFormat != manifest.StorageFormat || !equalCounts(counts, manifest.Counts) {
		return fmt.Errorf("verify export: %w: durable database metadata or counts differ", ErrInvalidExport)
	}
	if err := validateCandidateBindings(directory, databasePath); err != nil {
		return fmt.Errorf("verify export: %w: analysis candidate bindings: %v", ErrInvalidExport, err)
	}
	return nil
}

// Restore verifies a private snapshot of an export before copying it into a
// new empty project directory and reconstructing the disposable search index.
func Restore(directory, into string) (*project.Project, error) {
	if err := pathpolicy.Disjoint(directory, into); err != nil {
		return nil, err
	}
	manifest, err := readExportManifest(directory)
	if err != nil {
		return nil, err
	}
	snapshot, cleanUp, err := portableScratch("story-portable-restore-")
	if err != nil {
		return nil, err
	}
	defer cleanUp()
	keys := sortedKeys(manifest.Files)
	for _, rel := range keys {
		name := filepath.FromSlash(rel)
		if err := copyFile(filepath.Join(directory, name), filepath.Join(snapshot, name)); err != nil {
			return nil, fmt.Errorf("stage restore file %s: %w", rel, err)
		}
	}
	databasePath := filepath.Join(snapshot, project.StoryDBPath)
	if err := verifyExportPayload(snapshot, databasePath, manifest); err != nil {
		return nil, err
	}
	unlock, err := project.LockForProvisioning(into, true)
	if err != nil {
		return nil, err
	}
	defer unlock()
	for _, rel := range keys {
		if rel == durableJSONLPath {
			continue
		}
		name := filepath.FromSlash(rel)
		if err := copyFile(filepath.Join(snapshot, name), filepath.Join(into, name)); err != nil {
			return nil, fmt.Errorf("restore %s: %w", rel, err)
		}
	}
	if err := copyFile(databasePath, filepath.Join(into, project.StoryDBPath)); err != nil {
		return nil, fmt.Errorf("restore durable database: %w", err)
	}
	p, err := project.OpenInspect(into)
	if err != nil {
		return nil, fmt.Errorf("open restored project: %w", err)
	}
	if err := store.Rebuild(p); err != nil {
		return nil, fmt.Errorf("rebuild restored index: %w", err)
	}
	return p, nil
}

func portableScratch(prefix string) (string, func(), error) {
	created, err := os.MkdirTemp("", prefix)
	if err != nil {
		return "", nil, err
	}
	cleanUp := func() { _ = os.RemoveAll(created) }
	resolved, err := filepath.EvalSymlinks(created)
	if err != nil {
		cleanUp()
		return "", nil, err
	}
	return resolved, cleanUp, nil
}

type tableSpec struct {
	name    string
	columns []string
	orderBy string
}

// The schema is deliberately enumerated rather than copied as opaque SQL so
// an export stays readable and its reference rules can be checked.  New
// schema tables require an explicit export-format decision.
var durableTables = []tableSpec{
	{"project_metadata", []string{"key", "value"}, "key"},
	{"source_revisions", []string{"id", "source_key", "source_path", "source_bytes", "byte_hash", "normalized_text_hash", "parse_policy_version", "parent_revision_id", "created_at"}, "id"},
	{"chapters", []string{"id", "created_at", "retired_at"}, "id"},
	{"chapter_revisions", []string{"id", "chapter_id", "source_revision_id", "ordinal", "title", "file", "source_key", "created_at"}, "id"},
	{"paragraphs", []string{"id", "created_at", "retired_at"}, "id"},
	{"paragraph_revisions", []string{"id", "paragraph_id", "text", "text_hash", "block_type", "created_at"}, "id"},
	{"block_occurrences", []string{"source_revision_id", "chapter_id", "ordinal", "block_type", "paragraph_id", "paragraph_revision_id", "byte_start", "byte_end", "line_start", "line_end", "text"}, "source_revision_id, chapter_id, ordinal"},
	{"analysis_runs", []string{"id", "request_signature", "goal", "scope_json", "source_signature", "status", "created_at", "updated_at", "plan_version"}, "id"},
	{"analysis_tasks", []string{"id", "run_id", "ordinal", "task_signature", "instruction", "status", "created_at", "updated_at", "issued_at", "completed_at", "contract_json"}, "id"},
	{"task_submissions", []string{"task_id", "submission_signature", "payload_json", "submitted_at"}, "task_id, submission_signature"},
	{"sync_runs", []string{"id", "input_signature", "matching_policy_version", "status", "summary_json", "created_at", "committed_at", "content_signature"}, "id"},
	{"sync_run_chapters", []string{"sync_run_id", "chapter_id", "source_revision_id"}, "sync_run_id, chapter_id"},
}

type durableRecord struct {
	Table string         `json:"table"`
	Row   map[string]any `json:"row"`
}

func dumpDurable(databasePath, outputPath string) (map[string]int, error) {
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return nil, err
	}
	out, err := os.OpenFile(outputPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	counts := map[string]int{}
	for _, spec := range durableTables {
		rows, err := db.Query("SELECT " + strings.Join(spec.columns, ", ") + " FROM " + spec.name + " ORDER BY " + spec.orderBy)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", spec.name, err)
		}
		for rows.Next() {
			values := make([]any, len(spec.columns))
			pointers := make([]any, len(values))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				rows.Close()
				return nil, err
			}
			row := make(map[string]any, len(spec.columns))
			for i, column := range spec.columns {
				if bytes, ok := values[i].([]byte); ok && column == "source_bytes" {
					row[column] = base64.StdEncoding.EncodeToString(bytes)
				} else {
					row[column] = values[i]
				}
			}
			if err := encoder.Encode(durableRecord{Table: spec.name, Row: row}); err != nil {
				rows.Close()
				return nil, err
			}
			counts[spec.name]++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return counts, nil
}

func decodeDurable(path, format string) (map[string][]map[string]any, map[string]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	decoder := json.NewDecoder(f)
	decoder.UseNumber()
	records, counts := map[string][]map[string]any{}, map[string]int{}
	allowed := map[string]bool{}
	for _, spec := range durableTables {
		allowed[spec.name] = true
	}
	for {
		var record durableRecord
		if err := decoder.Decode(&record); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, nil, err
		}
		if !allowed[record.Table] || record.Row == nil {
			return nil, nil, fmt.Errorf("%w: unknown or invalid durable record", ErrInvalidExport)
		}
		if format == LegacyFormatVersion {
			// A v1 reader cannot enforce modern contracts. Only historical
			// generic records may use the legacy format label.
			if record.Table == "analysis_runs" {
				if version, exists := record.Row["plan_version"]; exists && version != manuscriptrepo.LegacyPlanVersion {
					return nil, nil, fmt.Errorf("%w: v1 export contains a modern plan", ErrInvalidExport)
				}
				record.Row["plan_version"] = manuscriptrepo.LegacyPlanVersion
			}
			if record.Table == "analysis_tasks" {
				if contract, exists := record.Row["contract_json"]; exists && contract != "" {
					return nil, nil, fmt.Errorf("%w: v1 export contains a task contract", ErrInvalidExport)
				}
				record.Row["contract_json"] = ""
			}
			if record.Table == "sync_runs" {
				if content, exists := record.Row["content_signature"]; !exists {
					record.Row["content_signature"] = record.Row["input_signature"]
				} else {
					contentString, contentOK := content.(string)
					operationString, operationOK := record.Row["input_signature"].(string)
					if !contentOK || !operationOK || contentString != operationString {
						return nil, nil, fmt.Errorf("%w: v1 export contains a modern synchronization transition", ErrInvalidExport)
					}
				}
			}
		}
		records[record.Table] = append(records[record.Table], record.Row)
		counts[record.Table]++
	}
	return records, counts, nil
}

func hydrateDurable(databasePath, projectID, storageFormat string, records map[string][]map[string]any) (manuscriptrepo.ProjectMetadata, error) {
	repo, err := manuscriptrepo.Initialize(databasePath, manuscriptrepo.ProjectMetadata{ProjectID: projectID, StorageFormat: storageFormat})
	if err != nil {
		return manuscriptrepo.ProjectMetadata{}, err
	}
	if err := repo.Close(); err != nil {
		return manuscriptrepo.ProjectMetadata{}, err
	}
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		return manuscriptrepo.ProjectMetadata{}, err
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA foreign_keys = OFF"); err != nil {
		return manuscriptrepo.ProjectMetadata{}, err
	}
	tx, err := db.Begin()
	if err != nil {
		return manuscriptrepo.ProjectMetadata{}, err
	}
	for i := len(durableTables) - 1; i >= 0; i-- {
		if _, err := tx.Exec("DELETE FROM " + durableTables[i].name); err != nil {
			tx.Rollback()
			return manuscriptrepo.ProjectMetadata{}, err
		}
	}
	for _, spec := range durableTables {
		placeholders := strings.TrimRight(strings.Repeat("?,", len(spec.columns)), ",")
		statement := "INSERT INTO " + spec.name + " (" + strings.Join(spec.columns, ", ") + ") VALUES (" + placeholders + ")"
		for _, row := range records[spec.name] {
			values, err := valuesFor(spec, row)
			if err != nil {
				tx.Rollback()
				return manuscriptrepo.ProjectMetadata{}, err
			}
			if _, err := tx.Exec(statement, values...); err != nil {
				tx.Rollback()
				return manuscriptrepo.ProjectMetadata{}, fmt.Errorf("restore %s: %w", spec.name, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return manuscriptrepo.ProjectMetadata{}, err
	}
	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		return manuscriptrepo.ProjectMetadata{}, err
	}
	rows, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		return manuscriptrepo.ProjectMetadata{}, err
	}
	defer rows.Close()
	if rows.Next() {
		return manuscriptrepo.ProjectMetadata{}, fmt.Errorf("%w: durable references are invalid", ErrInvalidExport)
	}
	return durableMetadata(&project.Project{Dir: filepath.Dir(databasePath)})
}

func valuesFor(spec tableSpec, row map[string]any) ([]any, error) {
	values := make([]any, len(spec.columns))
	for i, column := range spec.columns {
		value, ok := row[column]
		if !ok {
			return nil, fmt.Errorf("%w: %s missing %s", ErrInvalidExport, spec.name, column)
		}
		if spec.name == "analysis_runs" && column == "plan_version" {
			if version, ok := value.(string); !ok || strings.TrimSpace(version) == "" {
				return nil, fmt.Errorf("%w: invalid analysis plan version", ErrInvalidExport)
			}
		}
		if spec.name == "analysis_tasks" && column == "contract_json" {
			contract, ok := value.(string)
			if !ok || (contract != "" && !json.Valid([]byte(contract))) {
				return nil, fmt.Errorf("%w: invalid analysis task contract", ErrInvalidExport)
			}
		}
		if spec.name == "sync_runs" && column == "content_signature" {
			if signature, ok := value.(string); !ok || strings.TrimSpace(signature) == "" {
				return nil, fmt.Errorf("%w: invalid synchronization content signature", ErrInvalidExport)
			}
		}
		if value == nil {
			values[i] = nil
			continue
		}
		if column == "source_bytes" {
			encoded, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("%w: invalid source bytes", ErrInvalidExport)
			}
			decoded, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid source bytes", ErrInvalidExport)
			}
			values[i] = decoded
			continue
		}
		if number, ok := value.(json.Number); ok {
			integer, err := number.Int64()
			if err != nil {
				return nil, err
			}
			values[i] = integer
		} else {
			values[i] = value
		}
	}
	return values, nil
}

func validateCandidateBindings(artifactDir, databasePath string) error {
	repo, err := manuscriptrepo.OpenReadOnly(databasePath)
	if err != nil {
		return err
	}
	defer repo.Close()
	return candidatebinding.ValidateRepository(artifactDir, repo)
}

func equalCounts(a, b map[string]int) bool {
	for _, spec := range durableTables {
		if a[spec.name] != b[spec.name] {
			return false
		}
	}
	return true
}

func durableMetadata(p *project.Project) (manuscriptrepo.ProjectMetadata, error) {
	repo, err := manuscriptrepo.OpenReadOnly(p.Path(project.StoryDBPath))
	if err != nil {
		return manuscriptrepo.ProjectMetadata{}, fmt.Errorf("open durable database: %w", err)
	}
	defer repo.Close()
	metadata, err := repo.Metadata()
	if err != nil {
		return manuscriptrepo.ProjectMetadata{}, fmt.Errorf("read durable database metadata: %w", err)
	}
	return metadata, nil
}

// Backup makes an operational copy of canonical project state.  Unlike an
// export it has no interchange manifest, but it is still self-contained and
// excludes disposable caches and lock files.
func Backup(p *project.Project, destination string) error {
	if err := validateCopyBoundary(p, destination); err != nil {
		return err
	}
	if err := requireEmpty(destination); err != nil {
		return err
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	for _, rel := range []string{"story.toml", project.StoryDBPath} {
		if err := copyFile(p.Path(rel), filepath.Join(destination, rel)); err != nil {
			return fmt.Errorf("backup %s: %w", rel, err)
		}
	}
	for _, root := range []string{project.SourceOriginalDir, project.ImportRecordsDir, project.ManuscriptDir, project.ModelDir, project.ReviewsDir, project.PromptsDir, "author"} {
		source := p.Path(root)
		if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := copyTree(source, filepath.Join(destination, root)); err != nil {
			return fmt.Errorf("backup %s: %w", root, err)
		}
	}
	return nil
}

func exportPaths(p *project.Project) ([]string, error) {
	paths := []string{config.FileName}
	for _, root := range canonicalExportDirs {
		dir := p.Path(root)
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}
			if !entry.Type().IsRegular() {
				return fmt.Errorf("unsupported export file %s", path)
			}
			rel, err := filepath.Rel(p.Dir, path)
			if err != nil {
				return err
			}
			paths = append(paths, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func writeManifest(directory string, manifest Manifest) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "manifest.json"), append(data, '\n'), 0o644)
}

func readManifest(directory string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(directory, "manifest.json"))
	if err != nil {
		return Manifest{}, fmt.Errorf("read export manifest: %w", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode export manifest: %w", err)
	}
	return manifest, nil
}

func requireEmpty(directory string) error {
	if err := pathpolicy.CheckPath(directory); err != nil {
		return err
	}
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("destination %s: %w", directory, project.ErrNotEmpty)
	}
	return nil
}

func copyTree(source, destination string) error {
	if err := pathpolicy.CheckTree(source); err != nil {
		return err
	}
	if err := pathpolicy.CheckPath(destination); err != nil {
		return err
	}
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(destination, rel), 0o755)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unsupported backup file %s", path)
		}
		return copyFile(path, filepath.Join(destination, rel))
	})
}

func copyFile(source, destination string) error {
	if err := pathpolicy.CheckPath(source); err != nil {
		return err
	}
	if err := pathpolicy.CheckPath(destination); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file")
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func fileHash(path string) (string, error) {
	if err := pathpolicy.CheckPath(path); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func portablePayloadPath(value string) bool {
	normalized, err := pathpolicy.NormalizeRelative(value)
	if err != nil || normalized != value {
		return false
	}
	if value == config.FileName || value == durableJSONLPath {
		return true
	}
	for _, dir := range canonicalExportDirs {
		if strings.HasPrefix(value, dir+"/") {
			return true
		}
	}
	return false
}

func validateCopyBoundary(p *project.Project, destination string) error {
	if err := pathpolicy.Disjoint(p.Dir, destination); err != nil {
		return err
	}
	if err := project.ValidatePaths(p.Dir); err != nil {
		return err
	}
	for _, rel := range []string{"story.toml", project.StoryDBPath, project.SourceOriginalDir, project.ImportRecordsDir, project.ManuscriptDir, project.ModelDir, project.ReviewsDir, project.PromptsDir, "author"} {
		source, err := pathpolicy.Resolve(p.Dir, rel)
		if err != nil {
			return err
		}
		if err := pathpolicy.CheckTree(source); err != nil {
			return err
		}
	}
	return nil
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Now is retained for callers that need a timestamped backup name without
// making the export payload non-deterministic.
func Now() string { return time.Now().UTC().Format("20060102T150405Z") }
