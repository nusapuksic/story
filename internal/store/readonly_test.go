package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadOnlyProjectionNeverCreatesOrMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index # readonly.sqlite")
	if _, err := OpenReadOnly(path); !errors.Is(err, ErrProjectionMissing) {
		t.Fatalf("missing projection: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read created projection: %v", err)
	}
	seedMentionEraEntityProjection(t, path)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReadOnly(path); !errors.Is(err, ErrProjectionUpgradeRequired) {
		t.Fatalf("old projection read: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("read migrated projection: %v", err)
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertChapterForTest("ch-readonly", 2, "Read only"); err == nil {
		t.Fatal("read-only projection allowed writes")
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyProjectionDistinguishesInvalidDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid.sqlite")
	if err := os.WriteFile(path, []byte("not sqlite"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReadOnly(path); !errors.Is(err, ErrInvalidProjection) {
		t.Fatalf("invalid projection: %v", err)
	}
}
