package db

import (
	"strings"
	"testing"
)

// The catalog queries take the schema and table as string literals: quotes
// in the names are doubled, never closing the literal.
func TestIndexesQueryEscapes(t *testing.T) {
	q := IndexesQuery("ven'tes", "o'rders")
	if !strings.Contains(q, "schemaname = 'ven''tes' AND tablename = 'o''rders'") {
		t.Fatalf("query not escaped:\n%s", q)
	}
	if !strings.HasPrefix(q, "SELECT indexname, indexdef\nFROM pg_indexes") {
		t.Fatalf("query:\n%s", q)
	}
	if q := IndexesQuery("public", "users"); !strings.Contains(q, "schemaname = 'public' AND tablename = 'users'") {
		t.Fatalf("query:\n%s", q)
	}
}
