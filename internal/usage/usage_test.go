package usage

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/history"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

// sandbox points the config directory to a temp dir.
func sandbox(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp)
	p, err := config.UsagePath()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestHitDecay(t *testing.T) {
	s := New()
	s.Now = func() time.Time { return t0 }
	s.Hit("app/public", "users", t0)
	if got := s.Score("app/public", "users"); !near(got, 1) {
		t.Fatalf("first hit: %v", got)
	}
	s.Hit("app/public", "Users", t0) // case-insensitive
	if got := s.Score("app/public", "USERS"); !near(got, 2) {
		t.Fatalf("second hit: %v", got)
	}
	// one half-life later: 2 × 0.5 + 1
	s.Hit("app/public", "users", t0.Add(14*day))
	s.Now = func() time.Time { return t0.Add(14 * day) }
	if got := s.Score("app/public", "users"); !near(got, 2) {
		t.Fatalf("after a half-life: %v", got)
	}
	s.Now = func() time.Time { return t0.Add(28 * day) }
	if got := s.Score("app/public", "users"); !near(got, 1) {
		t.Fatalf("decay to now: %v", got)
	}
	if got := s.Score("app/other", "users"); got != 0 {
		t.Fatalf("keys are separate: %v", got)
	}
}

func TestRank(t *testing.T) {
	s := New()
	key := "app/public"
	now := t0.Add(30 * day)
	s.Now = func() time.Time { return now }
	// old but heavy: 8 hits 28 days ago → 2 now; recent single hit → 1
	for i := 0; i < 8; i++ {
		s.Hit(key, "orders", now.Add(-28*day))
	}
	s.Hit(key, "items", now)
	s.Hit(key, "logs", now.Add(-70*day)) // 1/32
	s.TogglePin(key, "zeta")
	s.Hit("other/public", "alpha", now) // another key does not count
	tables := []string{"alpha", "Beta", "items", "logs", "orders", "zeta", "gamma"}
	got := s.Rank(key, tables)
	want := []string{"zeta", "orders", "items", "logs", "alpha", "Beta", "gamma"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Rank:\n got: %v\nwant: %v", got, want)
	}
	// equal scores: alphabetical
	s2 := New()
	s2.Now = func() time.Time { return now }
	s2.Hit(key, "b", now)
	s2.Hit(key, "a", now)
	if got := s2.Rank(key, []string{"c", "b", "a"}); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("ties: %v", got)
	}
	// only the given tables come back
	if got := s.Rank(key, []string{"items"}); !reflect.DeepEqual(got, []string{"items"}) {
		t.Fatalf("subset: %v", got)
	}
}

func TestPin(t *testing.T) {
	s := New()
	if s.Pinned("k", "t") {
		t.Fatal("pinned by default")
	}
	if !s.TogglePin("k", "T") || !s.Pinned("k", "t") {
		t.Fatal("pin")
	}
	if s.TogglePin("k", "t") || s.Pinned("k", "T") {
		t.Fatal("unpin")
	}
}

func TestNilStore(t *testing.T) {
	var s *Store
	s.Hit("k", "t", t0)
	if s.TogglePin("k", "t") || s.Pinned("k", "t") || s.Score("k", "t") != 0 || s.Missing() {
		t.Fatal("nil store must be inert")
	}
	if got := s.Rank("k", []string{"b", "a"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("nil Rank: %v", got)
	}
	if s.HitStatement("k", "select * from t", t0, nil) != 0 {
		t.Fatal("nil HitStatement")
	}
	s.SeedFromHistory([]history.Entry{{Query: "select * from t", Database: "d"}})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
}

func TestSaveLoad(t *testing.T) {
	p := sandbox(t)
	s, err := Load()
	if err != nil || !s.Missing() {
		t.Fatalf("missing file: %v %v", s, err)
	}
	now := time.Now()
	s.Hit("app/public", "users", now)
	s.TogglePin("app/public", "orders")
	s.Hit("app/public", "stale", now.Add(-200*day)) // decayed to nothing: dropped
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if s.Missing() {
		t.Fatal("still missing after Save")
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	l, err := Load()
	if err != nil || l.Missing() {
		t.Fatalf("reload: %v", err)
	}
	if !near(l.Score("app/public", "users"), s.Score("app/public", "users")) || !l.Pinned("app/public", "orders") {
		t.Fatalf("round trip: %+v", l.Keys)
	}
	if l.get("app/public", "stale") != nil {
		t.Fatal("stale entry kept")
	}
	// corrupt file: empty store, not missing
	if err := os.WriteFile(p, []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err != nil || c.Missing() || len(c.Keys) != 0 {
		t.Fatalf("corrupt: %+v %v", c, err)
	}
	if filepath.Base(p) != "usage.json" {
		t.Fatalf("path %s", p)
	}
}

func TestHitStatement(t *testing.T) {
	s := New()
	s.Now = func() time.Time { return t0 }
	known := map[string]string{"users": "users", "orders": "Orders"}
	keep := func(ref db.TableRef) (string, bool) {
		if ref.Schema != "" && ref.Schema != "public" {
			return "", false
		}
		n, ok := known[ref.Name]
		return n, ok
	}
	n := s.HitStatement("k", "select * from users a join users b on true join orders o on true join nope on true join other.users on true", t0, keep)
	if n != 2 {
		t.Fatalf("hits: %d", n)
	}
	if !near(s.Score("k", "users"), 1) || !near(s.Score("k", "orders"), 1) || s.Score("k", "nope") != 0 {
		t.Fatalf("scores: %+v", s.Keys)
	}
}

func TestSeedFromHistory(t *testing.T) {
	s := New()
	now := t0.Add(28 * day)
	s.Now = func() time.Time { return now }
	// most recent first, as stored
	h := []history.Entry{
		{Query: "select * from orders; select * from users", Database: "app", At: now},
		{Query: "select * from users join audit.log on true", Database: "app", At: t0},
		{Query: "select * from users", Database: "", At: t0},
		{Query: "select * from items", Database: "shop", At: t0.Add(14 * day)},
	}
	s.SeedFromHistory(h)
	// users: 1 at t0, decayed 0.25 at now, + 1
	if got := s.Score("app/public", "users"); !near(got, 1.25) {
		t.Fatalf("users: %v", got)
	}
	if got := s.Score("app/public", "orders"); !near(got, 1) {
		t.Fatalf("orders: %v", got)
	}
	if s.get("app/public", "log") != nil || s.get("app/audit", "log") != nil {
		t.Fatal("other schemas are not seeded")
	}
	if got := s.Score("shop/public", "items"); !near(got, 0.5) {
		t.Fatalf("items: %v", got)
	}
	if len(s.Keys) != 2 {
		t.Fatalf("keys: %v", s.Keys)
	}
}
