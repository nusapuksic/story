package pathpolicy

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRelativePathsRejectCrossPlatformEscapes(t *testing.T) {
	for _, value := range []string{"", ".", "..", "../outside", `..\outside`, "a/../outside", "/root", `C:\outside`, "C:outside", `\\server\share`, "file:stream", "NUL", "con.txt", "a/.. /outside", "trailing."} {
		t.Run(value, func(t *testing.T) {
			if _, err := NormalizeRelative(value); !errors.Is(err, ErrPathNotAllowed) {
				t.Fatalf("unsafe relative %q: %v", value, err)
			}
		})
	}
	if got, err := NormalizeRelative(`chapters\ch-0001.md`); err != nil || got != "chapters/ch-0001.md" {
		t.Fatalf("portable separators: %q %v", got, err)
	}
}

func TestResolveValidatesMissingDestinationsWithoutCreating(t *testing.T) {
	root := filepath.Join(t.TempDir(), "new-project")
	canonicalRoot, err := Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Resolve(root, "manuscript/chapters/new.md")
	if err != nil || got != filepath.Join(canonicalRoot, "manuscript", "chapters", "new.md") {
		t.Fatalf("resolve missing destination: %s %v", got, err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("resolve created root: %v", err)
	}
	if err := Disjoint(root, filepath.Join(root, "backup")); !errors.Is(err, ErrPathNotAllowed) {
		t.Fatalf("overlapping target: %v", err)
	}
}

func TestResolveAndTreeRejectLinksBeforeReadingTargets(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, path := range []string{"linked/secret.txt", "linked/new/output.txt"} {
		if _, err := Resolve(root, path); !errors.Is(err, ErrPathNotAllowed) {
			t.Fatalf("linked target %s: %v", path, err)
		}
	}
	if err := CheckTree(root); !errors.Is(err, ErrPathNotAllowed) {
		t.Fatalf("linked tree: %v", err)
	}
}
