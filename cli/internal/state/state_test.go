package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHistoryLimitAndClear(t *testing.T) {
	store := New(t.TempDir(), "test")
	for index := 0; index < 3; index++ {
		if err := store.AppendHistory(HistoryEntry{Method: "GET", Path: "/a"}, 2); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := store.LoadHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected history to be capped at 2, got %d", len(entries))
	}
	if entries[0].At == "" {
		t.Fatal("history entries must have a timestamp")
	}
	if err := store.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	entries, _ = store.LoadHistory()
	if len(entries) != 0 {
		t.Fatal("history was not cleared")
	}
}

func TestProfileIsolation(t *testing.T) {
	dir := t.TempDir()
	first := New(dir, "one")
	second := New(dir, "two")
	first.AppendHistory(HistoryEntry{Method: "GET", Path: "/one"}, 10)
	second.AppendHistory(HistoryEntry{Method: "GET", Path: "/two"}, 10)
	entries, _ := first.LoadHistory()
	if len(entries) != 1 || entries[0].Path != "/one" {
		t.Fatalf("profiles must be isolated: %+v", entries)
	}
}

func TestSavedQueries(t *testing.T) {
	store := New(t.TempDir(), "test")
	if err := store.SaveQuery(SavedQuery{Name: "health", Method: "GET", Path: "_cluster/health"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveQuery(SavedQuery{Name: "health", Method: "GET", Path: "_cluster/stats"}); err != nil {
		t.Fatal(err)
	}
	saved, _ := store.LoadSaved()
	if len(saved) != 1 || saved[0].Path != "_cluster/stats" {
		t.Fatalf("saved query was not replaced: %+v", saved)
	}
	if err := store.RemoveQuery("missing"); err == nil {
		t.Fatal("removing a missing query must fail")
	}
	if err := store.RemoveQuery("health"); err != nil {
		t.Fatal(err)
	}
	saved, _ = store.LoadSaved()
	if len(saved) != 0 {
		t.Fatal("query was not removed")
	}
}

func TestSavedSearches(t *testing.T) {
	store := New(t.TempDir(), "test")
	if err := store.SaveSearch(SavedSearch{Name: "errors", Index: "logs"}); err != nil {
		t.Fatal(err)
	}
	saved, _ := store.LoadSavedSearches()
	if len(saved) != 1 || saved[0].Index != "logs" {
		t.Fatalf("unexpected saved searches %+v", saved)
	}
	if err := store.AppendSearchHistory(SavedSearch{Name: "one", Index: "logs"}, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendSearchHistory(SavedSearch{Name: "two", Index: "logs"}, 1); err != nil {
		t.Fatal(err)
	}
	history, _ := store.LoadSearchHistory()
	if len(history) != 1 || history[0].Name != "two" {
		t.Fatalf("search history was not capped: %+v", history)
	}
}

func TestCorruptHistoryIsQuarantined(t *testing.T) {
	dir := t.TempDir()
	store := New(dir, "test")
	path := filepath.Join(dir, "history-test.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadHistory(); err == nil {
		t.Fatal("corrupt state must return an error")
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Fatal("corrupt state must be moved aside")
	}
}

func TestAuditLog(t *testing.T) {
	dir := t.TempDir()
	store := New(dir, "test")
	if err := store.Audit("delete", map[string]string{"index": "logs"}, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("audit log is empty")
	}
	if err := store.Audit("delete", map[string]string{"index": "logs"}, false); err != nil {
		t.Fatal(err)
	}
}
