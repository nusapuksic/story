package reviewlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveDraftAcceptUndoAndChangedBase(t *testing.T) {
	base, err := Hash(json.RawMessage(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	events := []Event{
		{Version: Version, EventID: "r1", Target: "scene_card:sc-1", BaseHash: base, Action: "draft", Replacement: json.RawMessage(`{"a":2}`), Timestamp: "2026-01-01T00:00:00Z"},
		{Version: Version, EventID: "r2", Target: "scene_card:sc-1", BaseHash: base, ParentRevision: "r1", Action: "accept", Timestamp: "2026-01-01T00:00:01Z"},
	}
	state, err := Resolve(events, "scene_card:sc-1", base)
	if err != nil || state.Status != "accepted" || string(state.Replacement) != `{"a":2}` {
		t.Fatalf("accepted state: %+v, %v", state, err)
	}
	other, _ := Hash(json.RawMessage(`{"a":3}`))
	state, err = Resolve(events, "scene_card:sc-1", other)
	if err != nil || !state.Stale || state.Status != "stale" || len(state.Replacement) != 0 {
		t.Fatalf("stale state: %+v, %v", state, err)
	}
	events = append(events, Event{Version: Version, EventID: "r3", Target: "scene_card:sc-1", BaseHash: base, ParentRevision: "r2", Action: "undo", Timestamp: "2026-01-01T00:00:02Z"})
	state, _ = Resolve(events, "scene_card:sc-1", base)
	if state.Status != "unreviewed" || len(state.Replacement) != 0 {
		t.Fatalf("undo state: %+v", state)
	}
}

func TestLoadReportsMalformedLineAndParentConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decisions.jsonl")
	base := strings.Repeat("a", 64)
	good := Event{Version: Version, EventID: "r1", Target: "book_summary", BaseHash: base, Action: "accept", Timestamp: "2026-01-01T00:00:00Z"}
	bad := good
	bad.EventID = "r2"
	a, _ := json.Marshal(good)
	b, _ := json.Marshal(bad)
	if err := os.WriteFile(path, append(append(a, '\n'), append(b, '\n')...), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), ":2:") || !strings.Contains(err.Error(), "parent revision") {
		t.Fatalf("Load error = %v", err)
	}
}

func TestLockProjectReacquiresPersistentFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".story", "locks", "mutation.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("stale old process"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := LockProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	release, err = LockProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}
