package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/history"
	"github.com/Weldd2/pgak/internal/i18n"
)

// End-to-end against local postgres: PGAK_LIVE=1 go test ./internal/ui -run TestLiveFlow
func TestLiveFlow(t *testing.T) {
	if os.Getenv("PGAK_LIVE") != "1" {
		t.Skip("PGAK_LIVE != 1")
	}
	cfg := &config.Config{Connections: []config.Connection{
		{Name: "local", Host: "localhost", Port: 5432, User: os.Getenv("USER"), Database: "postgres"},
	}}
	a := NewApp(cfg, &history.History{})
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	// connect (run the command synchronously)
	msg := connectCmd(context.Background(), cfg.Connections[0], "")()
	a.Update(msg)
	if a.client == nil {
		t.Fatalf("not connected: %s", a.status)
	}
	if a.connName != "local" || a.database != "postgres" {
		t.Fatalf("conn=%s db=%s", a.connName, a.database)
	}

	// focus the editor, type a query and execute
	press(a, "enter")
	press(a, "i", "s", "e", "l", "e", "c", "t", " ", "4", "2", " ", "a", "s", " ", "n", "esc")
	_, cmd := a.runQuery()
	if cmd == nil {
		t.Fatal("expected query cmd")
	}
	a.Update(cmd())
	if a.statusErr {
		t.Fatalf("query failed: %s", a.status)
	}
	if len(a.res.Rows) != 1 || a.res.Rows[0][0] != "42" {
		t.Fatalf("rows: %v", a.res.Rows)
	}
	if a.zone != ZoneResults || !a.focused {
		t.Fatal("focus should move to results after query")
	}
	if len(a.hist.Entries) != 1 {
		t.Fatalf("history: %v", a.hist.Entries)
	}
	v := a.View()
	if !strings.Contains(v, "42") {
		t.Fatal("result not rendered")
	}

	// quick action: list tables
	_, cmd = a.handleQuickAction("sql:tables")
	if cmd == nil {
		t.Fatal("expected cmd")
	}
	a.Update(cmd())
	if a.statusErr {
		t.Fatalf("quick action failed: %s", a.status)
	}

	// the selected schema must be applied as search_path
	a.ed.SetValue("show search_path")
	_, cmd = a.runQuery()
	a.Update(cmd())
	if a.statusErr {
		t.Fatalf("show search_path failed: %s", a.status)
	}
	if len(a.res.Rows) != 1 || !strings.Contains(a.res.Rows[0][0], a.schema) {
		t.Fatalf("search_path=%v, schéma attendu %q", a.res.Rows, a.schema)
	}

	// several statements → one tab each, errors in their own tab
	a.ed.SetValue("select 1 as a;\nselect * from table_that_does_not_exist;\nselect 3 as c;")
	_, cmd = a.runQuery()
	a.Update(cmd())
	if len(a.tabs) != 3 {
		t.Fatalf("tabs=%d status=%s", len(a.tabs), a.status)
	}
	if a.curTab != 1 || !a.tabs[1].err || a.res.Err == "" {
		t.Fatalf("failing tab should be selected: cur=%d err=%q", a.curTab, a.res.Err)
	}
	if a.tabs[0].res.Rows[0][0] != "1" || a.tabs[2].res.Rows[0][0] != "3" {
		t.Fatalf("tab rows: %v / %v", a.tabs[0].res.Rows, a.tabs[2].res.Rows)
	}
	press(a, "L")
	if a.curTab != 2 || a.res.Rows[0][0] != "3" {
		t.Fatalf("L: cur=%d rows=%v", a.curTab, a.res.Rows)
	}
	if !strings.Contains(a.View(), "1:select 1 as a") {
		t.Fatal("tab bar not rendered")
	}

	// the banner must reflect the schema
	if !strings.Contains(a.ed.View(), "search_path") {
		t.Fatal("banner not rendered in editor view")
	}
}

// Cell editing from the UI against local postgres: PGAK_LIVE=1 go test ./internal/ui -run TestLiveCellEdit
func TestLiveCellEdit(t *testing.T) {
	if os.Getenv("PGAK_LIVE") != "1" {
		t.Skip("PGAK_LIVE != 1")
	}
	i18n.SetLanguage("fr")
	cfg := &config.Config{Language: "fr", Connections: []config.Connection{
		{Name: "local", Host: "localhost", Port: 5432, User: os.Getenv("USER"), Database: "postgres"},
	}}
	a := NewApp(cfg, &history.History{})
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	a.Update(connectCmd(context.Background(), cfg.Connections[0], "")())
	if a.client == nil {
		t.Fatalf("not connected: %s", a.status)
	}
	run := func(sql string) {
		a.ed.SetValue(sql)
		_, cmd := a.runQuery()
		a.Update(cmd())
		if a.statusErr {
			t.Fatalf("%s: %s", sql, a.status)
		}
	}
	run(`CREATE TEMP TABLE pgak_ui_edit (id int PRIMARY KEY, name text)`)
	run(`INSERT INTO pgak_ui_edit VALUES (1, 'one'), (2, 'two')`)
	run(`SELECT id, name, length(name) AS len FROM pgak_ui_edit ORDER BY id`)
	if a.zone != ZoneResults || !a.focused {
		t.Fatal("results should be focused")
	}
	// edit name of row 2: "two" → "twoX"
	press(a, "j", "l", "i", "X", "enter")
	if !a.busy {
		t.Fatalf("update should be running: %s", a.status)
	}
	// run the pending command synchronously
	_, cmd := a.applyCellEdit(&CellEdit{Row: 1, Col: 1, Value: "twoX"})
	a.Update(cmd())
	if a.statusErr || a.res.cell(1, 1) != "twoX" {
		t.Fatalf("status=%q cell=%q", a.status, a.res.cell(1, 1))
	}
	run(`SELECT name FROM pgak_ui_edit WHERE id = 2`)
	if a.res.cell(0, 0) != "twoX" {
		t.Fatalf("not persisted: %v", a.res.Rows)
	}
	// computed column: refused with a message
	run(`SELECT id, name, length(name) AS len FROM pgak_ui_edit ORDER BY id`)
	press(a, "$", "i")
	if a.res.Editing() || !strings.Contains(a.status, "Non éditable") {
		t.Fatalf("computed column: editing=%v status=%q", a.res.Editing(), a.status)
	}
}

// Cancel, row cap, transaction state and completion against a real server.
func TestLiveSafetyFlow(t *testing.T) {
	if os.Getenv("PGAK_LIVE") != "1" {
		t.Skip("PGAK_LIVE != 1")
	}
	i18n.SetLanguage("fr")
	cfg := &config.Config{MaxRows: 5, Connections: []config.Connection{
		{Name: "local", Host: "localhost", Port: 5432, User: os.Getenv("USER"), Database: "postgres"},
	}}
	a := NewApp(cfg, &history.History{})
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	_, cmd := a.Update(connectCmd(context.Background(), cfg.Connections[0], "")())
	if a.client == nil || cmd == nil {
		t.Fatalf("not connected: %s", a.status)
	}
	a.Update(cmd()) // completions
	run := func(sql string) {
		t.Helper()
		a.ed.SetValue(sql)
		_, cmd := a.runQuery()
		if cmd == nil {
			t.Fatalf("%s: not started (%s)", sql, a.status)
		}
		a.Update(cmd())
	}

	// row cap
	run("select g from generate_series(1, 100000) g")
	if len(a.res.Rows) != 5 || !strings.Contains(a.resInfo, "tronqué") {
		t.Fatalf("rows=%d info=%q status=%q", len(a.res.Rows), a.resInfo, a.status)
	}

	// esc cancels a running statement, the session survives
	a.ed.SetValue("select pg_sleep(30)")
	_, cmd = a.runQuery()
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	time.Sleep(300 * time.Millisecond)
	press(a, "esc")
	select {
	case msg := <-done:
		a.Update(msg)
	case <-time.After(10 * time.Second):
		t.Fatal("the statement was not canceled")
	}
	if a.busy || a.status != "requête annulée" {
		t.Fatalf("busy=%v status=%q", a.busy, a.status)
	}

	// transaction badge
	run("begin")
	if a.txStatus != db.TxActive || !strings.Contains(a.statusBar(), "TX") {
		t.Fatalf("tx=%c", a.txStatus)
	}
	run("select 1/0")
	if a.txStatus != db.TxFailed {
		t.Fatalf("tx=%c after an error", a.txStatus)
	}
	run("rollback")
	if a.txStatus != db.TxIdle || a.statusErr {
		t.Fatalf("tx=%c status=%q", a.txStatus, a.status)
	}
	a.client.Close(context.Background())
}

// gd / gr against a real server: PGAK_LIVE=1 go test ./internal/ui -run TestLiveForeignKeyNav
// The schema cache is loaded per schema name, so the tables live in a
// throwaway schema (temp tables sit in pg_temp_N), dropped at the end.
func TestLiveForeignKeyNav(t *testing.T) {
	if os.Getenv("PGAK_LIVE") != "1" {
		t.Skip("PGAK_LIVE != 1")
	}
	i18n.SetLanguage("fr")
	cfg := &config.Config{Language: "fr", Connections: []config.Connection{
		{Name: "local", Host: "localhost", Port: 5432, User: os.Getenv("USER"), Database: "postgres"},
	}}
	a := NewApp(cfg, &history.History{})
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	a.Update(connectCmd(context.Background(), cfg.Connections[0], "")())
	if a.client == nil {
		t.Fatalf("not connected: %s", a.status)
	}
	ctx := context.Background()
	schema := fmt.Sprintf("pgak_nav_test_%d", os.Getpid())
	q := db.QuoteIdent(schema)
	t.Cleanup(func() {
		_, _ = a.client.Query(context.Background(), "DROP SCHEMA IF EXISTS "+q+" CASCADE")
		a.client.Close(context.Background())
	})
	for _, stmt := range []string{
		"CREATE SCHEMA " + q,
		"CREATE TABLE " + q + ".parent (id int PRIMARY KEY, name text)",
		"CREATE TABLE " + q + ".child (id int PRIMARY KEY, parent_id int REFERENCES " + q + ".parent (id), label text)",
		"INSERT INTO " + q + ".parent VALUES (1, 'one'), (2, 'it''s two')",
		"INSERT INTO " + q + ".child VALUES (10, 2, 'a'), (11, 2, 'b'), (12, 1, 'c'), (13, NULL, 'd')",
	} {
		if _, err := a.client.Query(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	// the navigator previews the new schema (loaded in the background,
	// without making the app busy), then l switches to it
	a.schemas = append(a.schemas, schema)
	a.openNavigator(lvlSchema, "")
	a.navSelect(schema)
	cmd := a.navNeeds()
	if cmd == nil || a.busy {
		t.Fatal("navigator: expected a background load of the schema")
	}
	a.Update(cmd())
	if p := a.navPreview(lvlSchema, schema); !strings.Contains(p, "Tables (2)") || !strings.Contains(p, "child") {
		t.Fatalf("navigator preview: %q", p)
	}
	press(a, "l")
	if a.schema != schema || !a.schemaInfoReady() || a.nav == nil || a.nav.level != lvlTable {
		t.Fatalf("navigator l: schema=%q ready=%v", a.schema, a.schemaInfoReady())
	}
	if p := a.navPreview(lvlTable, "child"); !strings.Contains(p, "parent_id  integer  → parent.id") {
		t.Fatalf("navigator table preview: %q", p)
	}
	press(a, "esc")

	// switch the app to the schema and load its cache the normal way
	a.schema = schema
	a.Update(completionsCmd(a.client, a.schema)())
	if !a.schemaInfoReady() || len(a.schemaInfo.FKs) != 1 {
		t.Fatalf("schema cache: %+v", a.schemaInfo)
	}

	a.ed.SetValue("SELECT * FROM child ORDER BY id")
	_, cmd = a.runQuery()
	a.Update(cmd())
	if a.statusErr || len(a.res.Rows) != 4 {
		t.Fatalf("select: %s %v", a.status, a.res.Rows)
	}

	// gd on parent_id of child 11 → parent 2
	press(a, "j", "l", "g")
	_, cmd = a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	if cmd == nil {
		t.Fatalf("gd: nothing to run (%s)", a.status)
	}
	a.Update(cmd())
	if a.statusErr || len(a.tabs) != 2 || a.curTab != 1 {
		t.Fatalf("gd: status=%q tabs=%d cur=%d", a.status, len(a.tabs), a.curTab)
	}
	if len(a.res.Rows) != 1 || a.res.Rows[0][0] != "2" || a.res.Rows[0][1] != "it's two" {
		t.Fatalf("gd rows: %v", a.res.Rows)
	}
	if a.ed.Value() != "SELECT * FROM child ORDER BY id" || len(a.hist.Entries) != 1 {
		t.Fatalf("editor %q / history %d touched", a.ed.Value(), len(a.hist.Entries))
	}
	// the appended tab is editable like any result
	if err := a.res.CanEdit(1); err != nil {
		t.Fatalf("appended tab not editable: %v", err)
	}

	// gr from the parent row (cursor on name) → its two children
	press(a, "l", "g")
	_, cmd = a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if cmd == nil {
		t.Fatalf("gr: nothing to run (%s)", a.status)
	}
	a.Update(cmd())
	if a.statusErr || len(a.tabs) != 3 || a.curTab != 2 {
		t.Fatalf("gr: status=%q tabs=%d cur=%d", a.status, len(a.tabs), a.curTab)
	}
	var ids []string
	for _, r := range a.res.Rows {
		ids = append(ids, r[0])
	}
	if got := strings.Join(ids, ","); got != "10,11" && got != "11,10" {
		t.Fatalf("gr rows: %v", a.res.Rows)
	}

	// back to the first tab: gd on the NULL parent_id has nothing to follow
	press(a, "H", "H", "G", "g") // cursor still on parent_id
	_, cmd = a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	if cmd != nil || !a.statusErr || a.status != "NULL : rien à suivre" {
		t.Fatalf("NULL: cmd=%v status=%q", cmd != nil, a.status)
	}
	if len(a.tabs) != 3 {
		t.Fatalf("tabs=%d", len(a.tabs))
	}
}
