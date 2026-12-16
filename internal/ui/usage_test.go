package ui

import (
	"errors"
	"testing"

	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/usage"
)

func testSchema() *db.SchemaInfo {
	return &db.SchemaInfo{
		Schema: "public",
		Tables: []string{"Orders", "users"},
		Cols: map[string][]db.Column{
			"Orders": {{Name: "id", PK: true}, {Name: "user_id"}},
			"users":  {{Name: "id", PK: true}, {Name: "name"}},
		},
	}
}

// The schema load is cached on the App and feeds the editor completion; a
// load for a schema left meanwhile is dropped.
func TestCompletionsMsgCachesSchema(t *testing.T) {
	a := newTestApp()
	other := testSchema()
	other.Schema = "ventes"
	a.Update(completionsMsg{info: other})
	if a.schemaInfo != nil {
		t.Fatal("a load for another schema must be ignored")
	}
	a.Update(completionsMsg{info: testSchema()})
	if a.schemaInfo == nil || len(a.schemaInfo.Tables) != 2 {
		t.Fatalf("schemaInfo: %+v", a.schemaInfo)
	}
	a.Update(completionsMsg{err: errors.New("boom")})
	if a.schemaInfo == nil {
		t.Fatal("a failed reload keeps the cache")
	}
}

// Successful statements count a use of the schema tables they name; failed
// ones, unknown tables and other schemas do not.
func TestRunRecordsUsage(t *testing.T) {
	a := newTestApp()
	a.connName, a.database = "local", "appdb"
	store := usage.New()
	a.SetUsage(store)

	// no schema cache yet: nothing recorded
	multiRun(a, okStmt("select * from users", []string{"id"}))
	if store.Score("appdb/public", "users") != 0 {
		t.Fatal("recorded without a schema cache")
	}

	a.Update(completionsMsg{info: testSchema()})
	multiRun(a,
		okStmt("select * from users u join orders o on o.user_id = u.id join users v on true", []string{"id"}),
		okStmt("select * from nope, ventes.users", []string{"id"}),
		stmtResult{sql: "delete from orders", err: errors.New("denied")},
	)
	if got := store.Score("appdb/public", "users"); got < 0.99 || got > 1.01 {
		t.Fatalf("users score %v, want 1 (once per statement)", got)
	}
	if got := store.Score("appdb/public", "Orders"); got < 0.99 || got > 1.01 {
		t.Fatalf("orders score %v, want 1 (the failed delete does not count)", got)
	}
	if store.Score("appdb/public", "nope") != 0 {
		t.Fatal("unknown table recorded")
	}
	if got := store.Rank("appdb/public", []string{"a", "users"}); got[0] != "users" {
		t.Fatalf("rank: %v", got)
	}
	// saved to usage.json (HOME is a temp dir, see TestMain)
	l, err := usage.Load()
	if err != nil || l.Missing() || l.Score("appdb/public", "users") == 0 {
		t.Fatalf("usage not saved: %v", err)
	}
}

// Without a usage store, runs work as before.
func TestRunWithoutUsageStore(t *testing.T) {
	a := newTestApp()
	a.Update(completionsMsg{info: testSchema()})
	multiRun(a, okStmt("select * from users", []string{"id"}))
	if len(a.tabs) != 1 {
		t.Fatalf("tabs: %d", len(a.tabs))
	}
}

// A run with a successful CREATE / ALTER / DROP reloads the schema cache.
func TestDDLReloadsSchema(t *testing.T) {
	a := newTestApp()
	a.client = &db.Client{} // never dialed: the returned command is not run
	_, cmd := a.Update(queryDoneMsg{query: "select 1", results: []stmtResult{
		okStmt("select 1", []string{"x"}),
	}})
	if cmd != nil {
		t.Fatal("no reload without DDL")
	}
	_, cmd = a.Update(queryDoneMsg{query: "x", results: []stmtResult{
		okStmt("select 1", []string{"x"}),
		{sql: "drop table t", err: errors.New("no such table")},
	}})
	if cmd != nil {
		t.Fatal("a failed DDL does not reload")
	}
	_, cmd = a.Update(queryDoneMsg{query: "x", results: []stmtResult{
		okStmt("select 1", []string{"x"}),
		{sql: "create table t (id int)", res: &db.Result{}},
	}})
	if cmd == nil {
		t.Fatal("DDL must reload the schema")
	}
}
