package review

import (
	"errors"
	"testing"

	"github.com/nusapuksic/story/internal/retrieval"
)

func TestReviewSummaryPageIsBoundToCurrentView(t *testing.T) {
	p := reviewFixture(t)
	svc := Open(p)
	page, err := svc.ListPage(PageOptions{MaxRecords: 1})
	if err != nil || len(page.Items) != 1 || !page.Complete || page.ReturnedBytes == 0 {
		t.Fatalf("page = %+v, %v", page, err)
	}
	if page.Items[0].Target == "" {
		t.Fatal("review summary omitted its target")
	}
	item, err := svc.Show(page.Items[0].Target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Decide(item.Target, "accept", item.BaseHash, item.Revision, ""); err != nil {
		t.Fatal(err)
	}
	if page.NextCursor != "" {
		if _, err := svc.ListPage(PageOptions{Cursor: page.NextCursor, MaxRecords: 1}); !errors.Is(err, retrieval.ErrStaleCursor) {
			t.Fatalf("changed view cursor = %v", err)
		}
	}
}
