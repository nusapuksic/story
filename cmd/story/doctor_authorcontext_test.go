package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/project"
)

func TestDoctorReportsInvalidAuthorContextJournal(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Path("author"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path(authorcontext.RelativePath), []byte("{\"statement\":\"unversioned\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	previousFlags := flags
	flags = globalFlags{projectDir: p.Dir}
	t.Cleanup(func() { flags = previousFlags })
	output, err := os.CreateTemp(t.TempDir(), "doctor-output")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	previousStdout := os.Stdout
	os.Stdout = output
	t.Cleanup(func() { os.Stdout = previousStdout })
	doctorErr := runDoctor()
	os.Stdout = previousStdout
	if doctorErr == nil {
		t.Fatal("doctor accepted malformed author context")
	}
	data, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "✗ author context journal:") {
		t.Fatalf("doctor did not identify author-context corruption: %s", data)
	}
}
