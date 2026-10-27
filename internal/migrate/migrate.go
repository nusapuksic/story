// Package migrate converts a marker-based v0.1 project into the durable v0.2
// manuscript format through an explicit, recoverable operation.
package migrate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/nusapuksic/story/internal/config"
	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/store"
)

type Preview struct {
	NeedsMigration bool `json:"needs_migration"`
	Chapters       int  `json:"chapters"`
	Paragraphs     int  `json:"paragraphs"`
	Markers        int  `json:"marker_lines"`
}

func Inspect(p *project.Project) (Preview, []*manuscript.Chapter, error) {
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
	chapters := make([]*manuscript.Chapter, 0, len(toc.Chapters))
	for _, entry := range toc.Chapters {
		chapter, err := manuscript.LoadChapterLegacy(p.Path(project.ManuscriptDir), entry, p.Config.Manuscript.SceneBreakMarkers)
		if err != nil {
			return Preview{}, nil, err
		}
		for _, block := range chapter.Blocks {
			if block.Type.Citable() {
				if seen[block.ParagraphID] {
					return Preview{}, nil, fmt.Errorf("migrate: duplicate paragraph identifier %q", block.ParagraphID)
				}
				seen[block.ParagraphID] = true
				preview.Paragraphs++
			}
		}
		data, err := os.ReadFile(p.Path(filepath.Join(project.ManuscriptDir, filepath.FromSlash(entry.File))))
		if err != nil {
			return Preview{}, nil, err
		}
		_, markers := manuscript.StripLegacyParagraphMarkers(data)
		preview.Markers += markers
		chapters = append(chapters, chapter)
	}
	return preview, chapters, nil
}

// Run returns a nonmutating preview when dryRun is true, otherwise publishes
// clean Markdown, a staged durable database, and v2 config under a journal.
func Run(p *project.Project, dryRun bool) (Preview, error) {
	preview, chapters, err := Inspect(p)
	if err != nil || !preview.NeedsMigration || dryRun {
		return preview, err
	}
	runID := "migrate-" + ids.NewULID()
	recordRel := filepath.ToSlash(filepath.Join(project.ImportRecordsDir, runID))
	stageRel := filepath.ToSlash(filepath.Join(recordRel, "migration-stage"))
	backupRel := filepath.ToSlash(filepath.Join(recordRel, "migration-backup"))
	stage := p.Path(filepath.FromSlash(stageRel))
	backup := p.Path(filepath.FromSlash(backupRel))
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
	journal.State = recovery.StateComplete
	if err := recovery.Write(p.Dir, journal); err != nil {
		return Preview{}, err
	}
	// Keep the verified pre-migration backup for the documented rollback path.
	_ = os.RemoveAll(stage)
	return preview, nil
}

func stageMigration(p *project.Project, stage string, chapters []*manuscript.Chapter) error {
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
		source := p.Path(filepath.Join(project.ManuscriptDir, filepath.FromSlash(chapter.File)))
		data, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		clean, _ := manuscript.StripLegacyParagraphMarkers(data)
		target := filepath.Join(manuscriptStage, filepath.FromSlash(chapter.File))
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
	if err := os.MkdirAll(filepath.Join(backup, project.ManuscriptDir), 0o755); err != nil {
		return err
	}
	if err := move(p.Path(project.ChaptersDir), filepath.Join(backup, project.ChaptersDir)); err != nil {
		return err
	}
	if err := move(p.Path(project.TOCPath), filepath.Join(backup, project.TOCPath)); err != nil {
		return err
	}
	if err := move(filepath.Join(stage, project.ChaptersDir), p.Path(project.ChaptersDir)); err != nil {
		return err
	}
	return move(filepath.Join(stage, project.TOCPath), p.Path(project.TOCPath))
}

func installDatabaseAndConfig(p *project.Project, stage, backup string) error {
	if err := os.MkdirAll(backup, 0o755); err != nil {
		return err
	}
	if err := move(p.Path(config.FileName), filepath.Join(backup, config.FileName)); err != nil {
		return err
	}
	if err := move(filepath.Join(stage, project.StoryDBPath), p.Path(project.StoryDBPath)); err != nil {
		return err
	}
	return move(filepath.Join(stage, config.FileName), p.Path(config.FileName))
}

func move(source, target string) error {
	if _, err := os.Stat(source); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.Rename(source, target)
}
func v2Config(cfg config.Config) config.Config { cfg.Version = 2; return cfg }

// CopyFile is retained here for future backup expansion and keeps migration's
// filesystem boundary explicit.
func copyFile(source, target string) error {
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
