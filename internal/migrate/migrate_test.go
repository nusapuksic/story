package migrate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/config"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

const markerA = "p-01ARZ3NDEKTSV4RRFFQ69G5FAV"
const markerB = "p-01ARZ3NDEKTSV4RRFFQ69G5FAW"

func TestRunMigratesLegacyMarkersWithoutChangingOtherBytes(t *testing.T) {
	p := legacyFixture(t, markerA, markerB)
	chapterPath := p.Path("manuscript/chapters/ch-0001.md")
	before, err := os.ReadFile(chapterPath)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := Run(p, true)
	if err != nil {
		t.Fatal(err)
	}
	if !preview.NeedsMigration || preview.Paragraphs != 2 || preview.Markers != 2 {
		t.Fatalf("preview = %#v", preview)
	}
	afterDry, _ := os.ReadFile(chapterPath)
	if string(afterDry) != string(before) {
		t.Fatal("dry-run changed chapter")
	}
	preview, err = Run(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if !preview.NeedsMigration {
		t.Fatal("migration was unexpectedly a no-op")
	}
	clean, err := os.ReadFile(chapterPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(clean), "story:paragraph") || !strings.Contains(string(clean), "<!-- ordinary comment -->") || !strings.Contains(string(clean), "\r\n") {
		t.Fatalf("cleaned chapter did not preserve non-marker bytes: %q", clean)
	}
	opened, err := project.Open(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Config.Version != 2 {
		t.Fatalf("version = %d, want 2", opened.Config.Version)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	chapters, err := repo.CurrentChapters()
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{chapters[0].Blocks[0].ParagraphID, chapters[0].Blocks[1].ParagraphID}; strings.Join(got, ",") != markerA+","+markerB {
		t.Fatalf("paragraph IDs = %v", got)
	}
	entries, err := os.ReadDir(p.Path(project.ImportRecordsDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "migrate-") {
		t.Fatalf("migration backup record = %#v", entries)
	}
	if _, err := os.Stat(p.Path(filepath.Join(project.ImportRecordsDir, entries[0].Name(), "migration-backup", "story.toml"))); err != nil {
		t.Fatalf("migration backup config: %v", err)
	}
	backup := p.Path(filepath.Join(project.ImportRecordsDir, entries[0].Name(), "migration-backup"))
	if err := verifyBackup(backup); err != nil {
		t.Fatalf("verified migration backup: %v", err)
	}
	reportPath := p.Path(filepath.Join(project.ImportRecordsDir, entries[0].Name(), "migration-report.json"))
	data, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("migration report: %v", err)
	}
	var report struct {
		BackupVerified bool    `json:"backup_verified"`
		Preview        Preview `json:"migration"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if !report.BackupVerified || len(report.Preview.Mappings) != 2 || report.Preview.Mappings[0].SourcePath != "chapters/ch-0001.md" {
		t.Fatalf("migration report = %#v", report)
	}
	if again, err := Run(opened, false); err != nil || again.NeedsMigration {
		t.Fatalf("repeat migration = %#v, %v", again, err)
	}
}

func TestInspectReportsDuplicateLegacyParagraphIDAndRequiresExplicitResolution(t *testing.T) {
	p := legacyFixture(t, markerA, markerA)
	preview, _, err := Inspect(p)
	if err != nil || len(preview.Conflicts) != 1 || preview.Conflicts[0].Key != "ch-0001/2" {
		t.Fatalf("Inspect = %#v, %v", preview, err)
	}
	if _, err := Run(p, false); err == nil || !strings.Contains(err.Error(), "ambiguity") {
		t.Fatalf("Run error = %v", err)
	}
	if _, err := os.Stat(p.Path(project.StoryDBPath)); !os.IsNotExist(err) {
		t.Fatalf("inspection created durable DB: %v", err)
	}
	preview, err = RunWithResolutions(p, false, []Resolution{{ChapterID: "ch-0001", BlockOrdinal: 2, Action: "assign_new_id"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Mappings) != 2 || preview.Mappings[1].ParagraphID == markerA || preview.Mappings[1].Resolution != "assign_new_id" {
		t.Fatalf("resolved mapping = %#v", preview.Mappings)
	}
}

func legacyFixture(t *testing.T, first, second string) *project.Project {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default("legacy-project", "Legacy", "en")
	cfg.Version = 1
	if err := config.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "manuscript", "chapters"), 0o755); err != nil {
		t.Fatal(err)
	}
	chapter := "# Legacy\r\n\r\n<!-- story:paragraph id=\"" + first + "\" -->\r\nFirst paragraph.\r\n<!-- ordinary comment -->\r\n\r\n<!-- story:paragraph id=\"" + second + "\" -->\r\nSecond paragraph.\r\n"
	if err := os.WriteFile(filepath.Join(dir, "manuscript", "chapters", "ch-0001.md"), []byte(chapter), 0o644); err != nil {
		t.Fatal(err)
	}
	toc := manuscript.TOC{Version: 1, Chapters: []manuscript.TOCEntry{{ID: "ch-0001", Order: 1, Title: "Legacy", File: "chapters/ch-0001.md", SourceKey: "legacy.md"}}}
	if err := manuscript.SaveTOC(filepath.Join(dir, "manuscript", "toc.toml"), toc); err != nil {
		t.Fatal(err)
	}
	return &project.Project{Dir: dir, Config: cfg}
}
