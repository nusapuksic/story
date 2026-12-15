// Package reviewlog provides a store-independent replay of author review events.
package reviewlog

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/nusapuksic/story/internal/pathpolicy"
)

const Version = 1

type Event struct {
	Version        int             `json:"version"`
	EventID        string          `json:"event_id"`
	Target         string          `json:"target"`
	BaseHash       string          `json:"base_hash"`
	ParentRevision string          `json:"parent_revision,omitempty"`
	Action         string          `json:"action"`
	Replacement    json.RawMessage `json:"replacement,omitempty"`
	Timestamp      string          `json:"timestamp"`
	Note           string          `json:"note,omitempty"`
	NewTarget      string          `json:"new_target,omitempty"`
	CandidateID    string          `json:"candidate_id,omitempty"`
}

type State struct {
	Revision    string          `json:"revision,omitempty"`
	Status      string          `json:"status"`
	Stale       bool            `json:"stale"`
	Replacement json.RawMessage `json:"replacement,omitempty"`
	LastEvent   *Event          `json:"last_event,omitempty"`
}

func Hash(raw json.RawMessage) (string, error) {
	if !json.Valid(raw) {
		return "", errors.New("invalid JSON for base hash")
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

func Load(path string) ([]Event, error) {
	if err := pathpolicy.CheckPath(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var events []Event
	parents := map[string]string{}
	ids := map[string]bool{}
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for line := 1; s.Scan(); line++ {
		data := bytes.TrimSpace(s.Bytes())
		if len(data) == 0 {
			continue
		}
		var e Event
		if err := json.Unmarshal(data, &e); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		if err := Validate(e); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		if ids[e.EventID] {
			return nil, fmt.Errorf("%s:%d: duplicate event ID %s", path, line, e.EventID)
		}
		if e.ParentRevision != parents[e.Target] {
			return nil, fmt.Errorf("%s:%d: parent revision mismatch for %s", path, line, e.Target)
		}
		ids[e.EventID] = true
		parents[e.Target] = e.EventID
		events = append(events, e)
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return events, nil
}

func Validate(e Event) error {
	if e.Version != Version {
		return fmt.Errorf("unsupported review event version %d", e.Version)
	}
	if strings.TrimSpace(e.EventID) == "" || strings.TrimSpace(e.Target) == "" || strings.TrimSpace(e.BaseHash) == "" || strings.TrimSpace(e.Timestamp) == "" {
		return errors.New("missing event ID, target, base hash, or timestamp")
	}
	if len(e.BaseHash) != 64 {
		return errors.New("invalid base hash")
	}
	candidateTarget := strings.HasPrefix(e.Target, "candidate:")
	if candidateTarget {
		id := strings.TrimPrefix(e.Target, "candidate:")
		if strings.TrimSpace(id) == "" || strings.TrimSpace(id) != id {
			return errors.New("candidate review requires an exact candidate target")
		}
		if e.CandidateID != "" && e.CandidateID != id {
			return errors.New("candidate review ID does not match its target")
		}
		if e.Action == "draft" || e.Action == "supersede" {
			return errors.New("candidate reviews cannot replace immutable payloads or select alternatives")
		}
		if _, err := hex.DecodeString(e.BaseHash); err != nil {
			return errors.New("invalid candidate payload base hash")
		}
	} else if e.CandidateID != "" {
		return errors.New("candidate review ID requires a candidate target")
	}
	switch e.Action {
	case "draft":
		if len(e.Replacement) == 0 || !json.Valid(e.Replacement) {
			return errors.New("draft requires valid replacement JSON")
		}
	case "accept", "reject", "note", "undo":
		if len(e.Replacement) != 0 {
			return fmt.Errorf("%s cannot carry replacement", e.Action)
		}
	case "supersede":
		if strings.TrimSpace(e.NewTarget) == "" || e.NewTarget == e.Target {
			return errors.New("supersede requires another target")
		}
	default:
		return fmt.Errorf("unknown review action %q", e.Action)
	}
	return nil
}

// Resolve replays one target. Events for older bases remain visible as stale
// history but never apply to the current generated record.
func Resolve(events []Event, target, baseHash string) (State, error) {
	state := State{Status: "unreviewed"}
	var last *Event
	for i := range events {
		e := &events[i]
		if e.Target != target {
			continue
		}
		last = e
		state.Revision = e.EventID
		if e.BaseHash != baseHash {
			state.Status, state.Stale, state.Replacement = "stale", true, nil
			continue
		}
		state.Stale = false
		switch e.Action {
		case "draft":
			state.Status, state.Replacement = "draft", append(json.RawMessage(nil), e.Replacement...)
		case "accept":
			state.Status = "accepted"
		case "reject":
			state.Status = "rejected"
		case "undo":
			state.Status, state.Replacement = "unreviewed", nil
		case "supersede":
			state.Status = "superseded"
		case "note":
			if state.Status == "stale" {
				state.Status = "unreviewed"
			}
		default:
			return State{}, fmt.Errorf("unknown review action %q", e.Action)
		}
	}
	if last != nil {
		copy := *last
		state.LastEvent = &copy
	}
	return state, nil
}
