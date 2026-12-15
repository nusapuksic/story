//go:build windows

package pathpolicy

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsJunctionCannotEscapePathBoundary(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	junction := filepath.Join(root, "junction")
	if output, err := exec.Command("cmd", "/c", "mklink", "/J", junction, outside).CombinedOutput(); err != nil {
		t.Skipf("junction creation unavailable: %v %s", err, output)
	}
	if _, err := Resolve(root, "junction/outside.txt"); !errors.Is(err, ErrPathNotAllowed) {
		t.Fatalf("junction was not rejected: %v", err)
	}
	if err := CheckTree(root); !errors.Is(err, ErrPathNotAllowed) {
		t.Fatalf("junction tree was not rejected: %v", err)
	}
}

func TestWindowsShortAndLongAliasesCannotBypassOverlap(t *testing.T) {
	root := t.TempDir()
	longRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.EqualFold(root, longRoot) {
		t.Skip("temporary directory has no short-name ancestor")
	}
	if err := Disjoint(root, filepath.Join(longRoot, "nested-copy")); !errors.Is(err, ErrPathNotAllowed) {
		t.Fatalf("alias bypassed overlapping source/destination guard: %v", err)
	}
}
