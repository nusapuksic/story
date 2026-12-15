// Package authorcontext owns the append-only author declaration journal.
// Declarations are author knowledge, never manuscript evidence. Only Apply
// writes canonical state, and it requires explicit authorization provenance.
package authorcontext

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/oklog/ulid/v2"
)

const (
	RelativePath   = "author/context.jsonl"
	Version        = 1
	MaxTextBytes   = 64 * 1024
	MaxRecordBytes = 128 * 1024
)

var (
	ErrAuthorization  = errors.New("explicit author authorization provenance is required")
	ErrConflict       = errors.New("author context revision changed; propose again and renew authorization")
	ErrNotFound       = errors.New("author context entry not found")
	ErrInvalidJournal = errors.New("invalid author context journal")
)

// Proposal contains no assignable persistent ID. EntryID selects an existing
// declaration; BaseRevisionID binds approval to its exact current revision.
type Proposal struct {
	Action         string `json:"action"`
	Kind           string `json:"kind,omitempty"`
	EntryID        string `json:"entry_id,omitempty"`
	BaseRevisionID string `json:"base_revision_id,omitempty"`
	Text           string `json:"text,omitempty"`
}

// Authorization records who authorized a mutation and where that permission
// was given (for example, an explicit author instruction or approval record).
type Authorization struct {
	Actor  string `json:"actor"`
	Source string `json:"source"`
}

// Entry is one immutable journal revision. List returns the latest revision
// of each declaration; History retains every previous declaration verbatim.
type Entry struct {
	Version          int           `json:"version"`
	ID               string        `json:"id"`
	RevisionID       string        `json:"revision_id"`
	ParentRevisionID string        `json:"parent_revision_id,omitempty"`
	Action           string        `json:"action"`
	Kind             string        `json:"kind"`
	Text             string        `json:"text"`
	Status           string        `json:"status"`
	Timestamp        string        `json:"timestamp"`
	Authorization    Authorization `json:"authorization"`
}

// Propose validates a possible mutation without assigning IDs, acquiring a
// mutation lock, creating directories, or writing the author journal.
func Propose(projectDir string, proposal Proposal) (Proposal, error) {
	events, _, err := load(projectDir)
	if err != nil {
		return Proposal{}, err
	}
	if proposal.Action != "create" && proposal.BaseRevisionID == "" {
		if current, ok := latest(events)[proposal.EntryID]; ok {
			proposal.BaseRevisionID = current.RevisionID
		}
	}
	return prepare(proposal, latest(events))
}

// Apply validates explicit author authorization and the approved base, then
// appends exactly one immutable revision while holding the project lock.
func Apply(projectDir string, proposal Proposal, authorization Authorization) (Entry, error) {
	if err := validateAuthorization(authorization); err != nil {
		return Entry{}, err
	}
	unlock, err := reviewlog.LockProject(projectDir)
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	events, data, err := load(projectDir)
	if err != nil {
		return Entry{}, err
	}
	proposal, err = prepare(proposal, latest(events))
	if err != nil {
		return Entry{}, err
	}
	entry := Entry{Version: Version, ID: proposal.EntryID, RevisionID: "author-revision-" + ids.NewULID(), ParentRevisionID: proposal.BaseRevisionID, Action: proposal.Action, Kind: proposal.Kind, Text: proposal.Text, Status: actionStatus(proposal.Action), Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Authorization: authorization}
	if proposal.Action == "create" {
		entry.ID = "author-" + ids.NewULID()
	}
	if proposal.Action == "resolve" || proposal.Action == "retire" {
		entry.Text = latest(events)[proposal.EntryID].Text
	}
	record, err := json.Marshal(entry)
	if err != nil {
		return Entry{}, err
	}
	if len(record) > MaxRecordBytes {
		return Entry{}, fmt.Errorf("author context record exceeds %d bytes", MaxRecordBytes)
	}
	if len(data) != 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	data = append(data, record...)
	data = append(data, '\n')
	if err := publish(filepath.Join(projectDir, filepath.FromSlash(RelativePath)), data); err != nil {
		return Entry{}, err
	}
	return entry, nil
}

func List(projectDir string) ([]Entry, error) {
	events, _, err := load(projectDir)
	if err != nil {
		return nil, err
	}
	current := latest(events)
	entries := make([]Entry, 0, len(current))
	for _, event := range events {
		if event.Action == "create" {
			entries = append(entries, current[event.ID])
		}
	}
	return entries, nil
}

func Show(projectDir, id string) (Entry, error) {
	events, _, err := load(projectDir)
	if err != nil {
		return Entry{}, err
	}
	entry, ok := latest(events)[id]
	if !ok {
		return Entry{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return entry, nil
}

// History returns oldest-first immutable revisions of one declaration.
func History(projectDir, id string) ([]Entry, error) {
	events, _, err := load(projectDir)
	if err != nil {
		return nil, err
	}
	result := []Entry{}
	for _, event := range events {
		if event.ID == id {
			result = append(result, event)
		}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return result, nil
}

func Signature(projectDir string) (string, error) {
	_, data, err := load(projectDir)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func Validate(projectDir string) error {
	_, _, err := load(projectDir)
	return err
}

func prepare(proposal Proposal, current map[string]Entry) (Proposal, error) {
	if !utf8.ValidString(proposal.Text) {
		return Proposal{}, errors.New("author context text must be valid UTF-8")
	}
	if len(proposal.Text) > MaxTextBytes {
		return Proposal{}, fmt.Errorf("author context text exceeds %d bytes", MaxTextBytes)
	}
	if proposal.Action == "create" {
		if proposal.EntryID != "" || proposal.BaseRevisionID != "" {
			return Proposal{}, errors.New("create cannot assign an entry or revision ID")
		}
		if !validKind(proposal.Kind) || strings.TrimSpace(proposal.Text) == "" {
			return Proposal{}, errors.New("create requires a supported kind and nonempty text")
		}
		return proposal, nil
	}
	if proposal.Action != "revise" && proposal.Action != "resolve" && proposal.Action != "retire" {
		return Proposal{}, fmt.Errorf("unsupported author context action %q", proposal.Action)
	}
	entry, ok := current[proposal.EntryID]
	if !ok {
		return Proposal{}, fmt.Errorf("%w: %s", ErrNotFound, proposal.EntryID)
	}
	if proposal.BaseRevisionID == "" || proposal.BaseRevisionID != entry.RevisionID {
		return Proposal{}, ErrConflict
	}
	if entry.Status == "retired" || (entry.Status == "resolved" && proposal.Action != "retire") {
		return Proposal{}, fmt.Errorf("cannot %s a %s declaration", proposal.Action, entry.Status)
	}
	if proposal.Kind == "" {
		proposal.Kind = entry.Kind
	}
	if proposal.Kind != entry.Kind {
		return Proposal{}, errors.New("an author context entry cannot change kind")
	}
	if proposal.Action == "revise" && strings.TrimSpace(proposal.Text) == "" {
		return Proposal{}, errors.New("revise requires nonempty text")
	}
	if proposal.Action != "revise" && proposal.Text != "" {
		return Proposal{}, fmt.Errorf("%s preserves declaration text", proposal.Action)
	}
	return proposal, nil
}

func validKind(kind string) bool {
	switch kind {
	case "intent", "world_rule", "timeline_fact", "identity_note", "editorial_question":
		return true
	}
	return false
}

func validateAuthorization(auth Authorization) error {
	if !utf8.ValidString(auth.Actor) || !utf8.ValidString(auth.Source) {
		return errors.New("author authorization provenance must be valid UTF-8")
	}
	if strings.TrimSpace(auth.Actor) == "" || strings.TrimSpace(auth.Source) == "" {
		return ErrAuthorization
	}
	if len(auth.Actor) > 1024 || len(auth.Source) > 8192 {
		return errors.New("author authorization provenance exceeds its byte limit")
	}
	return nil
}

func actionStatus(action string) string {
	switch action {
	case "resolve":
		return "resolved"
	case "retire":
		return "retired"
	default:
		return "active"
	}
}

func latest(events []Entry) map[string]Entry {
	current := map[string]Entry{}
	for _, entry := range events {
		current[entry.ID] = entry
	}
	return current
}

func load(projectDir string) ([]Entry, []byte, error) {
	path, err := pathpolicy.Resolve(projectDir, RelativePath)
	if err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []Entry{}, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	entries := []Entry{}
	current, revisions := map[string]Entry{}, map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), MaxRecordBytes+1)
	for line := 1; scanner.Scan(); line++ {
		raw := bytes.TrimSpace(scanner.Bytes())
		if !utf8.Valid(raw) || len(raw) > MaxRecordBytes {
			return nil, nil, fmt.Errorf("%w: %s:%d: invalid UTF-8 or oversized record", ErrInvalidJournal, path, line)
		}
		if len(raw) == 0 {
			return nil, nil, fmt.Errorf("%w: %s:%d: blank record", ErrInvalidJournal, path, line)
		}
		var entry Entry
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&entry); err != nil {
			return nil, nil, fmt.Errorf("%w: %s:%d: %v", ErrInvalidJournal, path, line, err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return nil, nil, fmt.Errorf("%w: %s:%d: trailing JSON", ErrInvalidJournal, path, line)
		}
		if err := validateEntry(entry, current, revisions); err != nil {
			return nil, nil, fmt.Errorf("%w: %s:%d: %v", ErrInvalidJournal, path, line, err)
		}
		current[entry.ID], revisions[entry.RevisionID] = entry, true
		entries = append(entries, entry)
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, fmt.Errorf("%w: %s: %v", ErrInvalidJournal, path, err)
	}
	return entries, data, nil
}

func validateEntry(entry Entry, current map[string]Entry, revisions map[string]bool) error {
	if entry.Version != Version {
		return fmt.Errorf("unsupported author context version %d", entry.Version)
	}
	if !strings.HasPrefix(entry.ID, "author-") || !strings.HasPrefix(entry.RevisionID, "author-revision-") || len(entry.ID) != len("author-")+26 || len(entry.RevisionID) != len("author-revision-")+26 {
		return errors.New("invalid author entry or revision ID")
	}
	if _, err := ulid.ParseStrict(strings.TrimPrefix(entry.ID, "author-")); err != nil {
		return errors.New("invalid author entry ID")
	}
	if _, err := ulid.ParseStrict(strings.TrimPrefix(entry.RevisionID, "author-revision-")); err != nil {
		return errors.New("invalid author revision ID")
	}
	if !validKind(entry.Kind) || len(entry.Text) > MaxTextBytes || strings.TrimSpace(entry.Text) == "" {
		return errors.New("invalid author declaration kind or text")
	}
	if revisions[entry.RevisionID] {
		return errors.New("duplicate revision ID")
	}
	if _, err := time.Parse(time.RFC3339Nano, entry.Timestamp); err != nil {
		return errors.New("invalid author context timestamp")
	}
	if err := validateAuthorization(entry.Authorization); err != nil {
		return err
	}
	proposal := Proposal{Action: entry.Action, Kind: entry.Kind, EntryID: entry.ID, BaseRevisionID: entry.ParentRevisionID, Text: entry.Text}
	if entry.Action == "create" {
		if _, exists := current[entry.ID]; exists {
			return errors.New("duplicate author entry ID")
		}
		proposal.EntryID = ""
	} else if entry.Action == "resolve" || entry.Action == "retire" {
		previous, ok := current[entry.ID]
		if !ok || entry.Text != previous.Text {
			return errors.New("status action changed declaration text")
		}
		proposal.Text = ""
	}
	if _, err := prepare(proposal, current); err != nil {
		return err
	}
	if entry.Status != actionStatus(entry.Action) {
		return errors.New("author context status does not match action")
	}
	return nil
}

// publish preserves all previous bytes and atomically installs the appended
// journal. An interrupted write cannot leave a partial canonical JSON record.
var renameJournal = os.Rename

func publish(path string, data []byte) error {
	if err := pathpolicy.CheckPath(path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".context-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return renameJournal(tmp.Name(), path)
}
