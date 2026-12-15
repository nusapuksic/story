package portable

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/config"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
)

func TestPortableRejectsOverlappingDestinationsBeforeCreatingThem(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []struct {
		name string
		run  func(string) error
	}{{"export", func(destination string) error { _, err := Export(p, destination); return err }}, {"backup", func(destination string) error { return Backup(p, destination) }}} {
		destination := p.Path(operation.name)
		if err := operation.run(destination); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
			t.Fatalf("overlapping %s: %v", operation.name, err)
		}
		if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("overlapping %s created destination: %v", operation.name, err)
		}
	}
}

func TestVerifyRejectsUnsafeManifestBeforeRestoreCreatesDestination(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	exported := filepath.Join(t.TempDir(), "export")
	manifest, err := Export(p, exported)
	if err != nil {
		t.Fatal(err)
	}
	for _, unsafe := range []string{"..", "../outside", `..\outside`, `C:\outside`, `\\server\share`} {
		manifest.Files[unsafe] = "untrusted"
		if err := writeManifest(exported, manifest); err != nil {
			t.Fatal(err)
		}
		into := filepath.Join(t.TempDir(), "restored")
		if _, err := Restore(exported, into); err == nil {
			t.Fatalf("unsafe manifest %q restored", unsafe)
		}
		if _, err := os.Stat(into); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unsafe manifest created destination: %v", err)
		}
		delete(manifest.Files, unsafe)
	}
}

func TestRestorePreflightRejectsReservedPathsAndMismatchedConfig(t *testing.T) {
	dir := t.TempDir()
	p, err := project.Init(filepath.Join(dir, "project"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	exported := filepath.Join(dir, "export")
	manifest, err := Export(p, exported)
	if err != nil {
		t.Fatal(err)
	}
	rejectBeforeCreating := func() {
		t.Helper()
		into := filepath.Join(dir, "restored")
		if _, err := Restore(exported, into); !errors.Is(err, ErrInvalidExport) {
			t.Fatalf("restore = %v", err)
		}
		if _, err := os.Stat(into); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("invalid export created a destination: %v", err)
		}
	}
	const reserved = ".STORY/locks/mutation.lock"
	lock := filepath.Join(exported, filepath.FromSlash(reserved))
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, []byte("not a portable payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest.Files[reserved], err = fileHash(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeManifest(exported, manifest); err != nil {
		t.Fatal(err)
	}
	rejectBeforeCreating()

	delete(manifest.Files, reserved)
	cfg := p.Config
	cfg.ProjectID += "-different"
	if err := config.Save(exported, cfg); err != nil {
		t.Fatal(err)
	}
	manifest.Files[config.FileName], err = fileHash(filepath.Join(exported, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeManifest(exported, manifest); err != nil {
		t.Fatal(err)
	}
	rejectBeforeCreating()
}
