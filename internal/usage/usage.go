// Package usage keeps how often each table is used, to rank tables by
// "frecency" (frequency with an exponential decay) and remember the
// pinned ones. It is stored in usage.json next to the config.
package usage

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/history"
)

// HalfLife is the time after which a use counts half as much.
const HalfLife = 14 * 24 * time.Hour

// minScore: below it (once decayed), an unpinned table is forgotten on
// Save (about three months after a single use).
const minScore = 0.01

// Table is the usage of one table.
type Table struct {
	Score  float64   `json:"score"` // as of Last
	Last   time.Time `json:"last"`
	Pinned bool      `json:"pinned,omitempty"`
}

// Store holds the usage of tables by key ("database/schema", see Key): the
// key does not name the connection, so prod, staging and a local copy of a
// database share their favorites. Table names are stored lower-cased and
// matched case-insensitively. A nil *Store is valid and does nothing.
type Store struct {
	Keys map[string]map[string]*Table `json:"keys"`

	// Now is the clock used by Rank and Save (time.Now when nil).
	Now func() time.Time `json:"-"`

	missing bool // no usage.json at load time
}

// Key returns the store key of a schema of a database.
func Key(database, schema string) string { return database + "/" + schema }

// New returns an empty store.
func New() *Store { return &Store{Keys: map[string]map[string]*Table{}} }

// Load reads usage.json. A missing file yields an empty store flagged
// Missing (see SeedFromHistory); a corrupt one an empty store.
func Load() (*Store, error) {
	p, err := config.UsagePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			s := New()
			s.missing = true
			return s, nil
		}
		return nil, err
	}
	s := New()
	if err := json.Unmarshal(data, s); err != nil || s.Keys == nil {
		// corrupt usage should never block the app
		return New(), nil
	}
	return s, nil
}

// Missing reports whether usage.json did not exist when the store was
// loaded (first launch with this feature).
func (s *Store) Missing() bool { return s != nil && s.missing }

// Save writes usage.json, forgetting the unpinned tables whose score has
// decayed to nearly nothing.
func (s *Store) Save() error {
	if s == nil {
		return nil
	}
	now := s.now()
	for key, tables := range s.Keys {
		for name, t := range tables {
			if !t.Pinned && decayed(t, now) < minScore {
				delete(tables, name)
			}
		}
		if len(tables) == 0 {
			delete(s.Keys, key)
		}
	}
	p, err := config.UsagePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(p, append(data, '\n'), 0o600); err != nil {
		return err
	}
	s.missing = false
	return nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// decayed returns the score of t as of now: score × 0.5^(Δt / HalfLife).
func decayed(t *Table, now time.Time) float64 {
	dt := now.Sub(t.Last)
	if dt <= 0 {
		return t.Score
	}
	return t.Score * math.Pow(0.5, float64(dt)/float64(HalfLife))
}

func (s *Store) get(key, table string) *Table {
	if s == nil || s.Keys[key] == nil {
		return nil
	}
	return s.Keys[key][strings.ToLower(table)]
}

func (s *Store) entry(key, table string) *Table {
	if s.Keys == nil {
		s.Keys = map[string]map[string]*Table{}
	}
	tables := s.Keys[key]
	if tables == nil {
		tables = map[string]*Table{}
		s.Keys[key] = tables
	}
	name := strings.ToLower(table)
	t := tables[name]
	if t == nil {
		t = &Table{}
		tables[name] = t
	}
	return t
}

// Hit records a use of a table at the given time: the score decays from
// its last use, then grows by one.
func (s *Store) Hit(key, table string, at time.Time) {
	if s == nil || table == "" {
		return
	}
	t := s.entry(key, table)
	t.Score = decayed(t, at) + 1
	if at.After(t.Last) {
		t.Last = at
	}
}

// Score returns the decayed score of a table as of now (0 when unknown).
func (s *Store) Score(key, table string) float64 {
	t := s.get(key, table)
	if t == nil {
		return 0
	}
	return decayed(t, s.now())
}

// Pinned reports whether a table is pinned.
func (s *Store) Pinned(key, table string) bool {
	t := s.get(key, table)
	return t != nil && t.Pinned
}

// TogglePin pins or unpins a table and returns its new state.
func (s *Store) TogglePin(key, table string) bool {
	if s == nil || table == "" {
		return false
	}
	t := s.entry(key, table)
	t.Pinned = !t.Pinned
	return t.Pinned
}

// Rank returns tables sorted for display: pinned first, then by decayed
// score (highest first), then alphabetically (case-insensitive). Tables
// never used keep alphabetical order at the end. Only the given tables are
// returned.
func (s *Store) Rank(key string, tables []string) []string {
	type ranked struct {
		name   string
		lower  string
		pinned bool
		score  float64
	}
	now := time.Time{}
	if s != nil {
		now = s.now()
	}
	rs := make([]ranked, len(tables))
	for i, name := range tables {
		r := ranked{name: name, lower: strings.ToLower(name)}
		if t := s.get(key, name); t != nil {
			r.pinned = t.Pinned
			r.score = decayed(t, now)
		}
		rs[i] = r
	}
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]
		if a.pinned != b.pinned {
			return a.pinned
		}
		if a.score != b.score {
			return a.score > b.score
		}
		return a.lower < b.lower
	})
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.name
	}
	return out
}

// HitStatement records one use of every table a statement names (once per
// table), for the tables accepted by keep (all when keep is nil). It
// returns the number of tables recorded.
func (s *Store) HitStatement(key, stmt string, at time.Time, keep func(db.TableRef) (string, bool)) int {
	if s == nil {
		return 0
	}
	seen := map[string]bool{}
	n := 0
	for _, ref := range db.TablesIn(stmt) {
		name := ref.Name
		if keep != nil {
			var ok bool
			if name, ok = keep(ref); !ok {
				continue
			}
		}
		if l := strings.ToLower(name); !seen[l] {
			seen[l] = true
			s.Hit(key, name, at)
			n++
		}
	}
	return n
}

// SeedFromHistory replays the query history (most recent first, as
// stored) into an empty store, oldest first and at the time each query
// ran, so that the first launch already knows the usual tables. Without a
// schema at hand, every table is filed under the database's "public"
// schema (unless the query qualifies it with another schema) and kept
// as written: Rank only ranks the tables it is given, so names that are
// not tables are harmless.
func (s *Store) SeedFromHistory(entries []history.Entry) {
	if s == nil {
		return
	}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Database == "" {
			continue
		}
		key := Key(e.Database, "public")
		publicOnly := func(ref db.TableRef) (string, bool) {
			return ref.Name, ref.Schema == "" || ref.Schema == "public"
		}
		for _, stmt := range db.SplitStatements(e.Query) {
			s.HitStatement(key, stmt, e.At, publicOnly)
		}
	}
}
