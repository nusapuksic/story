// Package tui presents the effective story model for author review.
// It depends only on this small backend contract; the review service owns all
// validation, journal writes, and projection updates.
package tui

import (
	"context"
	"encoding/json"
)

// Item is one queue entry. Priority sorts ascending, with urgent records first.
type Item struct {
	ID       string
	Kind     string
	Title    string
	Subtitle string
	Status   string
	Priority int
	RunID    string
	Model    string
	Flags    []string
}

// Evidence is a source paragraph or nearby source context.
type Evidence struct {
	ID      string
	Text    string
	Context string
}

// Detail distinguishes the generated source from the current effective value.
// BaseHash and Revision are optimistic write tokens for every mutation.
type Detail struct {
	Item
	BaseHash        string
	Revision        string
	Generated       json.RawMessage
	Effective       json.RawMessage
	Evidence        []Evidence
	AllowedEvidence []string
	Recovery        string
	Verification    string
	Dependencies    []string
	History         []string
}

// Backend is the only data and mutation path used by the terminal UI.
type Backend interface {
	List(context.Context) ([]Item, error)
	Show(context.Context, string) (Detail, error)
	SaveDraft(context.Context, string, json.RawMessage, string, string) error
	Accept(context.Context, string, string, string, string) error
	Reject(context.Context, string, string, string, string) error
	Note(context.Context, string, string, string, string) error
	Undo(context.Context, string, string, string) error
}

type Options struct {
	ProjectName string
	LastCompile string
}
