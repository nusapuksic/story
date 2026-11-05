package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/project"
)

func TestDoctorReportsInvalidCandidateJournals(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path(candidate.SelectionsPath), []byte("{\"version\":\"future\"}\n"), 0o600); err != nil {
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
		t.Fatal("doctor accepted invalid candidate selection")
	}
	data, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "✗ analysis candidate journals:") {
		t.Fatalf("doctor did not identify candidate corruption: %s", data)
	}
}
