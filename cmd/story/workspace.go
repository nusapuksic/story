package main

import "github.com/nusapuksic/story/internal/workspace"

// CLI path arguments are explicit grants from the local caller. The future
// stdio adapter binds these once at startup rather than accepting new grants
// from tool calls.
func openWorkspace(sourceRoots, outputRoots []string) (*workspace.Service, error) {
	return workspace.New(flags.projectDir, workspace.Options{SourceRoots: sourceRoots, OutputRoots: outputRoots})
}
