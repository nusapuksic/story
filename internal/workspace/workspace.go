// Package workspace owns the project operations shared by CLI and agent
// adapters. It composes existing services rather than duplicating their state
// machines, and binds external filesystem access to explicit caller grants.
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/config"
	"github.com/nusapuksic/story/internal/importmd"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/migrate"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/portable"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/store"
	"github.com/nusapuksic/story/internal/syncmanuscript"
)

type Options struct {
	SourceRoots []string
	OutputRoots []string
}

// Service is bound to one project root. Source/output grants are copied on
// construction; a tool invocation cannot change the binding.
type Service struct {
	Root    string
	sources []string
	outputs []string
}

func New(root string, options Options) (*Service, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("%w: project root is required", pathpolicy.ErrPathNotAllowed)
	}
	abs, err := pathpolicy.Canonical(root)
	if err != nil {
		return nil, err
	}
	if err := pathpolicy.CheckPath(abs); err != nil {
		return nil, err
	}
	if info, err := os.Stat(abs); err == nil && !info.IsDir() {
		return nil, fmt.Errorf("%w: project root is not a directory", pathpolicy.ErrPathNotAllowed)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	s := &Service{Root: filepath.Clean(abs)}
	for _, roots := range []struct {
		input  []string
		output *[]string
	}{{options.SourceRoots, &s.sources}, {options.OutputRoots, &s.outputs}} {
		for _, value := range roots.input {
			if strings.TrimSpace(value) == "" {
				return nil, fmt.Errorf("%w: empty root grant", pathpolicy.ErrPathNotAllowed)
			}
			root, err := pathpolicy.Canonical(value)
			if err != nil {
				return nil, err
			}
			if err := pathpolicy.CheckPath(root); err != nil {
				return nil, err
			}
			*roots.output = append(*roots.output, filepath.Clean(root))
		}
	}
	return s, nil
}

func (s *Service) allowed(value string, roots []string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%w: path is required", pathpolicy.ErrPathNotAllowed)
	}
	abs, err := pathpolicy.Canonical(value)
	if err != nil {
		return "", err
	}
	for _, root := range roots {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			continue
		}
		if rel == "." {
			if err := pathpolicy.CheckPath(abs); err != nil {
				return "", err
			}
			return filepath.Clean(abs), nil
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		return pathpolicy.Resolve(root, rel)
	}
	return "", fmt.Errorf("%w: path is outside the configured roots", pathpolicy.ErrPathNotAllowed)
}

func (s *Service) portableSource(value string) (string, error) {
	roots := append([]string{s.Root}, s.sources...)
	// An output grant also permits reading artifacts for verification and restore.
	roots = append(roots, s.outputs...)
	return s.allowed(value, roots)
}

func (s *Service) destination(value string) (string, error) {
	destination, err := s.allowed(value, append([]string{s.Root}, s.outputs...))
	if err != nil {
		return "", err
	}
	if err := pathpolicy.Disjoint(s.Root, destination); err != nil {
		return "", err
	}
	return destination, nil
}

func (s *Service) Open() (*project.Project, error) {
	return project.OpenInspect(s.Root)
}

// openForMutation preflights existing projects before creating lock metadata.
// Reopening under the lock catches changes while waiting for admission.
func (s *Service) openForMutation(operation string) (*project.Project, func() error, error) {
	initial, err := s.Open()
	if err != nil {
		return nil, nil, err
	}
	unlock, err := reviewlog.LockProject(s.Root)
	if err != nil {
		return nil, nil, fmt.Errorf("lock project for %s: %w", operation, err)
	}
	p, err := s.Open()
	if err == nil && p.Config.ProjectID != initial.Config.ProjectID {
		err = fmt.Errorf("%w: project identity changed while waiting for %s", project.ErrInvalidProject, operation)
	}
	if err != nil {
		_ = unlock()
		return nil, nil, err
	}
	return p, unlock, nil
}

func (s *Service) Init(options project.InitOptions) (*project.Project, error) {
	unlock, err := project.LockForProvisioning(s.Root, !options.Force)
	if errors.Is(err, project.ErrNotEmpty) {
		return nil, fmt.Errorf("init %s: %w (use --force to initialize anyway)", s.Root, err)
	}
	if err != nil {
		return nil, err
	}
	defer unlock()
	p, err := project.Init(s.Root, options)
	if err != nil {
		return nil, err
	}
	if err := store.Rebuild(p); err != nil {
		return nil, err
	}
	return p, nil
}

type Status struct {
	Title      string `json:"title"`
	ProjectID  string `json:"project_id"`
	Chapters   int    `json:"chapters"`
	Paragraphs int    `json:"paragraphs"`
	LastImport string `json:"last_import"`
}

func (s *Service) Status() (Status, error) {
	p, err := s.Open()
	if err != nil {
		return Status{}, err
	}
	durable, err := manuscriptrepo.OpenReadOnly(p.Path(project.StoryDBPath))
	if err != nil {
		return Status{}, err
	}
	metadata, metadataErr := durable.Metadata()
	_ = durable.Close()
	if metadataErr != nil {
		return Status{}, metadataErr
	}
	if metadata.ProjectID != p.Config.ProjectID {
		return Status{}, fmt.Errorf("%w: durable project identity differs from configuration", project.ErrInvalidProject)
	}
	index, err := store.OpenReadOnly(p.Path(project.IndexPath))
	if err != nil {
		return Status{}, err
	}
	defer index.Close()
	chapters, paragraphs, err := index.Counts()
	if err != nil {
		return Status{}, err
	}
	result := Status{Title: p.Config.Title, ProjectID: p.Config.ProjectID, Chapters: chapters, Paragraphs: paragraphs}
	last, err := index.LastImport()
	if err == nil {
		result.LastImport = last.RunID
	} else if !errors.Is(err, store.ErrNotFound) {
		return Status{}, err
	}
	return result, nil
}

type Check struct {
	Label  string `json:"label"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

type HealthReport struct {
	Checks []Check `json:"checks"`
	Issues int     `json:"issues"`
}

func (s *Service) Health() (HealthReport, error) {
	report := HealthReport{Checks: []Check{}}
	var failures []error
	check := func(label string, err error, detail string) {
		if err != nil {
			report.Issues++
			failures = append(failures, err)
			if detail == "" {
				detail = err.Error()
			}
		} else {
			detail = ""
		}
		report.Checks = append(report.Checks, Check{Label: label, OK: err == nil, Detail: detail})
	}
	p, err := s.Open()
	check("project configuration", err, "")
	if err != nil {
		return report, fmt.Errorf("doctor: %w", err)
	}
	check("author context journal", authorcontext.Validate(p.Dir), "")
	candidateErr := candidate.Validate(p.Dir)
	check("analysis candidate journals", candidateErr, "")
	durable, durableErr := manuscriptrepo.OpenReadOnly(p.Path(project.StoryDBPath))
	check("durable story database", durableErr, "")
	if durableErr == nil {
		metadata, metadataErr := durable.Metadata()
		if metadataErr == nil && metadata.ProjectID != p.Config.ProjectID {
			metadataErr = fmt.Errorf("%w: durable project identity differs from configuration", project.ErrInvalidProject)
		}
		check("durable project metadata", metadataErr, "")
		_ = durable.Close()
		if candidateErr == nil {
			check("analysis candidate task bindings", analysis.New(p).ValidatePublications(), "")
		}
	}
	for _, dir := range []string{project.ManuscriptDir, project.ModelDir} {
		_, err := os.Stat(p.Path(dir))
		check(dir, err, "directory missing")
	}
	_, tocErr := os.Stat(p.Path(project.TOCPath))
	check("manuscript imported", tocErr, "run 'story import md' first")
	index, indexErr := store.OpenReadOnly(p.Path(project.IndexPath))
	check("SQLite index", indexErr, "")
	if indexErr == nil {
		chapters, paragraphs, countErr := index.Counts()
		if countErr == nil && chapters == 0 {
			countErr = errors.New("manuscript has no indexed chapters")
		}
		check("manuscript indexed", countErr, fmt.Sprintf("%d chapters, %d paragraphs", chapters, paragraphs))
		_ = index.Close()
	}
	if report.Issues != 0 {
		return report, fmt.Errorf("doctor: %d issue(s) found: %w", report.Issues, errors.Join(failures...))
	}
	return report, nil
}

type Inspection struct {
	Directory                 string       `json:"directory"`
	Initialized               bool         `json:"initialized"`
	ProjectID                 string       `json:"project_id,omitempty"`
	Title                     string       `json:"title,omitempty"`
	ProjectVersion            int          `json:"project_version,omitempty"`
	RecoveryRequired          bool         `json:"recovery_required"`
	StorageUpgradeRequired    bool         `json:"storage_upgrade_required"`
	ProjectionMissing         bool         `json:"projection_missing"`
	ProjectionRebuildRequired bool         `json:"projection_rebuild_required"`
	Health                    HealthReport `json:"health"`
}

// Inspect reports repair requirements without repairing the project. Recovery
// may block Open, so the inspection starts with guarded configuration instead.
func (s *Service) Inspect() (Inspection, error) {
	result := Inspection{Directory: s.Root, Health: HealthReport{Checks: []Check{}}}
	if err := project.ValidatePaths(s.Root); err != nil {
		return result, err
	}
	if _, err := os.Stat(filepath.Join(s.Root, config.FileName)); errors.Is(err, os.ErrNotExist) {
		return result, nil
	} else if err != nil {
		return result, err
	}
	cfg, err := config.Load(s.Root)
	if err != nil {
		return result, fmt.Errorf("%w: %v", project.ErrInvalidProject, err)
	}
	result.Initialized, result.ProjectID, result.Title, result.ProjectVersion = true, cfg.ProjectID, cfg.Title, cfg.Version
	if err := recovery.Check(s.Root); err != nil {
		if !errors.Is(err, recovery.ErrRecoveryRequired) {
			return result, err
		}
		result.RecoveryRequired = true
	}
	db, durableErr := manuscriptrepo.OpenReadOnly(filepath.Join(s.Root, project.StoryDBPath))
	if durableErr == nil {
		_ = db.Close()
	}
	result.StorageUpgradeRequired = errors.Is(durableErr, manuscriptrepo.ErrStorageUpgradeRequired)
	index, indexErr := store.OpenReadOnly(filepath.Join(s.Root, project.IndexPath))
	if indexErr == nil {
		_ = index.Close()
	}
	result.ProjectionMissing = errors.Is(indexErr, store.ErrProjectionMissing)
	result.ProjectionRebuildRequired = errors.Is(indexErr, store.ErrProjectionUpgradeRequired)
	result.Health, _ = s.Health()
	return result, nil
}

type UpgradeResult struct {
	SchemaVersion int `json:"schema_version"`
}

func (s *Service) Upgrade() (UpgradeResult, error) {
	p, unlock, err := s.openForMutation("upgrade")
	if err != nil {
		return UpgradeResult{}, err
	}
	defer unlock()
	repo, err := manuscriptrepo.Upgrade(p.Path(project.StoryDBPath))
	if err != nil {
		return UpgradeResult{}, err
	}
	if err := repo.Close(); err != nil {
		return UpgradeResult{}, err
	}
	return UpgradeResult{SchemaVersion: manuscriptrepo.CurrentSchemaVersion}, nil
}

func (s *Service) Import(source string, options importmd.Options, initIfMissing bool) (*importmd.Result, error) {
	roots := append([]string{s.Root}, s.sources...)
	source, err := s.allowed(source, roots)
	if err != nil {
		return nil, err
	}
	if err := pathpolicy.CheckTree(source); err != nil {
		return nil, err
	}
	if options.TOC != "" {
		options.TOC, err = s.allowed(options.TOC, roots)
		if err != nil {
			return nil, err
		}
	}
	p, err := s.openForImport(options.Title, initIfMissing)
	if err != nil {
		return nil, err
	}
	// importmd.Run owns its lock, including report writes on dry-run/error.
	return importmd.Run(p, source, options)
}

func (s *Service) openForImport(title string, initIfMissing bool) (*project.Project, error) {
	if !initIfMissing {
		return s.Open()
	}
	configPath, err := pathpolicy.Resolve(s.Root, config.FileName)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		return s.Open()
	}
	unlock, err := project.LockForProvisioning(s.Root, false)
	if err != nil {
		return nil, err
	}
	defer unlock()
	p, _, err := project.OpenOrInit(s.Root, project.InitOptions{Title: title})
	return p, err
}

type SyncResult struct {
	Plan      *syncmanuscript.Plan `json:"plan"`
	RunID     string               `json:"run_id,omitempty"`
	Committed bool                 `json:"committed"`
}

func (s *Service) Sync(dryRun bool) (SyncResult, error) {
	if dryRun {
		p, err := s.Open()
		if err != nil {
			return SyncResult{}, err
		}
		return syncProject(p, true)
	}
	p, unlock, err := s.openForMutation("sync")
	if err != nil {
		return SyncResult{}, err
	}
	defer unlock()
	return syncProject(p, false)
}

func syncProject(p *project.Project, dryRun bool) (SyncResult, error) {
	plan, err := syncmanuscript.BuildPlan(p)
	result := SyncResult{Plan: plan}
	if err != nil {
		return result, err
	}
	if len(plan.Conflicts) > 0 {
		return result, fmt.Errorf("%w: rerun after providing a supported explicit resolution", syncmanuscript.ErrConflict)
	}
	if dryRun {
		return result, nil
	}
	committed, err := syncmanuscript.Commit(p, plan)
	if err != nil {
		return result, err
	}
	result.RunID, result.Committed = committed.RunID, committed.Committed
	if committed.Committed {
		err = store.Rebuild(p)
	}
	return result, err
}

func (s *Service) Migrate(dryRun bool, resolutions []migrate.Resolution) (migrate.Preview, error) {
	if dryRun {
		p, err := s.Open()
		if err != nil {
			return migrate.Preview{}, err
		}
		preview, _, err := migrate.InspectWithResolutions(p, resolutions)
		return preview, err
	}
	p, unlock, err := s.openForMutation("migration")
	if err != nil {
		return migrate.Preview{}, err
	}
	defer unlock()
	return migrate.RunWithResolutions(p, false, resolutions)
}

func (s *Service) Recover() error {
	if err := project.ValidatePaths(s.Root); err != nil {
		return err
	}
	if _, err := os.Stat(s.Root); err != nil {
		return fmt.Errorf("recover project: %w: %v", project.ErrInvalidProject, err)
	}
	// Normal opening is intentionally skipped: recovery journals block it.
	unlock, err := reviewlog.LockProject(s.Root)
	if err != nil {
		return fmt.Errorf("lock project for recovery: %w", err)
	}
	defer unlock()
	if err := project.ValidatePaths(s.Root); err != nil {
		return err
	}
	return recovery.Recover(s.Root)
}

func (s *Service) RebuildIndex() error {
	p, unlock, err := s.openForMutation("index rebuild")
	if err != nil {
		return err
	}
	defer unlock()
	return store.Rebuild(p)
}

func (s *Service) Backup(destination string) error {
	destination, err := s.destination(destination)
	if err != nil {
		return err
	}
	p, unlock, err := s.openForMutation("backup")
	if err != nil {
		return err
	}
	defer unlock()
	return portable.Backup(p, destination)
}

func (s *Service) Export(destination string) (portable.Manifest, error) {
	destination, err := s.destination(destination)
	if err != nil {
		return portable.Manifest{}, err
	}
	p, unlock, err := s.openForMutation("export")
	if err != nil {
		return portable.Manifest{}, err
	}
	defer unlock()
	return portable.Export(p, destination)
}

func (s *Service) Verify(source string) (portable.Manifest, error) {
	source, err := s.portableSource(source)
	if err != nil {
		return portable.Manifest{}, err
	}
	if err := pathpolicy.CheckTree(source); err != nil {
		return portable.Manifest{}, err
	}
	return portable.Verify(source)
}

func (s *Service) Restore(source string) (*project.Project, error) {
	source, err := s.portableSource(source)
	if err != nil {
		return nil, err
	}
	if err := pathpolicy.Disjoint(source, s.Root); err != nil {
		return nil, err
	}
	if err := pathpolicy.CheckTree(source); err != nil {
		return nil, err
	}
	if err := pathpolicy.CheckPath(s.Root); err != nil {
		return nil, err
	}
	return portable.Restore(source, s.Root)
}
