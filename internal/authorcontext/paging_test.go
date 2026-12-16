package authorcontext

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestAuthorContextPagesAreBoundedAndJournalBound(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	authorization := Authorization{Actor: "author", Source: "approved test fixture"}
	for _, text := range []string{"Mira distrusts maps.", "The northern pass closes in winter."} {
		if _, err := Apply(root, Proposal{Action: "create", Kind: "world_rule", Text: text}, authorization); err != nil {
			t.Fatal(err)
		}
	}
	first, err := ListPage(root, PageOptions{MaxRecords: 1})
	if err != nil || len(first.Entries) != 1 || first.Complete || first.NextCursor == "" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := ListPage(root, PageOptions{Cursor: first.NextCursor, MaxRecords: 1})
	if err != nil || len(second.Entries) != 1 || !second.Complete || second.Entries[0].ID == first.Entries[0].ID {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	entry, err := Show(root, first.Entries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(root, Proposal{Action: "revise", EntryID: entry.ID, BaseRevisionID: entry.RevisionID, Text: "Mira distrusts every map."}, authorization); err != nil {
		t.Fatal(err)
	}
	if _, err := ListPage(root, PageOptions{Cursor: first.NextCursor, MaxRecords: 1}); !errors.Is(err, ErrStaleCursor) {
		t.Fatalf("changed journal cursor = %v", err)
	}
	history, err := HistoryPage(root, entry.ID, PageOptions{MaxRecords: 1})
	if err != nil || len(history.Entries) != 1 || history.Complete || history.NextCursor == "" {
		t.Fatalf("history first page = %+v, %v", history, err)
	}
	history2, err := HistoryPage(root, entry.ID, PageOptions{Cursor: history.NextCursor, MaxRecords: 1})
	if err != nil || len(history2.Entries) != 1 || !history2.Complete || history2.Entries[0].ParentRevisionID != history.Entries[0].RevisionID {
		t.Fatalf("history second page = %+v, %v", history2, err)
	}
}
