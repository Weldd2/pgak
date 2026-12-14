package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/ui/editor"
	"github.com/Weldd2/pgak/internal/usage"
)

// browserSchema has a primary key, NOT NULL columns, a foreign key inside
// the schema, one to another schema and one from another schema.
func browserSchema() *db.SchemaInfo {
	return &db.SchemaInfo{
		Schema: "public",
		Tables: []string{"audit", "orders", "products", "users"},
		Cols: map[string][]db.Column{
			"audit": {{Name: "id", Type: "bigint", NotNull: true, PK: true}},
			"orders": {
				{Name: "id", Type: "integer", NotNull: true, PK: true},
				{Name: "user_id", Type: "integer", NotNull: true},
				{Name: "sku", Type: "text"},
			},
			"products": {{Name: "id", Type: "integer", NotNull: true, PK: true}},
			"users": {
				{Name: "id", Type: "integer", NotNull: true, PK: true},
				{Name: "email", Type: "character varying(200)", NotNull: true},
				{Name: "name", Type: "text"},
			},
		},
		FKs: []db.ForeignKey{
			{Schema: "public", Table: "orders", Columns: []string{"user_id"},
				RefSchema: "public", RefTable: "users", RefColumns: []string{"id"}},
			{Schema: "public", Table: "orders", Columns: []string{"sku"},
				RefSchema: "catalog", RefTable: "items", RefColumns: []string{"sku"}},
			{Schema: "billing", Table: "invoices", Columns: []string{"user_id"},
				RefSchema: "public", RefTable: "users", RefColumns: []string{"id"}},
		},
	}
}

// navigatorApp is connected (never dialed: the returned commands are not run) to
// "local", database appdb, schema public with its cache loaded; a second
// saved connection "prod" exists.
func navigatorApp(t *testing.T) (*App, *usage.Store) {
	t.Helper()
	a := newTestApp()
	a.cfg.Connections = append(a.cfg.Connections, config.Connection{
		Name: "prod", Host: "db.example.com", Port: 6432, User: "app", Database: "shop",
		SSLMode: "require", ReadOnly: true, Confirm: true, Color: "red",
	})
	a.client = &db.Client{}
	a.connName = "local"
	a.database = "appdb"
	a.databases = []string{"appdb", "other"}
	a.schemas = []string{"billing", "public"}
	a.schema = "public"
	a.schemaInfo = browserSchema()
	store := usage.New()
	a.SetUsage(store)
	return a, store
}

// navNames lists the visible entries of the current level.
func navNames(a *App) string {
	var out []string
	for _, e := range a.navVisible() {
		out = append(out, e.name)
	}
	return strings.Join(out, ",")
}

func navAt(t *testing.T, a *App, level navLevel, sel string) {
	t.Helper()
	if a.nav == nil {
		t.Fatal("the navigator is closed")
	}
	if a.nav.level != level {
		t.Fatalf("level %d, want %d", a.nav.level, level)
	}
	if got, _ := a.navHighlighted(); got != sel {
		t.Fatalf("cursor on %q, want %q", got, sel)
	}
}

func navKeyCmd(a *App, k string) tea.Cmd {
	_, cmd := a.Update(keyOf(k))
	return cmd
}

// space opens the navigator on the tables of the current schema wherever
// nothing is pending.
func TestSpaceOpensNavigator(t *testing.T) {
	setups := map[string]func(*App){
		"window": func(a *App) {},
		"header": func(a *App) { press(a, "g") },
		"editor": func(a *App) { a.ed.SetValue("abc"); press(a, "enter") },
		"results": func(a *App) {
			a.res.SetData([]string{"id"}, [][]string{{"1"}})
			a.zone, a.focused = ZoneResults, true
		},
	}
	for name, setup := range setups {
		a, store := navigatorApp(t)
		store.TogglePin(a.usageKey(), "users")
		setup(a)
		press(a, "space")
		if a.nav == nil {
			t.Fatalf("%s: the navigator did not open", name)
		}
		navAt(t, a, lvlTable, "users")
		if a.nav.action != "select" || a.busy {
			t.Fatalf("%s: action %q busy=%v", name, a.nav.action, a.busy)
		}
	}
	// the editor text and cursor are left alone
	a, _ := navigatorApp(t)
	a.ed.SetValue("abc")
	press(a, "enter", "space")
	if a.ed.Value() != "abc" || a.ed.Offset() != 0 {
		t.Fatalf("editor touched: %q %d", a.ed.Value(), a.ed.Offset())
	}
}

// Wherever space is part of a command or text, it keeps its meaning.
func TestSpaceKeepsItsMeaning(t *testing.T) {
	cases := []struct {
		name, value string
		keys        []string
		check       func(a *App) bool
	}{
		{"insert", "ab", []string{"i", "space"}, func(a *App) bool { return a.ed.Value() == " ab" }},
		{"d<space>", "abc", []string{"d", "space"}, func(a *App) bool { return a.ed.Value() == "bc" }},
		{"f<space>", "ab cd", []string{"f", "space"}, func(a *App) bool { return a.ed.Offset() == 2 }},
		{"r<space>", "abc", []string{"r", "space"}, func(a *App) bool { return a.ed.Value() == " bc" }},
		{"3<space>", "abcdef", []string{"3", "space"}, func(a *App) bool { return a.ed.Offset() == 3 }},
		{`"a<space>`, "abcdef", []string{`"`, "a", "space"}, func(a *App) bool { return a.ed.Offset() == 1 }},
		{"visual", "abcdef", []string{"v", "space"}, func(a *App) bool {
			return a.ed.Mode() == editor.Visual && a.ed.Offset() == 1
		}},
		{"editor search", "a b", []string{"/", "space"}, func(a *App) bool {
			return strings.HasPrefix(a.ed.PendingKeys(), "/ ")
		}},
	}
	for _, c := range cases {
		a, _ := navigatorApp(t)
		a.ed.SetValue(c.value)
		press(a, "enter")
		press(a, c.keys...)
		if a.nav != nil || !c.check(a) {
			t.Fatalf("%s: nav=%v value=%q offset=%d", c.name, a.nav != nil, a.ed.Value(), a.ed.Offset())
		}
	}

	// the results search prompt
	a, _ := navigatorApp(t)
	a.res.SetData([]string{"id"}, [][]string{{"1"}})
	a.zone, a.focused = ZoneResults, true
	press(a, "/", "space")
	if a.nav != nil || a.res.PendingKeys() != "/ ▌" {
		t.Fatalf("results search: nav=%v pending=%q", a.nav != nil, a.res.PendingKeys())
	}

	// another modal: space types in its search
	a, _ = navigatorApp(t)
	press(a, "ctrl+p", "/", "space")
	if a.nav != nil || a.modal == nil || a.modal.query != " " {
		t.Fatalf("modal: nav=%v", a.nav != nil)
	}

	// busy: keys wait
	a, _ = navigatorApp(t)
	a.begin()
	press(a, "space")
	if a.nav != nil {
		t.Fatal("navigator opened while busy")
	}
}

// Pinned tables come first, then the used ones, then the rest in
// alphabetical order; ★ marks the pinned ones.
func TestNavigatorTableOrder(t *testing.T) {
	a, store := navigatorApp(t)
	k := a.usageKey()
	store.Hit(k, "users", time.Now())
	store.Hit(k, "orders", time.Now())
	store.Hit(k, "orders", time.Now())
	store.TogglePin(k, "products")
	press(a, "space")
	if got := navNames(a); got != "products,orders,users,audit" {
		t.Fatalf("order: %s", got)
	}
	if e := a.navVisible()[0]; e.mark != "★" || entryText(e) != "★ products" {
		t.Fatalf("pinned entry %+v", e)
	}
	if e := a.navVisible()[1]; entryText(e) != "  orders" {
		t.Fatalf("entry %q", entryText(e))
	}
	navAt(t, a, lvlTable, "products")
	press(a, "j", "j")
	navAt(t, a, lvlTable, "users")
	press(a, "k")
	navAt(t, a, lvlTable, "orders")
	press(a, "G")
	navAt(t, a, lvlTable, "audit")
	press(a, "j") // clamped
	navAt(t, a, lvlTable, "audit")
	press(a, "g")
	navAt(t, a, lvlTable, "products")
	press(a, "k") // clamped
	navAt(t, a, lvlTable, "products")
}

// h goes up one level, the cursor on the entry we came from; l goes back
// down into the current entries without running anything.
func TestNavigatorUpAndDown(t *testing.T) {
	a, _ := navigatorApp(t)
	press(a, "space", "j")
	press(a, "h")
	navAt(t, a, lvlSchema, "public")
	press(a, "h")
	navAt(t, a, lvlDB, "appdb")
	press(a, "h")
	navAt(t, a, lvlConn, "local")
	press(a, "h") // the top
	navAt(t, a, lvlConn, "local")

	for _, want := range []struct {
		level navLevel
		sel   string
	}{{lvlDB, "appdb"}, {lvlSchema, "public"}, {lvlTable, "audit"}} {
		if cmd := navKeyCmd(a, "l"); cmd != nil || a.busy {
			t.Fatalf("l into the current entry ran something (busy=%v)", a.busy)
		}
		navAt(t, a, want.level, want.sel)
	}
	if a.connName != "local" || a.database != "appdb" || a.schema != "public" {
		t.Fatal("the app moved")
	}
	// arrows and ↵ too
	press(a, "left", "left")
	navAt(t, a, lvlDB, "appdb")
	press(a, "right")
	navAt(t, a, lvlSchema, "public")
	press(a, "enter")
	navAt(t, a, lvlTable, "audit")
}

// l on another schema switches to it and lands on its tables; its
// description is loaded meanwhile.
func TestNavigatorSwitchSchema(t *testing.T) {
	a, _ := navigatorApp(t)
	press(a, "space", "h")
	navAt(t, a, lvlSchema, "public")
	cmd := navKeyCmd(a, "k") // billing: its preview needs a load
	if cmd == nil || !a.nav.loading["billing"] {
		t.Fatal("expected a lazy load of billing")
	}
	if cmd = navKeyCmd(a, "l"); cmd == nil {
		t.Fatal("expected the schema reload")
	}
	if a.schema != "billing" || a.schemaInfoReady() || a.busy {
		t.Fatalf("schema=%q ready=%v busy=%v", a.schema, a.schemaInfoReady(), a.busy)
	}
	if !strings.Contains(a.ed.View(), "billing") {
		t.Fatal("banner not updated")
	}
	navAt(t, a, lvlTable, "")
	if !strings.Contains(a.View(), "chargement…") {
		t.Fatal("the tables are loading")
	}
	billing := &db.SchemaInfo{Schema: "billing", Tables: []string{"invoices"},
		Cols: map[string][]db.Column{"invoices": {{Name: "id", Type: "integer"}}}}
	a.Update(completionsMsg{info: billing})
	navAt(t, a, lvlTable, "invoices")

	// a schema already loaded for the preview is used right away
	a, _ = navigatorApp(t)
	press(a, "space", "h", "k")
	a.Update(navSchemaMsg{nav: a.nav, gen: a.nav.gen, client: a.client, schema: "billing", info: billing})
	navKeyCmd(a, "l")
	navAt(t, a, lvlTable, "invoices")
	if !a.schemaInfoReady() || a.schemaInfo != billing {
		t.Fatal("the loaded description should become the cache")
	}
}

// The preview of another schema is loaded lazily, without making the app
// busy; a stale answer is ignored.
func TestNavigatorLazySchemaPreview(t *testing.T) {
	a, _ := navigatorApp(t)
	press(a, "space", "h")
	cmd := navKeyCmd(a, "k")
	if cmd == nil || a.busy {
		t.Fatalf("cmd=%v busy=%v", cmd != nil, a.busy)
	}
	if !strings.Contains(a.View(), "chargement…") {
		t.Fatalf("no loading line:\n%s", a.View())
	}
	if navKeyCmd(a, "j") != nil || navKeyCmd(a, "k") != nil {
		t.Fatal("the load is already running")
	}
	billing := &db.SchemaInfo{Schema: "billing", Tables: []string{"invoices", "payments"}}

	// stale: an older generation, another client, another navigator
	for _, msg := range []navSchemaMsg{
		{nav: a.nav, gen: a.nav.gen - 1, client: a.client, schema: "billing", info: billing},
		{nav: a.nav, gen: a.nav.gen, client: &db.Client{}, schema: "billing", info: billing},
		{nav: &Navigator{}, gen: a.nav.gen, client: a.client, schema: "billing", info: billing},
	} {
		a.Update(msg)
		if a.nav.cache["billing"] != nil {
			t.Fatalf("stale answer used: %+v", msg)
		}
	}
	a.Update(navSchemaMsg{nav: a.nav, gen: a.nav.gen, client: a.client, schema: "billing", info: billing})
	v := a.View()
	if strings.Contains(v, "chargement…") || !strings.Contains(v, "Tables (2)") || !strings.Contains(v, "payments") {
		t.Fatalf("preview not filled:\n%s", v)
	}
	navAt(t, a, lvlSchema, "billing")

	// a failed load says so
	a, _ = navigatorApp(t)
	press(a, "space", "h", "k")
	a.Update(navSchemaMsg{nav: a.nav, gen: a.nav.gen, client: a.client, schema: "billing", err: errors.New("denied")})
	if !strings.Contains(a.View(), "erreur : denied") {
		t.Fatalf("no error:\n%s", a.View())
	}
	if navKeyCmd(a, "j") != nil || navKeyCmd(a, "k") != nil {
		t.Fatal("a failed schema is not reloaded on every move")
	}
}

// Without the cache of the current schema, the table level loads it; the
// answer also feeds the app cache (completion).
func TestNavigatorLoadsCurrentSchema(t *testing.T) {
	a, _ := navigatorApp(t)
	a.schemaInfo = nil
	cmd := navKeyCmd(a, "space")
	if cmd == nil || a.busy {
		t.Fatal("expected a non-busy load of the current schema")
	}
	navAt(t, a, lvlTable, "")
	a.Update(navSchemaMsg{nav: a.nav, gen: a.nav.gen, client: a.client, schema: "public", info: browserSchema()})
	if !a.schemaInfoReady() || len(a.compFlat) == 0 {
		t.Fatal("the app cache was not filled")
	}
	navAt(t, a, lvlTable, "audit")
}

// l on another database or connection connects; the navigator stays open,
// then descends on success or stays put with the error on failure.
func TestNavigatorConnect(t *testing.T) {
	// another database
	a, _ := navigatorApp(t)
	press(a, "space", "h", "h", "j")
	navAt(t, a, lvlDB, "other")
	if !strings.Contains(a.View(), "pas ouverte") {
		t.Fatal("no hint for a database that is not open")
	}
	cmd := navKeyCmd(a, "l")
	if cmd == nil || !a.busy || a.nav == nil {
		t.Fatal("expected a connection, the navigator open")
	}
	if !strings.Contains(a.View(), "connexion…") {
		t.Fatalf("no connecting state:\n%s", a.View())
	}
	press(a, "h", "q") // keys wait meanwhile
	navAt(t, a, lvlDB, "other")
	client := &db.Client{Database: "other"}
	cmd = func() tea.Cmd {
		_, c := a.Update(connectedMsg{client: client, connName: "local",
			databases: []string{"appdb", "other"}, schemas: []string{"public", "sales"}})
		return c
	}()
	if cmd == nil || a.client != client || a.database != "other" || a.busy {
		t.Fatalf("not switched: db=%q busy=%v", a.database, a.busy)
	}
	navAt(t, a, lvlSchema, "public")

	// failure: same level, cursor on the entry, error in the status bar
	a, _ = navigatorApp(t)
	press(a, "space", "h", "h", "j")
	navKeyCmd(a, "l")
	a.Update(connectedMsg{connName: "local", err: errors.New("no such database")})
	navAt(t, a, lvlDB, "other")
	if a.busy || !a.statusErr || a.database != "appdb" || !strings.Contains(a.View(), "no such database") {
		t.Fatalf("status %q busy=%v", a.status, a.busy)
	}

	// another connection: lands on its databases, on the connected one
	a, _ = navigatorApp(t)
	press(a, "space", "h", "h", "h")
	navAt(t, a, lvlConn, "local")
	press(a, "j")
	navAt(t, a, lvlConn, "prod")
	if cmd := navKeyCmd(a, "l"); cmd == nil || !a.busy {
		t.Fatal("expected a connection")
	}
	a.Update(connectedMsg{client: &db.Client{Database: "shop"}, connName: "prod",
		databases: []string{"postgres", "shop"}, schemas: []string{"public"}})
	navAt(t, a, lvlDB, "shop")
	if a.connName != "prod" {
		t.Fatal("not connected to prod")
	}

	// esc cancels the connection: the navigator stays on the entry
	a, _ = navigatorApp(t)
	press(a, "space", "h", "h", "h", "j")
	navKeyCmd(a, "l")
	press(a, "esc")
	if !a.canceling || a.nav == nil {
		t.Fatal("esc should cancel the connection, not close the navigator")
	}
	a.Update(connectedMsg{connName: "prod", err: errors.New("context canceled")})
	navAt(t, a, lvlConn, "prod")
	if a.connName != "local" {
		t.Fatal("the current connection changed")
	}
}

// Without a connection the navigator opens on the connections, whatever
// was asked.
func TestNavigatorWithoutConnection(t *testing.T) {
	a := newTestApp()
	press(a, "space")
	navAt(t, a, lvlConn, "local")
	press(a, "h")
	navAt(t, a, lvlConn, "local")
	if cmd := navKeyCmd(a, "l"); cmd == nil || !a.busy {
		t.Fatal("l on a connection should connect")
	}
}

func TestNavigatorFilter(t *testing.T) {
	a, _ := navigatorApp(t)
	press(a, "space", "/", "u", "s", "e")
	if !a.nav.filtering || navNames(a) != "users" {
		t.Fatalf("filter: %q", navNames(a))
	}
	if !strings.Contains(a.View(), "INSERT") {
		t.Fatal("typing the filter is insert mode")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if navNames(a) != "products,users" {
		t.Fatalf("backspace: %q", navNames(a))
	}
	press(a, "e", "enter") // keep the filter, back to the list
	if a.nav.filtering || a.nav.filter != "use" || navNames(a) != "users" {
		t.Fatalf("enter: filtering=%v %q", a.nav.filtering, navNames(a))
	}
	press(a, "j") // keys act on the list again
	navAt(t, a, lvlTable, "users")
	press(a, "h") // another level drops the filter
	if a.nav.filter != "" || navNames(a) != "billing,public" {
		t.Fatalf("after h: %q", navNames(a))
	}
	press(a, "/", "x", "y", "z")
	if navNames(a) != "" || !strings.Contains(a.View(), "(aucun résultat)") {
		t.Fatal("no match")
	}
	press(a, "esc") // clears the filter, stays open
	if a.nav == nil || a.nav.filter != "" || a.nav.filtering {
		t.Fatal("esc should only clear the filter")
	}
	navAt(t, a, lvlSchema, "public")
	press(a, "/", "esc", "esc")
	if a.nav != nil {
		t.Fatal("esc closes the navigator once the filter is left")
	}
	a, _ = navigatorApp(t)
	press(a, "space", "q")
	if a.nav != nil {
		t.Fatal("q closes the navigator")
	}
}

// Each key runs its action on the highlighted table; l / ↵ run the default
// action. select and count name the table (the run records the use),
// columns and indexes are recorded by the navigator.
func TestNavigatorTableActions(t *testing.T) {
	q := `"public"."orders"`
	cases := []struct {
		open, key, sql string
		hit            bool
	}{
		{"select", "l", "SELECT *\nFROM " + q + "\nLIMIT 100", false},
		{"select", "enter", "SELECT *\nFROM " + q + "\nLIMIT 100", false},
		{"count", "l", "SELECT count(*) FROM " + q, false},
		{"select", "c", db.ColumnsQuery("public", "orders"), true},
		{"select", "n", "SELECT count(*) FROM " + q, false},
		{"select", "x", db.IndexesQuery("public", "orders"), true},
		{"indexes", "enter", db.IndexesQuery("public", "orders"), true},
	}
	for _, c := range cases {
		a, store := navigatorApp(t)
		a.openNavigator(lvlTable, c.open)
		press(a, "j") // audit, orders, …
		if cmd := navKeyCmd(a, c.key); cmd == nil {
			t.Fatalf("%s/%s: nothing run", c.open, c.key)
		}
		if a.nav != nil {
			t.Fatalf("%s/%s: the navigator must close", c.open, c.key)
		}
		if a.ed.Value() != c.sql {
			t.Fatalf("%s/%s: sql\n%s", c.open, c.key, a.ed.Value())
		}
		if hit := store.Score(a.usageKey(), "orders") > 0; hit != c.hit {
			t.Fatalf("%s/%s: hit=%v", c.open, c.key, hit)
		}
	}
}

// y copies the qualified name and closes; m pins, the navigator stays and
// the cursor follows the table.
func TestNavigatorCopyAndPin(t *testing.T) {
	a, store := navigatorApp(t)
	press(a, "space", "G", "y")
	if a.nav != nil {
		t.Fatal("y closes the navigator")
	}
	if got, _ := editor.ReadClipboard(); got != `"public"."users"` {
		t.Fatalf("clipboard %q", got)
	}
	if store.Score(a.usageKey(), "users") == 0 {
		t.Fatal("the copy counts as a use")
	}

	a, store = navigatorApp(t)
	press(a, "space", "/", "u", "s", "enter") // products, users
	if navNames(a) != "products,users" {
		t.Fatalf("filtered: %s", navNames(a))
	}
	press(a, "j", "m")
	if a.nav == nil || !store.Pinned(a.usageKey(), "users") {
		t.Fatal("pinned, the navigator open")
	}
	if navNames(a) != "users,products" || a.nav.filter != "us" {
		t.Fatalf("order after pin: %s", navNames(a))
	}
	navAt(t, a, lvlTable, "users")
	if !strings.Contains(a.status, "épingle ajoutée : users") {
		t.Fatalf("status %q", a.status)
	}
	press(a, "m")
	navAt(t, a, lvlTable, "users")
	if a.nav.cursor != 1 || store.Pinned(a.usageKey(), "users") || store.Score(a.usageKey(), "users") != 0 {
		t.Fatal("unpin: cursor or use wrong")
	}
}

// e / n open the connection form over the navigator, which is back when it
// closes; x deletes.
func TestNavigatorConnectionKeys(t *testing.T) {
	a, _ := navigatorApp(t)
	press(a, "space", "h", "h", "h", "j", "e")
	if a.form == nil || a.form.OldName != "prod" || a.nav == nil {
		t.Fatal("e should edit prod over the navigator")
	}
	if !strings.Contains(a.View(), "Édition : prod") {
		t.Fatal("the form is drawn over the navigator")
	}
	press(a, "esc")
	if a.form != nil {
		t.Fatal("esc should close the form")
	}
	navAt(t, a, lvlConn, "prod")

	press(a, "n")
	if a.form == nil || a.form.OldName != "" {
		t.Fatal("n should open an empty form")
	}
	press(a, "esc")
	navAt(t, a, lvlConn, "prod")

	press(a, "x")
	if _, ok := a.cfg.Get("prod"); ok {
		t.Fatal("x should delete prod")
	}
	if a.nav == nil || navNames(a) != "local" || !strings.Contains(a.status, "prod") {
		t.Fatalf("after delete: %q status %q", navNames(a), a.status)
	}
	navAt(t, a, lvlConn, "local")
}

// A connection saved from the navigator brings it back on that connection;
// the first one is opened and the navigator descends into it.
func TestNavigatorSaveConnection(t *testing.T) {
	a := newTestApp()
	a.connTest = func(config.Connection, string) error { return nil }
	a.Init()
	press(a, "n")
	fillNewConn(a, "staging")
	_, cmd := a.Update(keyOf("ctrl+s"))
	_, next := a.Update(cmd())
	if a.form != nil || next == nil || !a.busy {
		t.Fatal("saved, then opened")
	}
	navAt(t, a, lvlConn, "staging")
	a.Update(connectedMsg{client: &db.Client{Database: "postgres"}, connName: "staging",
		databases: []string{"postgres"}, schemas: []string{"public"}})
	navAt(t, a, lvlDB, "postgres")
}

// ctrl+t table actions open the navigator on the tables with that action on
// l / ↵; "edit connections" opens it on the connections. The header opens
// it on its item.
func TestNavigatorEntryPoints(t *testing.T) {
	a, _ := navigatorApp(t)
	press(a, "ctrl+t", "j", "j", "enter") // "Compter les lignes d'une table"
	navAt(t, a, lvlTable, "audit")
	if a.nav.action != "count" || !strings.Contains(a.View(), "Tables · ↵ compter") {
		t.Fatalf("action %q:\n%s", a.nav.action, a.View())
	}
	press(a, "enter")
	if a.ed.Value() != `SELECT count(*) FROM "public"."audit"` {
		t.Fatalf("sql %q", a.ed.Value())
	}

	a, _ = navigatorApp(t)
	a.handleQuickAction("connections")
	navAt(t, a, lvlConn, "local")

	for i, want := range []struct {
		level navLevel
		sel   string
	}{{lvlConn, "local"}, {lvlDB, "appdb"}, {lvlSchema, "public"}} {
		a, _ = navigatorApp(t)
		press(a, "g")
		a.headerSel = i
		press(a, "i")
		navAt(t, a, want.level, want.sel)
	}
	// without a connection, the header goes to the connections
	a = newTestApp()
	press(a, "g", "l", "l", "enter")
	navAt(t, a, lvlConn, "local")
}

func TestTablePreview(t *testing.T) {
	info := browserSchema()
	got := tablePreview(info, "orders")
	want := strings.Join([]string{
		"Colonnes (3)",
		"id       integer  PK NOT NULL",
		"user_id  integer  NOT NULL → users.id",
		"sku      text     → catalog.items.sku",
	}, "\n")
	if got != want {
		t.Fatalf("orders preview:\n%s\nwant:\n%s", got, want)
	}
	got = tablePreview(info, "users")
	want = strings.Join([]string{
		"Colonnes (3)",
		"id     integer                 PK NOT NULL",
		"email  character varying(200)  NOT NULL",
		"name   text",
		"",
		"Référencée par",
		"  orders.user_id",
		"  billing.invoices.user_id",
	}, "\n")
	if got != want {
		t.Fatalf("users preview:\n%s\nwant:\n%s", got, want)
	}
	if got := tablePreview(nil, "orders"); got != "schéma pas encore chargé" {
		t.Fatalf("no cache: %q", got)
	}
}

// The preview pane of each level.
func TestNavigatorPreviews(t *testing.T) {
	a, store := navigatorApp(t)
	store.TogglePin(usage.Key("appdb", "public"), "users")
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 35})
	press(a, "space")
	if p := a.navPreview(lvlTable, "orders"); p != tablePreview(a.schemaInfo, "orders") {
		t.Fatalf("table preview %q", p)
	}
	if v := a.View(); !strings.Contains(v, "│ Colonnes (3)") || !strings.Contains(v, "Référencée par") {
		t.Fatalf("table preview missing:\n%s", v)
	}
	if p := a.navPreview(lvlSchema, "public"); p != "Tables (4)\n★ users\n  audit\n  orders\n  products" {
		t.Fatalf("schema preview %q", p)
	}
	if p := a.navPreview(lvlDB, "appdb"); p != "Schémas (2)\n  billing\n● public" {
		t.Fatalf("database preview %q", p)
	}
	if p := a.navPreview(lvlDB, "other"); p != "pas ouverte : l s'y connecte et liste ses schémas" {
		t.Fatalf("other database preview %q", p)
	}
	want := strings.Join([]string{
		"serveur        db.example.com:6432",
		"utilisateur    app",
		"base           shop",
		"sslmode        require",
		"lecture seule  oui",
		"confirmation   oui",
		"couleur        red",
	}, "\n")
	if p := a.navPreview(lvlConn, "prod"); p != want {
		t.Fatalf("connection preview:\n%s\nwant:\n%s", p, want)
	}
	if p := a.navPreview(lvlConn, "local"); !strings.HasSuffix(p, "\n\nBases (2)\n● appdb\n  other") ||
		!strings.Contains(p, "localhost:5432") || !strings.Contains(p, "base           —") {
		t.Fatalf("current connection preview:\n%s", p)
	}
}

// The navigator fits the terminal: the parent pane goes first, then the
// preview; the status bar stays below it.
func TestNavigatorView(t *testing.T) {
	cases := []struct {
		w, h            int
		parent, preview bool
	}{
		{120, 35, true, true},
		{100, 30, true, true},
		{80, 24, false, true},
		{60, 20, false, true},
		{40, 12, false, false},
	}
	for _, c := range cases {
		a, _ := navigatorApp(t)
		a.Update(tea.WindowSizeMsg{Width: c.w, Height: c.h})
		press(a, "space", "j")
		v := a.View()
		lines := strings.Split(v, "\n")
		if len(lines) != c.h {
			t.Fatalf("%dx%d: %d lines:\n%s", c.w, c.h, len(lines), v)
		}
		for _, l := range lines {
			if w := lipgloss.Width(l); w > c.w {
				t.Fatalf("%dx%d: line of %d cells: %q", c.w, c.h, w, l)
			}
		}
		if !strings.Contains(lines[len(lines)-1], "NORMAL") {
			t.Fatalf("%dx%d: no status bar: %q", c.w, c.h, lines[len(lines)-1])
		}
		if !strings.Contains(v, "local / appdb / public") || !strings.Contains(v, "orders") {
			t.Fatalf("%dx%d: title or list missing:\n%s", c.w, c.h, v)
		}
		// the parent pane highlights public among the schemas
		if got := strings.Contains(v, "billing"); got != c.parent {
			t.Fatalf("%dx%d: parent pane shown=%v:\n%s", c.w, c.h, got, v)
		}
		if got := strings.Contains(v, "Colonnes (3)"); got != c.preview {
			t.Fatalf("%dx%d: preview shown=%v:\n%s", c.w, c.h, got, v)
		}
		if c.w >= 100 && (!strings.Contains(v, "y copier le nom") || !strings.Contains(v, "m épingler")) {
			t.Fatalf("%dx%d: y / m hints missing:\n%s", c.w, c.h, v)
		}
	}

	// a long list scrolls to keep the cursor visible
	a, _ := navigatorApp(t)
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	for i := 0; i < 30; i++ {
		name := "t" + string(rune('a'+i/10)) + string(rune('0'+i%10))
		a.schemaInfo.Tables = append(a.schemaInfo.Tables, name)
	}
	press(a, "space", "G")
	if v := a.View(); !strings.Contains(v, "tc9") || strings.Contains(v, " audit") {
		t.Fatalf("not scrolled:\n%s", v)
	}
	press(a, "g")
	if v := a.View(); !strings.Contains(v, "audit") {
		t.Fatalf("not scrolled back:\n%s", v)
	}
}

// m on the schema level pins a schema: pinned schemas come first with ★,
// the cursor follows, and the pin is kept apart from the table pins.
func TestNavigatorPinSchema(t *testing.T) {
	a, store := navigatorApp(t)
	press(a, "space", "h") // schemas: billing, public (current)
	navAt(t, a, lvlSchema, "public")
	press(a, "m")
	navAt(t, a, lvlSchema, "public")
	if navNames(a) != "public,billing" || !store.Pinned(a.schemaPinKey(), "public") {
		t.Fatalf("after pin: %s", navNames(a))
	}
	if store.Pinned(a.usageKey(), "public") {
		t.Fatal("a schema pin must not land in the table keys")
	}
	if !strings.Contains(a.status, "épingle ajoutée : public") {
		t.Fatalf("status %q", a.status)
	}
	es := a.navVisible()
	if es[0].mark != "●★" || es[1].mark != "  " {
		t.Fatalf("marks %q %q", es[0].mark, es[1].mark)
	}
	if !strings.Contains(a.View(), "m épingler") {
		t.Fatal("the footer advertises m")
	}
	press(a, "j", "m", "m") // pin then unpin billing: back to its place
	navAt(t, a, lvlSchema, "billing")
	if navNames(a) != "public,billing" || store.Pinned(a.schemaPinKey(), "billing") {
		t.Fatalf("after unpin: %s", navNames(a))
	}
	press(a, "k", "m") // nothing pinned any more: one-cell markers again
	if es := a.navVisible(); navNames(a) != "billing,public" || es[1].mark != "●" || es[0].mark != "" {
		t.Fatalf("unpinned: %s %q %q", navNames(a), es[0].mark, es[1].mark)
	}
}

// With a pinned schema, arriving on the schema level lands on it rather than
// on the default "public"; a schema chosen by the user keeps the cursor.
func TestNavigatorLandsOnPinnedSchema(t *testing.T) {
	a, store := navigatorApp(t)
	press(a, "space", "h")
	navAt(t, a, lvlSchema, "public") // nothing pinned
	press(a, "esc")

	store.TogglePin(a.schemaPinKey(), "billing")
	press(a, "space", "h") // up from the tables of public
	navAt(t, a, lvlSchema, "billing")
	press(a, "h", "l") // down from the database
	navAt(t, a, lvlSchema, "billing")
	press(a, "esc")

	store.TogglePin(a.schemaPinKey(), "public") // public is a favourite too
	press(a, "space", "h")
	navAt(t, a, lvlSchema, "public")
	press(a, "esc")
	store.TogglePin(a.schemaPinKey(), "public")

	a.schema, a.schemas = "sales", []string{"billing", "public", "sales"}
	a.schemaInfo.Schema = "sales"
	press(a, "space", "h") // a schema the user chose: stay on it
	navAt(t, a, lvlSchema, "sales")
}
