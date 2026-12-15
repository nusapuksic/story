package manuscript

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/pathpolicy"
)

func TestChapterPathsNeverEscapeManuscriptRoot(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(filepath.Dir(root), "outside-"+filepath.Base(root)+".md")
	if err := os.WriteFile(outside, []byte("# Secret\n\nOutside text.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(outside) })
	for _, file := range []string{"../" + filepath.Base(outside), `..\` + filepath.Base(outside), `C:\secret.md`, `/secret.md`} {
		if _, err := LoadChapter(root, TOCEntry{ID: "ch-test", File: file}, nil); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
			t.Fatalf("read escaping chapter %q: %v", file, err)
		}
		if err := WriteChapter(root, &Chapter{File: file, Title: "Overwrite"}); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
			t.Fatalf("write escaping chapter %q: %v", file, err)
		}
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "# Secret\n\nOutside text.\n" {
		t.Fatalf("outside chapter changed: %q %v", data, err)
	}
}
