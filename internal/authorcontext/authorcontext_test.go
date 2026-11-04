package authorcontext

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var author = Authorization{Actor: "author", Source: "explicit author instruction in test"}

func create(t *testing.T, dir, kind, text string) Entry {
	t.Helper()
	entry, err := Apply(dir, Proposal{Action: "create", Kind: kind, Text: text}, author)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func journal(t *testing.T, dir string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(RelativePath)))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestProposalAndMissingJournalAreReadOnly(t *testing.T) {
	dir := t.TempDir()
	signature, err := Signature(dir)
	if err != nil || signature == "" {
		t.Fatalf("signature=%q err=%v", signature, err)
	}
	entries, err := List(dir)
	if err != nil || entries == nil || len(entries) != 0 {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
	proposal, err := Propose(dir, Proposal{Action: "create", Kind: "intent", Text: "Uncited author intent"})
	if err != nil || proposal.EntryID != "" {
		t.Fatalf("proposal=%+v err=%v", proposal, err)
	}
	if err := Validate(dir); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("read-only operations wrote files: %v (%v)", files, err)
	}
	if _, err := Apply(dir, proposal, Authorization{}); !errors.Is(err, ErrAuthorization) {
		t.Fatalf("err=%v", err)
	}
	files, _ = os.ReadDir(dir)
	if len(files) != 0 {
		t.Fatalf("unauthorized apply wrote files: %v", files)
	}
}

func TestRevisionHistoryAndAuthorProvenance(t *testing.T) {
	dir := t.TempDir()
	initial := create(t, dir, "intent", "The narrator is unreliable.")
	original := journal(t, dir)
	firstSignature, err := Signature(dir)
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := Propose(dir, Proposal{Action: "revise", EntryID: initial.ID, Text: "The narrator misunderstands the ending."})
	if err != nil || proposal.BaseRevisionID != initial.RevisionID {
		t.Fatalf("proposal=%+v err=%v", proposal, err)
	}
	revised, err := Apply(dir, proposal, author)
	if err != nil {
		t.Fatal(err)
	}
	if revised.ID != initial.ID || revised.RevisionID == initial.RevisionID || revised.ParentRevisionID != initial.RevisionID || revised.Authorization != author {
		t.Fatalf("revised=%+v", revised)
	}
	if !bytes.HasPrefix(journal(t, dir), original) {
		t.Fatal("revision changed previous canonical bytes")
	}
	secondSignature, _ := Signature(dir)
	if secondSignature == firstSignature {
		t.Fatal("signature did not change")
	}
	history, err := History(dir, initial.ID)
	if err != nil || len(history) != 2 || history[0] != initial || history[1] != revised {
		t.Fatalf("history=%+v err=%v", history, err)
	}
	shown, err := Show(dir, initial.ID)
	if err != nil || shown != revised {
		t.Fatalf("shown=%+v err=%v", shown, err)
	}
	entries, err := List(dir)
	if err != nil || len(entries) != 1 || entries[0] != revised {
		t.Fatalf("entries=%+v err=%v", entries, err)
	}
	before := journal(t, dir)
	if _, err := Apply(dir, proposal, author); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale approval err=%v", err)
	}
	if !bytes.Equal(journal(t, dir), before) {
		t.Fatal("stale approval changed journal")
	}
}

func TestResolveAndRetirePreserveDeclarationAndHistory(t *testing.T) {
	dir := t.TempDir()
	initial := create(t, dir, "editorial_question", "Should the ending reveal the identity?")
	resolve, err := Propose(dir, Proposal{Action: "resolve", EntryID: initial.ID})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := Apply(dir, resolve, author)
	if err != nil || resolved.Status != "resolved" || resolved.Text != initial.Text {
		t.Fatalf("resolved=%+v err=%v", resolved, err)
	}
	retire, err := Propose(dir, Proposal{Action: "retire", EntryID: initial.ID})
	if err != nil {
		t.Fatal(err)
	}
	retired, err := Apply(dir, retire, author)
	if err != nil || retired.Status != "retired" || retired.Text != initial.Text {
		t.Fatalf("retired=%+v err=%v", retired, err)
	}
	if _, err := Propose(dir, Proposal{Action: "revise", EntryID: initial.ID, Text: "replacement"}); err == nil {
		t.Fatal("retired declaration was mutable")
	}
	history, err := History(dir, initial.ID)
	if err != nil || len(history) != 3 {
		t.Fatalf("history=%+v err=%v", history, err)
	}
	if err := Validate(dir); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidProposalsDoNotChangeJournal(t *testing.T) {
	dir := t.TempDir()
	initial := create(t, dir, "world_rule", "Magic requires sunlight.")
	before := journal(t, dir)
	cases := []Proposal{
		{Action: "create", Kind: "unknown", Text: "text"},
		{Action: "create", Kind: "intent", Text: " "},
		{Action: "create", Kind: "intent", Text: strings.Repeat("a", MaxTextBytes+1)},
		{Action: "create", Kind: "intent", EntryID: "author-chosen", Text: "text"},
		{Action: "create", Kind: "intent", BaseRevisionID: "host-revision", Text: "text"},
		{Action: "revise", EntryID: initial.ID, Text: "text"},
		{Action: "revise", EntryID: initial.ID, BaseRevisionID: initial.RevisionID, Kind: "intent", Text: "text"},
		{Action: "resolve", EntryID: initial.ID, BaseRevisionID: initial.RevisionID, Text: "changed statement"},
		{Action: "retire", EntryID: "unknown", BaseRevisionID: initial.RevisionID},
		{Action: "accept", EntryID: initial.ID, BaseRevisionID: initial.RevisionID},
	}
	for _, proposal := range cases {
		if _, err := Apply(dir, proposal, author); err == nil {
			t.Errorf("accepted invalid proposal %+v", proposal)
		}
	}
	if !bytes.Equal(before, journal(t, dir)) {
		t.Fatal("rejected proposal changed canonical journal")
	}
}

func TestJournalValidationRejectsBrokenChainAndMalformedRecords(t *testing.T) {
	dir := t.TempDir()
	entry := create(t, dir, "timeline_fact", "The voyage begins in winter.")
	original := journal(t, dir)
	path := filepath.Join(dir, filepath.FromSlash(RelativePath))
	cases := map[string]func() []byte{
		"partial":   func() []byte { return append(append([]byte(nil), original...), []byte(`{"version":`)...) },
		"duplicate": func() []byte { return append(append([]byte(nil), original...), original...) },
		"blank":     func() []byte { return append(append([]byte(nil), original...), '\n') },
		"version":   func() []byte { e := entry; e.Version++; b, _ := json.Marshal(e); return append(b, '\n') },
		"authorization": func() []byte {
			e := entry
			e.Authorization = Authorization{}
			b, _ := json.Marshal(e)
			return append(b, '\n')
		},
		"parent": func() []byte {
			e := entry
			e.ParentRevisionID = "foreign"
			b, _ := json.Marshal(e)
			return append(b, '\n')
		},
		"unknown-field": func() []byte {
			return bytes.Replace(original, []byte(`"version":1`), []byte(`"version":1,"injected":true`), 1)
		},
		"trailing-json": func() []byte { return append(append([]byte(nil), bytes.TrimSpace(original)...), []byte(" {}\n")...) },
	}
	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, corrupt(), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := Validate(dir); !errors.Is(err, ErrInvalidJournal) {
				t.Fatalf("err=%v", err)
			}
			if _, err := Signature(dir); err == nil {
				t.Fatal("signature accepted corrupt journal")
			}
		})
	}
}

func TestFailedPublicationLeavesPreviousJournalIntact(t *testing.T) {
	dir := t.TempDir()
	entry := create(t, dir, "identity_note", "The twins share a nickname.")
	before := journal(t, dir)
	oldRename := renameJournal
	renameJournal = func(_, _ string) error { return errors.New("injected publication failure") }
	t.Cleanup(func() { renameJournal = oldRename })
	_, err := Apply(dir, Proposal{Action: "revise", EntryID: entry.ID, BaseRevisionID: entry.RevisionID, Text: "The twins use separate nicknames."}, author)
	if err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("err=%v", err)
	}
	if !bytes.Equal(before, journal(t, dir)) {
		t.Fatal("failed publication changed journal")
	}
	files, err := os.ReadDir(filepath.Dir(filepath.Join(dir, filepath.FromSlash(RelativePath))))
	if err != nil || len(files) != 1 {
		t.Fatalf("temporary files not cleaned: %v (%v)", files, err)
	}
}

func TestConcurrentApprovedRevisionsHaveOneWinner(t *testing.T) {
	dir := t.TempDir()
	entry := create(t, dir, "intent", "Original intent")
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, text := range []string{"First proposed intent", "Second proposed intent"} {
		wg.Add(1)
		go func(text string) {
			defer wg.Done()
			_, err := Apply(dir, Proposal{Action: "revise", EntryID: entry.ID, BaseRevisionID: entry.RevisionID, Text: text}, author)
			errs <- err
		}(text)
	}
	wg.Wait()
	close(errs)
	winners, conflicts := 0, 0
	for err := range errs {
		if err == nil {
			winners++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if winners != 1 || conflicts != 1 {
		t.Fatalf("winners=%d conflicts=%d", winners, conflicts)
	}
	history, err := History(dir, entry.ID)
	if err != nil || len(history) != 2 {
		t.Fatalf("history=%+v err=%v", history, err)
	}
}
