package ui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/usage"
)

// Relations of the foreign key tests (table oid → table):
//
//	users(id pk, name, email)
//	orders(id pk, user_id → users.id, shop_org, shop_code, note),
//	  (shop_org, shop_code) → shops(org, code)
//	shops(org, code)
//	invoices(id, buyer_id → users.id)
//	profiles(email → users.email)
//	logs.audit(user_id → users.id)
var navTables = map[uint32]db.Table{
	1: db.NewTable("public", "users", []string{"id", "name", "email"}, 1),
	2: db.NewTable("public", "orders", []string{"id", "user_id", "shop_org", "shop_code", "note"}, 1),
	3: db.NewTable("public", "shops", []string{"org", "code"}, 1, 2),
}

func navSchema(fks ...db.ForeignKey) *db.SchemaInfo {
	if fks == nil {
		fks = []db.ForeignKey{
			{Schema: "public", Table: "orders", Columns: []string{"user_id"},
				RefSchema: "public", RefTable: "users", RefColumns: []string{"id"}},
			{Schema: "public", Table: "orders", Columns: []string{"shop_org", "shop_code"},
				RefSchema: "public", RefTable: "shops", RefColumns: []string{"org", "code"}},
			{Schema: "public", Table: "invoices", Columns: []string{"buyer_id"},
				RefSchema: "public", RefTable: "users", RefColumns: []string{"id"}},
			{Schema: "public", Table: "profiles", Columns: []string{"email"},
				RefSchema: "public", RefTable: "users", RefColumns: []string{"email"}},
			{Schema: "logs", Table: "audit", Columns: []string{"user_id"},
				RefSchema: "public", RefTable: "users", RefColumns: []string{"id"}},
		}
	}
	return &db.SchemaInfo{Schema: "public", FKs: fks,
		Tables: []string{"invoices", "orders", "profiles", "shops", "users"}}
}

// src builds the column origins of a result: pairs of (table oid, attnum).
func src(pairs ...int) []db.ColumnSource {
	out := make([]db.ColumnSource, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, db.ColumnSource{TableOID: uint32(pairs[i]), AttNum: uint16(pairs[i+1])})
	}
	return out
}

// navApp is a connected app with the schema cache loaded and one result tab.
func navApp(t *testing.T, cols []string, sources []db.ColumnSource, rows ...[]string) *App {
	t.Helper()
	a := connectedApp()
	a.schemaInfo = navSchema()
	res := &db.Result{Columns: cols, Rows: rows, Sources: sources, Tables: navTables, IsSelect: true}
	a.Update(queryDoneMsg{query: "select", results: []stmtResult{{sql: "select", res: res}}})
	if len(a.tabs) != 1 || a.zone != ZoneResults || !a.focused {
		t.Fatalf("setup: tabs=%d zone=%v", len(a.tabs), a.zone)
	}
	return a
}

// navKey sends one key and returns the command it produced.
func navKey(a *App, k string) tea.Cmd {
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
	return cmd
}

func wantNav(t *testing.T, a *App, dir byte, want ...string) {
	t.Helper()
	got, err := a.navTargets(dir)
	if err != nil {
		t.Fatalf("navTargets: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d targets %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i].sql != want[i] {
			t.Fatalf("target %d:\n got  %s\n want %s", i, got[i].sql, want[i])
		}
	}
}

func wantNavErr(t *testing.T, a *App, dir byte, want string) {
	t.Helper()
	_, err := a.navTargets(dir)
	if err == nil || err.Error() != want {
		t.Fatalf("error %v, want %q", err, want)
	}
	// the key reports it in the status bar and runs nothing
	a.status = ""
	if cmd := navKey(a, "g"); cmd != nil {
		t.Fatal("g alone ran something")
	}
	if cmd := navKey(a, string(dir)); cmd != nil || a.busy {
		t.Fatal("an unresolved hop ran something")
	}
	if !a.statusErr || a.status != want {
		t.Fatalf("status %q (err %v), want %q", a.status, a.statusErr, want)
	}
}

const usersByID7 = `SELECT * FROM "public"."users" WHERE "id" = '7'`

func TestNavDefinition(t *testing.T) {
	a := navApp(t, []string{"id", "user_id", "note"}, src(2, 1, 2, 2, 2, 5),
		[]string{"1", "7", "first"})
	press(a, "l") // user_id
	wantNav(t, a, navDef, usersByID7)
	if got, _ := a.navTargets(navDef); got[0].label != "→ users.id=7" {
		t.Fatalf("label %q", got[0].label)
	}

	cmd := navKey(a, "g")
	if cmd != nil || a.res.PendingKeys() != "g" {
		t.Fatalf("g should be pending: %q", a.res.PendingKeys())
	}
	if cmd = navKey(a, "d"); cmd == nil || !a.busy {
		t.Fatal("gd should run the hop")
	}
	if a.confirmSQL != "" {
		t.Fatal("a hop never asks for a confirmation")
	}

	// no foreign key on note
	a.end()
	press(a, "l")
	wantNavErr(t, a, navDef, "Aucune clé étrangère sur note")
}

// The cell is tied to its table column by origin, not by name.
func TestNavDefinitionAliasedColumn(t *testing.T) {
	a := navApp(t, []string{"u"}, src(2, 2), []string{"7"})
	wantNav(t, a, navDef, usersByID7)
}

func TestNavComputedColumn(t *testing.T) {
	a := navApp(t, []string{"upper"}, src(0, 0), []string{"X"})
	wantNavErr(t, a, navDef, "Pas une colonne de table : aucune clé étrangère à suivre")
	wantNavErr(t, a, navRef, "Pas une colonne de table : aucune clé étrangère à suivre")
}

func TestNavNull(t *testing.T) {
	a := navApp(t, []string{"user_id"}, src(2, 2), []string{db.NullLiteral})
	wantNavErr(t, a, navDef, "NULL : rien à suivre")
}

func TestNavCompositeKey(t *testing.T) {
	// cursor on shop_code; shop_org aliased and placed after it
	a := navApp(t, []string{"shop_code", "o"}, src(2, 4, 2, 3), []string{"it's", "3"})
	wantNav(t, a, navDef, `SELECT * FROM "public"."shops" WHERE "org" = '3' AND "code" = 'it''s'`)
	if got, _ := a.navTargets(navDef); got[0].label != "→ shops.(org, code)=(3, it's)" {
		t.Fatalf("label %q", got[0].label)
	}

	// shop_org missing from the result
	a = navApp(t, []string{"shop_code"}, src(2, 4), []string{"ab"})
	wantNavErr(t, a, navDef, "La colonne shop_org de la clé étrangère n'est pas dans le résultat")

	// a column of shop_org from another table does not count
	a = navApp(t, []string{"shop_code", "org"}, src(2, 4, 3, 1), []string{"ab", "3"})
	wantNavErr(t, a, navDef, "La colonne shop_org de la clé étrangère n'est pas dans le résultat")
}

// A column in several foreign keys: the single-column one wins.
func TestNavPrefersSingleColumnKey(t *testing.T) {
	a := navApp(t, []string{"shop_org", "shop_code"}, src(2, 3, 2, 4), []string{"3", "ab"})
	a.schemaInfo = navSchema(
		db.ForeignKey{Schema: "public", Table: "orders", Columns: []string{"shop_org", "shop_code"},
			RefSchema: "public", RefTable: "shops", RefColumns: []string{"org", "code"}},
		db.ForeignKey{Schema: "public", Table: "orders", Columns: []string{"shop_org"},
			RefSchema: "public", RefTable: "orgs", RefColumns: []string{"id"}},
	)
	wantNav(t, a, navDef, `SELECT * FROM "public"."orgs" WHERE "id" = '3'`)
}

// Sorting reorders the grid: the value comes from the row under the cursor.
func TestNavSortedGrid(t *testing.T) {
	a := navApp(t, []string{"id", "user_id"}, src(2, 1, 2, 2),
		[]string{"1", "9"}, []string{"2", "3"}, []string{"3", "5"})
	press(a, "l", "s") // ascending on user_id: 3, 5, 9
	press(a, "j")
	wantNav(t, a, navDef, `SELECT * FROM "public"."users" WHERE "id" = '5'`)
	press(a, "S", "j", "j") // descending: 9, 5, 3
	wantNav(t, a, navDef, `SELECT * FROM "public"."users" WHERE "id" = '3'`)
}

func TestNavDraftRow(t *testing.T) {
	a := navApp(t, []string{"id", "user_id"}, src(2, 1, 2, 2), []string{"1", "7"})
	press(a, "o")
	if !a.res.HasDraft() {
		t.Fatalf("no draft: %s", a.status)
	}
	wantNavErr(t, a, navDef, "Ligne brouillon : pas encore enregistrée, rien à suivre")
}

func TestNavSchemaNotLoaded(t *testing.T) {
	a := navApp(t, []string{"user_id"}, src(2, 2), []string{"7"})
	a.schemaInfo = nil
	wantNavErr(t, a, navDef, "Schéma pas encore chargé : réessayez dans un instant")
	a.schemaInfo = navSchema()
	a.schema = "ventes" // cache of another schema
	wantNavErr(t, a, navRef, "Schéma pas encore chargé : réessayez dans un instant")
}

func TestNavReferencesSingle(t *testing.T) {
	a := navApp(t, []string{"id", "name"}, src(1, 1, 1, 2), []string{"7", "bob"})
	a.schemaInfo = navSchema(db.ForeignKey{Schema: "public", Table: "orders", Columns: []string{"user_id"},
		RefSchema: "public", RefTable: "users", RefColumns: []string{"id"}})
	press(a, "l") // on name: every key referencing users counts
	wantNav(t, a, navRef, `SELECT * FROM "public"."orders" WHERE "user_id" = '7' LIMIT 100`)
	if got, _ := a.navTargets(navRef); got[0].label != "← orders.user_id=7" {
		t.Fatalf("label %q", got[0].label)
	}
	navKey(a, "g")
	if cmd := navKey(a, "r"); cmd == nil || !a.busy || a.modal != nil {
		t.Fatal("gr with one reference runs it right away")
	}
}

func TestNavReferencesSeveral(t *testing.T) {
	a := navApp(t, []string{"id", "name", "email"}, src(1, 1, 1, 2, 1, 3),
		[]string{"7", "bob", "b@x"})
	// on id: only the keys referencing id
	wantNav(t, a, navRef,
		`SELECT * FROM "public"."orders" WHERE "user_id" = '7' LIMIT 100`,
		`SELECT * FROM "public"."invoices" WHERE "buyer_id" = '7' LIMIT 100`,
		`SELECT * FROM "logs"."audit" WHERE "user_id" = '7' LIMIT 100`)
	// on email: only profiles
	press(a, "l", "l")
	wantNav(t, a, navRef, `SELECT * FROM "public"."profiles" WHERE "email" = 'b@x' LIMIT 100`)
	// on name: all of them
	press(a, "h")
	wantNav(t, a, navRef,
		`SELECT * FROM "public"."orders" WHERE "user_id" = '7' LIMIT 100`,
		`SELECT * FROM "public"."invoices" WHERE "buyer_id" = '7' LIMIT 100`,
		`SELECT * FROM "public"."profiles" WHERE "email" = 'b@x' LIMIT 100`,
		`SELECT * FROM "logs"."audit" WHERE "user_id" = '7' LIMIT 100`)

	// several: a list to pick from
	navKey(a, "g")
	if cmd := navKey(a, "r"); cmd != nil || a.busy {
		t.Fatal("several references: nothing runs before a pick")
	}
	if a.modal == nil || a.modalPurp != purpNav {
		t.Fatalf("no modal (status %q)", a.status)
	}
	var labels []string
	for _, it := range a.modal.items {
		labels = append(labels, it.Label)
	}
	if got := strings.Join(labels, " | "); got != "orders.user_id | invoices.buyer_id | profiles.email | logs.audit.user_id" {
		t.Fatalf("items: %s", got)
	}
	if !strings.Contains(a.View(), "Lignes qui référencent users") {
		t.Fatal("modal title not rendered")
	}
	press(a, "j") // invoices
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil || !a.busy || a.modal != nil {
		t.Fatal("picking a reference runs it")
	}
}

func TestNavReferencesNoneOrMissing(t *testing.T) {
	a := navApp(t, []string{"id", "user_id"}, src(2, 1, 2, 2), []string{"1", "7"})
	wantNavErr(t, a, navRef, "Rien ne référence orders")

	// users referenced, but its id is not in the result
	a = navApp(t, []string{"name"}, src(1, 2), []string{"bob"})
	a.schemaInfo = navSchema(db.ForeignKey{Schema: "public", Table: "orders", Columns: []string{"user_id"},
		RefSchema: "public", RefTable: "users", RefColumns: []string{"id"}})
	wantNavErr(t, a, navRef, "La colonne id (clé référencée) n'est pas dans le résultat")

	a = navApp(t, []string{"id"}, src(1, 1), []string{db.NullLiteral})
	wantNavErr(t, a, navRef, "NULL : rien à suivre")
}

// g followed by anything else than g / d / r does nothing; gg still works.
func TestNavOtherGKeys(t *testing.T) {
	a := navApp(t, []string{"id", "user_id"}, src(2, 1, 2, 2),
		[]string{"1", "7"}, []string{"2", "8"})
	press(a, "j", "l")
	if cmd := navKey(a, "g"); cmd != nil {
		t.Fatal("g ran something")
	}
	if cmd := navKey(a, "x"); cmd != nil || a.busy || a.statusErr || a.modal != nil {
		t.Fatalf("gx did something: %q", a.status)
	}
	if a.res.PendingKeys() != "" || a.res.CurRow() != 1 || a.res.CurCol() != 1 {
		t.Fatalf("gx moved: row %d col %d pending %q", a.res.CurRow(), a.res.CurCol(), a.res.PendingKeys())
	}
	press(a, "g", "g")
	if a.res.CurRow() != 0 || a.busy {
		t.Fatalf("gg: row %d", a.res.CurRow())
	}
}

// The hop result is appended as a new, fully working tab; the editor, the
// history and the other tabs are left alone, and the next run replaces
// everything.
func TestNavAppendsTab(t *testing.T) {
	a := connectedApp()
	a.schemaInfo = navSchema()
	store := usage.New()
	a.SetUsage(store)
	a.ed.SetValue("select * from orders; select 2")
	orders := &db.Result{Columns: []string{"id", "user_id"}, Rows: [][]string{{"1", "7"}},
		Sources: src(2, 1, 2, 2), Tables: navTables, IsSelect: true}
	multiRun(a, stmtResult{sql: "select * from orders", res: orders}, okStmt("select 2", []string{"n"}, []string{"2"}))
	if len(a.tabs) != 2 || len(a.hist.Entries) != 1 {
		t.Fatalf("setup: tabs=%d hist=%d", len(a.tabs), len(a.hist.Entries))
	}
	ordersScore := store.Score("postgres/public", "orders")

	// gd from the first tab
	a.selectTab(0)
	press(a, "l")
	target, err := a.navTargets(navDef)
	if err != nil {
		t.Fatal(err)
	}
	navKey(a, "g")
	if navKey(a, "d") == nil || !a.busy {
		t.Fatal("gd did not run")
	}
	users := &db.Result{Columns: []string{"id", "name", "email"}, Rows: [][]string{{"7", "bob", "b@x"}},
		Sources: src(1, 1, 1, 2, 1, 3), Tables: navTables, IsSelect: true}
	a.Update(queryDoneMsg{append: true, label: target[0].label, query: target[0].sql,
		results: []stmtResult{{sql: target[0].sql, res: users}}})
	if a.busy {
		t.Fatal("still busy")
	}
	if len(a.tabs) != 3 || a.curTab != 2 || a.res != a.tabs[2].res {
		t.Fatalf("tabs=%d cur=%d", len(a.tabs), a.curTab)
	}
	if a.tabs[2].label != "→ users.id=7" || a.tabs[2].sql != usersByID7 {
		t.Fatalf("tab: %q %q", a.tabs[2].label, a.tabs[2].sql)
	}
	if a.tabs[0].result != orders || a.tabs[1].label != "select 2" {
		t.Fatal("previous tabs changed")
	}
	if a.ed.Value() != "select * from orders; select 2" || len(a.hist.Entries) != 1 {
		t.Fatalf("editor %q / history %d touched", a.ed.Value(), len(a.hist.Entries))
	}
	if a.zone != ZoneResults || !a.focused || a.statusErr {
		t.Fatalf("zone %v focused %v status %q", a.zone, a.focused, a.status)
	}
	if !strings.Contains(a.View(), "3:→ users.id=7") {
		t.Fatal("tab bar does not show the hop")
	}
	if u := store.Score("postgres/public", "users"); u < 0.99 || u > 1.01 ||
		store.Score("postgres/public", "orders") > ordersScore+0.01 {
		t.Fatal("usage: the hop counts once, for its table")
	}

	// the new tab works like any other: editable, and gr chains from it
	if a.res.CanEdit == nil || a.res.CanEdit(1) != nil {
		t.Fatal("appended tab is not editable")
	}
	wantNav(t, a, navRef,
		`SELECT * FROM "public"."orders" WHERE "user_id" = '7' LIMIT 100`,
		`SELECT * FROM "public"."invoices" WHERE "buyer_id" = '7' LIMIT 100`,
		`SELECT * FROM "logs"."audit" WHERE "user_id" = '7' LIMIT 100`)

	// a failing hop: status error, tabs kept
	a.Update(queryDoneMsg{append: true, label: "x",
		results: []stmtResult{{sql: "select", err: errors.New("permission denied")}}})
	if len(a.tabs) != 3 || a.curTab != 2 || !a.statusErr || a.status != "permission denied" {
		t.Fatalf("failed hop: tabs=%d status %q", len(a.tabs), a.status)
	}

	// H goes back
	press(a, "H")
	if a.curTab != 1 {
		t.Fatalf("H: cur=%d", a.curTab)
	}

	// a normal run replaces every tab
	multiRun(a, okStmt("select 3", []string{"n"}, []string{"3"}))
	if len(a.tabs) != 1 || a.tabs[0].label != "select 3" || len(a.hist.Entries) != 2 {
		t.Fatalf("normal run: tabs=%d hist=%d", len(a.tabs), len(a.hist.Entries))
	}
}
