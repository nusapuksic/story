package importmd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
)

func TestImportRejectsEscapingSourceManifestWithoutCanonicalMutation(t *testing.T) {
	p := newTestProject(t)
	parent := t.TempDir()
	source := filepath.Join(parent, "source")
	if err := os.MkdirAll(source, 0755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.md")
	if err := os.WriteFile(outside, []byte("# Outside\n\nSecret.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "toc.toml"), []byte("version = 1\n[[chapter]]\nfile = \"../outside.md\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(p, source, Options{}); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
		t.Fatalf("escaping source manifest accepted: %v", err)
	}
	if _, err := os.Stat(p.Path(project.TOCPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unsafe import changed manuscript: %v", err)
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "# Outside\n\nSecret.\n" {
		t.Fatalf("unsafe import changed outside source: %q %v", data, err)
	}
}
