package history

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Weldd2/pgak/internal/config"
)

func TestAddDeduplicatesAndCaps(t *testing.T) {
	h := &History{}
	h.Add("  select 1  ", "local", "app")
	h.Add("select 2", "local", "app")
	h.Add("select 1", "prod", "app") // same query: moves to the front
	h.Add("   ", "local", "app")     // blank: ignored
	if len(h.Entries) != 2 || h.Entries[0].Query != "select 1" || h.Entries[0].Connection != "prod" {
		t.Fatalf("entries: %+v", h.Entries)
	}
	for i := 0; i < maxEntries+10; i++ {
		h.Add(fmt.Sprintf("select %d", i+100), "local", "app")
	}
	if len(h.Entries) != maxEntries {
		t.Fatalf("len=%d, want %d", len(h.Entries), maxEntries)
	}
	if h.Entries[0].Query != fmt.Sprintf("select %d", maxEntries+109) {
		t.Fatalf("most recent first: %q", h.Entries[0].Query)
	}
}

// isolate points the config directory to a temporary one.
func isolate(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
}

func TestSaveLoadRoundTrip(t *testing.T) {
	isolate(t)
	h, err := Load()
	if err != nil || len(h.Entries) != 0 {
		t.Fatalf("missing file: %v %+v", err, h)
	}
	h.Add("select 1", "local", "app")
	if err := h.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil || len(got.Entries) != 1 || got.Entries[0].Query != "select 1" || got.Entries[0].Database != "app" {
		t.Fatalf("round trip: %v %+v", err, got)
	}
	p, _ := config.HistoryPath()
	if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("history must be private: %v %v", info, err)
	}
}

// A corrupted history must never block the app.
func TestLoadCorrupted(t *testing.T) {
	isolate(t)
	p, _ := config.HistoryPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := Load()
	if err != nil || len(h.Entries) != 0 {
		t.Fatalf("corrupted: %v %+v", err, h)
	}
}
