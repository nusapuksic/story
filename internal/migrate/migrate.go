// Package migrate converts a marker-based v0.1 project into the durable v0.2
// manuscript format through an explicit, recoverable operation.
package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/config"
	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/store"
)

type Preview struct {
	NeedsMigration bool               `json:"needs_migration"`
	Chapters       int                `json:"chapters"`
	Paragraphs     int                `json:"paragraphs"`
	Markers        int                `json:"marker_lines"`
	Conflicts      []Conflict         `json:"conflicts,omitempty"`
	Mappings       []ParagraphMapping `json:"paragraph_mappings,omitempty"`
	BackupDir      string             `json:"backup_dir,omitempty"`
	ReportPath     string             `json:"report_path,omitempty"`
}

// Conflict is an ambiguity that must be resolved explicitly before a legacy
// project is changed. The key is stable enough to place in a resolutions file.
type Conflict struct {
	Key     string `json:"key"`
	Message string `json:"message"`
}

// ParagraphMapping records how an embedded v0.1 paragraph marker became a
// durable v0.2 paragraph identity. It is written to the migration report.
type ParagraphMapping struct {
	ChapterID         string `json:"chapter_id"`
	SourceKey         string `json:"source_key"`
	SourcePath        string `json:"source_path"`
	BlockOrdinal      int    `json:"block_ordinal"`
	LegacyParagraphID string `json:"legacy_paragraph_id"`
	ParagraphID       string `json:"paragraph_id"`
	Resolution        string `json:"resolution,omitempty"`
}

// Resolution deliberately does not accept a caller-provided ID. A human can
// authorize replacing an ambiguous duplicate, but Story remains the authority
// that assigns the replacement identifier.
type Resolution struct {
	ChapterID    string `json:"chapter_id"`
	BlockOrdinal int    `json:"block_ordinal"`
	Action       string `json:"action"`
}

type resolutionFile struct {
	Resolutions []Resolution `json:"resolutions"`
}

// LoadResolutions reads an explicit author-approved ambiguity resolution.
func LoadResolutions(path string) ([]Resolution, error) {
	if err := pathpolicy.CheckPath(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read migration resolutions: %w", err)
	}
	var file resolutionFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("read migration resolutions: %w", err)
	}
	seen := map[string]bool{}
	for _, resolution := range file.Resolutions {
		key := resolutionKey(resolution.ChapterID, resolution.BlockOrdinal)
		if strings.TrimSpace(resolution.ChapterID) == "" || resolution.BlockOrdinal <= 0 || resolution.Action != "assign_new_id" || seen[key] {
			return nil, fmt.Errorf("read migration resolutions: invalid resolution %q", key)
		}
		seen[key] = true
	}
	return file.Resolutions, nil
}

func Inspect(p *project.Project) (Preview, []*manuscript.Chapter, error) {
	return inspect(p, nil, false)
}

// InspectWithResolutions previews migration after applying only explicit
// ambiguity choices. It never writes a project; replacement IDs are assigned
// only by a mutating migration run.
func InspectWithResolutions(p *project.Project, resolutions []Resolution) (Preview, []*manuscript.Chapter, error) {
	return inspect(p, resolutions, false)
}

func inspect(p *project.Project, resolutions []Resolution, assignReplacementIDs bool) (Preview, []*manuscript.Chapter, error) {
	if err := project.ValidatePaths(p.Dir); err != nil {
		return Preview{}, nil, err
	}
	if p.Config.Version == 2 {
		return Preview{}, nil, nil
	}
	if p.Config.Version != 1 {
		return Preview{}, nil, fmt.Errorf("migrate: unsupported project version %d", p.Config.Version)
	}
	if _, err := os.Stat(p.Path(project.StoryDBPath)); err == nil {
		return Preview{}, nil, errors.New("migrate: legacy project unexpectedly already has story.sqlite")
	} else if !errors.Is(err, os.ErrNotExist) {
		return Preview{}, nil, err
	}
	toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
	if err != nil {
		return Preview{}, nil, err
	}
	preview := Preview{NeedsMigration: true, Chapters: len(toc.Chapters)}
	seen := map[string]bool{}
	resolutionByKey := make(map[string]Resolution, len(resolutions))
	for _, resolution := range resolutions {
		key := resolutionKey(resolution.ChapterID, resolution.BlockOrdinal)
		if _, duplicate := resolutionByKey[key]; duplicate || resolution.Action != "assign_new_id" || resolution.ChapterID == "" || resolution.BlockOrdinal <= 0 {
			return Preview{}, nil, fmt.Errorf("migrate: invalid explicit resolution %q", key)
		}
		resolutionByKey[key] = resolution
	}
	chapters := make([]*manuscript.Chapter, 0, len(toc.Chapters))
	for _, entry := range toc.Chapters {
		chapter, err := manuscript.LoadChapterLegacy(p.Path(project.ManuscriptDir), entry, p.Config.Manuscript.SceneBreakMarkers)
		if err != nil {
			return Preview{}, nil, err
		}
		citableOrdinal := 0
		for i := range chapter.Blocks {
			block := &chapter.Blocks[i]
			if block.Type.Citable() {
				citableOrdinal++
				legacyID := block.ParagraphID
				mapping := ParagraphMapping{ChapterID: chapter.ID, SourceKey: chapter.SourceKey, SourcePath: chapter.File, BlockOrdinal: citableOrdinal, LegacyParagraphID: legacyID, ParagraphID: legacyID}
				if seen[legacyID] {
					key := resolutionKey(chapter.ID, citableOrdinal)
					if _, approved := resolutionByKey[key]; !approved {
						preview.Conflicts = append(preview.Conflicts, Conflict{Key: key, Message: fmt.Sprintf("duplicate paragraph identifier %q; add action assign_new_id for this block", legacyID)})
					} else if assignReplacementIDs {
						block.ParagraphID = ids.NewParagraphID()
						mapping.ParagraphID = block.ParagraphID
						mapping.Resolution = "assign_new_id"
					} else {
						mapping.Resolution = "assign_new_id (will be assigned during migration)"
					}
				}
				seen[block.ParagraphID] = true
				preview.Paragraphs++
				preview.Mappings = append(preview.Mappings, mapping)
			}
		}
		chapterPath, err := pathpolicy.Resolve(p.Path(project.ManuscriptDir), entry.File)
		if err != nil {
			return Preview{}, nil, err
		}
		data, err := os.ReadFile(chapterPath)
		if err != nil {
			return Preview{}, nil, err
		}
		_, markers := manuscript.StripLegacyParagraphMarkers(data)
		preview.Markers += markers
		chapters = append(chapters, chapter)
	}
	if len(preview.Conflicts) != 0 {
		sort.Slice(preview.Conflicts, func(i, j int) bool { return preview.Conflicts[i].Key < preview.Conflicts[j].Key })
	}
	return preview, chapters, nil
}

// Run returns a nonmutating preview when dryRun is true, otherwise publishes
// clean Markdown, a staged durable database, and v2 config under a journal.
func Run(p *project.Project, dryRun bool) (Preview, error) {
	return RunWithResolutions(p, dryRun, nil)
}

// RunWithResolutions migrates a legacy project only after all ambiguity is
// explicitly resolved. It creates and verifies a pre-migration snapshot before
// touching canonical files.
func RunWithResolutions(p *project.Project, dryRun bool, resolutions []Resolution) (Preview, error) {
	preview, chapters, err := inspect(p, resolutions, !dryRun)
	if err != nil || !preview.NeedsMigration || dryRun {
		return preview, err
	}
	if len(preview.Conflicts) != 0 {
		return preview, fmt.Errorf("migrate: %d ambiguity conflict(s) require --resolutions", len(preview.Conflicts))
	}
	runID := "migrate-" + ids.NewULID()
	recordRel := filepath.ToSlash(filepath.Join(project.ImportRecordsDir, runID))
	stageRel := filepath.ToSlash(filepath.Join(recordRel, "migration-stage"))
	backupRel := filepath.ToSlash(filepath.Join(recordRel, "migration-backup"))
	stage := p.Path(filepath.FromSlash(stageRel))
	backup := p.Path(filepath.FromSlash(backupRel))
	preview.BackupDir = backupRel
	preview.ReportPath = filepath.ToSlash(filepath.Join(recordRel, "migration-report.json"))
	if err := createVerifiedBackup(p, backup); err != nil {
		return Preview{}, err
	}
	if err := stageMigration(p, stage, chapters); err != nil {
		return Preview{}, err
	}
	journal := recovery.Journal{Version: 1, Kind: "legacy-migration", RunID: runID, State: recovery.StatePrepared, StageDir: stageRel, BackupDir: backupRel}
	if err := recovery.Write(p.Dir, journal); err != nil {
		return Preview{}, err
	}
	journal.State = recovery.StateInstalling
	if err := recovery.Write(p.Dir, journal); err != nil {
		return Preview{}, err
	}
	if err := installFiles(p, stage, backup); err != nil {
		return Preview{}, err
	}
	journal.State = recovery.StateFilesInstalled
	if err := recovery.Write(p.Dir, journal); err != nil {
		return Preview{}, err
	}
	if err := installDatabaseAndConfig(p, stage, backup); err != nil {
		return Preview{}, err
	}
	journal.State = recovery.StateDatabaseCommitted
	if err := recovery.Write(p.Dir, journal); err != nil {
		return Preview{}, err
	}
	if err := store.Rebuild(&project.Project{Dir: p.Dir, Config: v2Config(p.Config)}); err != nil {
		return Preview{}, err
	}
	if err := writeReport(p, preview, runID); err != nil {
		return Preview{}, err
	}
	journal.State = recovery.StateComplete
	if err := recovery.Write(p.Dir, journal); err != nil {
		return Preview{}, err
	}
	// Keep the verified pre-migration backup for the documented rollback path.
	_ = os.RemoveAll(stage)
	return preview, nil
}

func stageMigration(p *project.Project, stage string, chapters []*manuscript.Chapter) error {
	if err := pathpolicy.CheckTree(stage); err != nil {
		return err
	}
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	manuscriptStage := filepath.Join(stage, project.ManuscriptDir)
	if err := os.MkdirAll(filepath.Join(manuscriptStage, "chapters"), 0o755); err != nil {
		return err
	}
	tocData, err := os.ReadFile(p.Path(project.TOCPath))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(manuscriptStage, "toc.toml"), tocData, 0o644); err != nil {
		return err
	}
	for _, chapter := range chapters {
		source, err := pathpolicy.Resolve(p.Path(project.ManuscriptDir), chapter.File)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		clean, _ := manuscript.StripLegacyParagraphMarkers(data)
		target, err := pathpolicy.Resolve(manuscriptStage, chapter.File)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, clean, 0o644); err != nil {
			return err
		}
	}
	repo, err := manuscriptrepo.Initialize(filepath.Join(stage, project.StoryDBPath), manuscriptrepo.ProjectMetadata{ProjectID: p.Config.ProjectID})
	if err != nil {
		return err
	}
	if err := repo.StoreBaseline(chapters); err != nil {
		repo.Close()
		return err
	}
	if err := repo.Close(); err != nil {
		return err
	}
	cfg := v2Config(p.Config)
	return config.Save(stage, cfg)
}

func installFiles(p *project.Project, stage, backup string) error {
	if err := removeExisting(p.Path(project.ChaptersDir)); err != nil {
		return err
	}
	if err := removeExisting(p.Path(project.TOCPath)); err != nil {
		return err
	}
	if err := move(filepath.Join(stage, project.ChaptersDir), p.Path(project.ChaptersDir)); err != nil {
		return err
	}
	return move(filepath.Join(stage, project.TOCPath), p.Path(project.TOCPath))
}

func installDatabaseAndConfig(p *project.Project, stage, backup string) error {
	if err := removeExisting(p.Path(config.FileName)); err != nil {
		return err
	}
	if err := move(filepath.Join(stage, project.StoryDBPath), p.Path(project.StoryDBPath)); err != nil {
		return err
	}
	return move(filepath.Join(stage, config.FileName), p.Path(config.FileName))
}

func move(source, target string) error {
	if err := pathpolicy.CheckPath(source); err != nil {
		return err
	}
	if err := pathpolicy.CheckPath(target); err != nil {
		return err
	}
	if _, err := os.Stat(source); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.Rename(source, target)
}
func v2Config(cfg config.Config) config.Config { cfg.Version = 2; return cfg }

func resolutionKey(chapterID string, ordinal int) string {
	return fmt.Sprintf("%s/%d", chapterID, ordinal)
}

type backupManifest struct {
	Version   int               `json:"version"`
	CreatedAt string            `json:"created_at"`
	Files     map[string]string `json:"files"`
}

func createVerifiedBackup(p *project.Project, backup string) error {
	if err := project.ValidatePaths(p.Dir); err != nil {
		return err
	}
	if err := pathpolicy.CheckTree(backup); err != nil {
		return err
	}
	if err := os.RemoveAll(backup); err != nil {
		return fmt.Errorf("prepare migration backup: %w", err)
	}
	if err := os.MkdirAll(backup, 0o755); err != nil {
		return err
	}
	paths := []string{config.FileName, project.ManuscriptDir, project.ModelDir, project.ReviewsDir, project.PromptsDir, project.SourceOriginalDir, project.IndexPath}
	manifest := backupManifest{Version: 1, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Files: map[string]string{}}
	for _, rel := range paths {
		if err := copySnapshotPath(p.Dir, backup, rel, manifest.Files); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(backup, "backup-manifest.json"), append(data, '\n'), 0o644); err != nil {
		return err
	}
	return verifyBackup(backup)
}

func copySnapshotPath(root, backup, rel string, hashes map[string]string) error {
	source := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("migration backup: symlink %s is not supported", rel)
	}
	if !info.IsDir() {
		return copySnapshotFile(root, backup, rel, hashes)
	}
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("migration backup: symlink %s is not supported", path)
		}
		relPath, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		return copySnapshotFile(root, backup, filepath.ToSlash(relPath), hashes)
	})
}

func copySnapshotFile(root, backup, rel string, hashes map[string]string) error {
	source, err := pathpolicy.Resolve(root, rel)
	if err != nil {
		return err
	}
	target, err := pathpolicy.Resolve(backup, rel)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return err
	}
	hash := sha256.Sum256(data)
	hashes[filepath.ToSlash(rel)] = hex.EncodeToString(hash[:])
	return nil
}

func verifyBackup(backup string) error {
	if err := pathpolicy.CheckTree(backup); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(backup, "backup-manifest.json"))
	if err != nil {
		return fmt.Errorf("verify migration backup: %w", err)
	}
	var manifest backupManifest
	if err := json.Unmarshal(data, &manifest); err != nil || manifest.Version != 1 {
		return errors.New("verify migration backup: invalid manifest")
	}
	for rel, expected := range manifest.Files {
		resolved, err := pathpolicy.Resolve(backup, rel)
		if err != nil {
			return err
		}
		actual, err := os.ReadFile(resolved)
		if err != nil {
			return fmt.Errorf("verify migration backup %s: %w", rel, err)
		}
		hash := sha256.Sum256(actual)
		if hex.EncodeToString(hash[:]) != expected {
			return fmt.Errorf("verify migration backup: hash mismatch for %s", rel)
		}
	}
	for _, required := range []string{config.FileName, project.TOCPath} {
		if _, ok := manifest.Files[required]; !ok {
			return fmt.Errorf("verify migration backup: missing required %s", required)
		}
	}
	return nil
}

func writeReport(p *project.Project, preview Preview, runID string) error {
	report := struct {
		Version        int     `json:"version"`
		RunID          string  `json:"run_id"`
		MigratedAt     string  `json:"migrated_at"`
		BackupVerified bool    `json:"backup_verified"`
		Preview        Preview `json:"migration"`
	}{Version: 1, RunID: runID, MigratedAt: time.Now().UTC().Format(time.RFC3339Nano), BackupVerified: true, Preview: preview}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	path := p.Path(filepath.FromSlash(preview.ReportPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".migration-report.*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func removeExisting(path string) error {
	if err := pathpolicy.CheckTree(path); err != nil {
		return err
	}
	if err := os.RemoveAll(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// CopyFile is retained here for future backup expansion and keeps migration's
// filesystem boundary explicit.
func copyFile(source, target string) error {
	if err := pathpolicy.CheckPath(source); err != nil {
		return err
	}
	if err := pathpolicy.CheckPath(target); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
