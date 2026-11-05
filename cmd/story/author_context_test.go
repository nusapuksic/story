package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

func TestAuthorContextCLIRequiresExplicitProvenanceAndDoesNotApplyProposal(t *testing.T) {
	oldFlags := flags
	t.Cleanup(func() { flags = oldFlags })
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{Title: "Test"})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "proposal.json")
	if err := os.WriteFile(file, []byte(`{"action":"create","kind":"intent","text":"The narrator is unreliable."}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--project", p.Dir, "author", "context", "propose", "--file", file},
		{"--project", p.Dir, "author", "context", "apply", "--file", file},
	} {
		root := newRootCmd()
		root.SetArgs(args)
		err := root.Execute()
		if args[4] == "propose" && err != nil {
			t.Fatal(err)
		}
		if args[4] == "apply" && err == nil {
			t.Fatal("apply without provenance succeeded")
		}
		if _, err := os.Stat(filepath.Join(p.Dir, authorcontext.RelativePath)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("proposal or unauthorized apply wrote journal: %v", err)
		}
	}
	root := newRootCmd()
	root.SetArgs([]string{"--project", p.Dir, "--quiet", "author", "context", "apply", "--file", file, "--authorized-by", "author", "--authorization-source", "explicit test approval"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	entries, err := authorcontext.List(p.Dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
}

func TestAuthorProposalRejectsAssignedIDsAndOversizedFiles(t *testing.T) {
	for _, data := range []string{
		`{"action":"create","kind":"intent","text":"Intent","id":"agent-owned-id"}`,
		`{"action":"create"} {"action":"retire"}`,
		string(make([]byte, 128*1024+1)),
	} {
		file := filepath.Join(t.TempDir(), "proposal.json")
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readAuthorProposal(file); err == nil {
			t.Fatal("invalid proposal accepted")
		}
	}
}

func TestOnlyContextDependentTasksBecomeStale(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{Title: "Test"})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	sig, err := authorcontext.Signature(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	dependent, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "context-run", Goal: "scene-analysis", ScopeJSON: `{"context_signature":"` + sig + `"}`, SourceSignature: "source", Tasks: []manuscriptrepo.TaskDefinition{{Signature: "context-task", Instruction: "Read author intent separately."}}})
	if err != nil {
		t.Fatal(err)
	}
	independent, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "manuscript-run", Goal: "scene-analysis", ScopeJSON: `{}`, SourceSignature: "source", Tasks: []manuscriptrepo.TaskDefinition{{Signature: "manuscript-task", Instruction: "Read prose."}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := analysis.New(p).ValidateContext(dependent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "create", Kind: "intent", Text: "Uncited author intent."}, authorcontext.Authorization{Actor: "author", Source: "explicit test approval"}); err != nil {
		t.Fatal(err)
	}
	if err := analysis.New(p).ValidateContext(dependent.ID); !errors.Is(err, errStaleTaskContext) {
		t.Fatalf("dependent task: %v", err)
	}
	if err := analysis.New(p).ValidateContext(independent.ID); err != nil {
		t.Fatalf("independent task staled: %v", err)
	}
	status, err := repo.Status(dependent.ID)
	if err != nil || status.TaskCounts.Ready != 1 {
		t.Fatalf("validation mutated task state: %#v %v", status, err)
	}
}
