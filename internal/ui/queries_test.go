package ui

import (
	"fmt"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Weldd2/pgak/internal/config"
)

// queriesApp is a connected app ("local") with a second connection and
// three saved queries: one global, one bound to local, one to prod.
func queriesApp() *App {
	a := connectedApp()
	a.cfg.Connections = append(a.cfg.Connections, config.Connection{Name: "prod", Host: "db", User: "app"})
	a.cfg.Queries = []config.SavedQuery{
		{Name: "user-flags", Description: "feature flags d'un utilisateur par centre",
			Params: []string{"user_id", "center_id", "lim=10"},
			SQL:    "SELECT *\nFROM flags\nWHERE user_id = :user_id AND center_id IN (:center_id)\nLIMIT :lim;"},
		{Name: "now", Connections: []string{"local"}, SQL: "select now()"},
		{Name: "prod-only", Connections: []string{"prod"}, SQL: "select :x"},
	}
	return a
}

func typeKeys(a *App, s string) {
	for _, r := range s {
		if r == ' ' {
			press(a, "space")
		} else {
			press(a, string(r))
		}
	}
}

// A call is replaced by the SQL of its query when the script runs; the
// history keeps what was typed.
func TestExecuteExpandsSavedQueries(t *testing.T) {
	a := queriesApp()
	a.ed.SetValue("select count(*) from (@user-flags(42, (1, 2))) f;\n@now")
	_, cmd := ctrl(a, tea.KeyCtrlE)
	if cmd == nil {
		t.Fatalf("not started: %s", a.status)
	}
	want := "select count(*) from (SELECT *\nFROM flags\nWHERE user_id = 42 AND center_id IN ((1, 2))\nLIMIT 10) f;\nselect now()"
	if a.lastSQL != want {
		t.Fatalf("ran %q", a.lastSQL)
	}
	a.end()
	a.Update(queryDoneMsg{query: "@now", results: []stmtResult{okStmt("select now()", []string{"now"}, []string{"x"})}})
	if len(a.hist.Entries) != 1 || a.hist.Entries[0].Query != "@now" {
		t.Fatalf("history: %+v", a.hist.Entries)
	}

	// a wrong call is reported and nothing runs
	a.ed.SetValue("@user-flags(42)")
	if _, cmd := ctrl(a, tea.KeyCtrlE); cmd != nil || !a.statusErr || !strings.Contains(a.status, "center_id") {
		t.Fatalf("missing argument: cmd=%v status=%q", cmd != nil, a.status)
	}
	// a query of another connection is not a macro here: sent as written
	a.ed.SetValue("select @prod-only(1)")
	if _, cmd := ctrl(a, tea.KeyCtrlE); cmd == nil || a.lastSQL != "select @prod-only(1)" {
		t.Fatalf("other connection: %q (%s)", a.lastSQL, a.status)
	}
	a.end()
}

// The confirmation of destructive statements looks at the expanded SQL.
func TestConfirmLooksAtExpandedSQL(t *testing.T) {
	a := queriesApp()
	a.cfg.Connections[0].Confirm = true
	a.cfg.Queries = append(a.cfg.Queries, config.SavedQuery{Name: "purge", SQL: "delete from :t"})
	a.ed.SetValue("@purge(users)")
	if _, cmd := ctrl(a, tea.KeyCtrlE); cmd != nil || a.confirmSQL != "delete from users" {
		t.Fatalf("not held: %q", a.confirmSQL)
	}
	if _, cmd := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd == nil || a.lastSQL != "delete from users" {
		t.Fatalf("confirmed: %q", a.lastSQL)
	}
}

// "@" completes the queries of the connection with their signature; the
// call is written with the cursor between its parentheses, where a hint
// shows the parameter being typed.
func TestSavedQueryCompletionAndHint(t *testing.T) {
	a := queriesApp()
	press(a, "enter", "i")
	typeKeys(a, "select @")
	view := a.View()
	if !a.ed.CompletionActive() || !strings.Contains(view, "@user-flags(user_id, center_id, lim=10)") || !strings.Contains(view, "@now") {
		t.Fatalf("popup after @:\n%s", view)
	}
	if strings.Contains(view, "@prod-only") {
		t.Fatal("a query of another connection is proposed")
	}
	typeKeys(a, "fla") // matches inside the name
	press(a, "enter")
	if got := a.ed.Value(); got != "select @user-flags()" {
		t.Fatalf("accepted: %q", got)
	}
	typeKeys(a, "42, ")
	if got := a.ed.Value(); got != "select @user-flags(42, )" {
		t.Fatalf("typed inside the parentheses: %q", got)
	}
	h, ok := a.macroHint(a.ed.Value(), a.ed.Offset())
	if !ok || h.Text[h.From:h.To] != "center_id" {
		t.Fatalf("hint: %+v %v", h, ok)
	}
	if !strings.Contains(a.View(), "@user-flags(user_id, ") {
		t.Fatalf("hint not rendered:\n%s", a.View())
	}
	// no popup for an operator or inside a string
	a.ed.SetValue("")
	press(a, "i")
	typeKeys(a, "select a <@")
	if a.ed.CompletionActive() {
		t.Fatal("popup after the <@ operator")
	}
	typeKeys(a, " '@")
	if a.ed.CompletionActive() {
		t.Fatal("popup inside a string")
	}
}

// ctrl+q opens the sidebar with the focus; ↵ writes the call in the editor,
// esc gives the focus back and leaves the panel open, q closes it.
func TestQuerySidebar(t *testing.T) {
	a := queriesApp()
	ctrl(a, tea.KeyCtrlQ)
	if a.side == nil || !a.sideFocus {
		t.Fatal("ctrl+q did not open the sidebar")
	}
	view := a.View()
	for _, want := range []string{"Requêtes enregistrées", "@user-flags(user_id", "@now", "@prod-only(x)", "feature flags", "FROM flags"} {
		if !strings.Contains(view, want) {
			t.Fatalf("%q missing:\n%s", want, view)
		}
	}
	for _, line := range strings.Split(view, "\n") {
		if w := lipglossWidth(line); w > a.width {
			t.Fatalf("line wider than the terminal (%d > %d): %q", w, a.width, line)
		}
	}
	if n := strings.Count(view, "\n") + 1; n != a.height {
		t.Fatalf("%d lines, want %d", n, a.height)
	}

	// the query of another connection comes last and cannot be inserted
	press(a, "G", "enter")
	if !a.statusErr || !strings.Contains(a.status, "prod-only") || a.ed.Value() != "" {
		t.Fatalf("unavailable query: %q / %q", a.status, a.ed.Value())
	}
	press(a, "g", "enter")
	if a.ed.Value() != "@user-flags()" || a.sideFocus || a.side == nil || !a.ed.Typing() || a.zone != ZoneEditor || !a.focused {
		t.Fatalf("insert: %q focus=%v", a.ed.Value(), a.sideFocus)
	}
	typeKeys(a, "1")
	if a.ed.Value() != "@user-flags(1)" {
		t.Fatalf("cursor not between the parentheses: %q", a.ed.Value())
	}
	press(a, "esc")

	ctrl(a, tea.KeyCtrlQ) // open without the focus: takes it
	if !a.sideFocus {
		t.Fatal("ctrl+q should focus the open sidebar")
	}
	press(a, "/")
	typeKeys(a, "now")
	press(a, "enter")
	if e, ok := a.sideCurrent(); !ok || e.macro.Name != "now" || len(a.sideEntries()) != 1 {
		t.Fatalf("filter: %+v", a.sideEntries())
	}
	press(a, "esc") // drops the filter
	if a.side.filter != "" || !a.sideFocus {
		t.Fatal("esc should drop the filter first")
	}
	press(a, "esc")
	if a.side == nil || a.sideFocus {
		t.Fatal("esc should leave the sidebar open, without the focus")
	}
	ctrl(a, tea.KeyCtrlQ)
	press(a, "q")
	if a.side != nil {
		t.Fatal("q should close the sidebar")
	}
	// @ opens it from window mode (esc: the editor gives the focus back)
	press(a, "esc", "@")
	if a.side == nil {
		t.Fatal("@ in window mode")
	}
}

// n saves the statement of the editor as a new query, e edits, x deletes.
func TestQueryFormNewEditDelete(t *testing.T) {
	a := queriesApp()
	a.ed.SetValue("select * from users where id = :id and org = :org")
	ctrl(a, tea.KeyCtrlQ)
	press(a, "n")
	if a.qform == nil || a.qform.sql.Value() != a.ed.Value() {
		t.Fatal("form not opened on the editor statement")
	}
	if v := a.View(); !strings.Contains(v, "Nouvelle requête") || !strings.Contains(v, "(id, org)") {
		t.Fatalf("form view:\n%s", v)
	}
	ctrl(a, tea.KeyCtrlS)
	if a.qform == nil || a.qform.Err == "" {
		t.Fatal("saved without a name")
	}
	press(a, "i")
	typeKeys(a, "user-flags")
	ctrl(a, tea.KeyCtrlS)
	if a.qform == nil || !strings.Contains(a.qform.Err, "existe déjà") {
		t.Fatalf("duplicate name accepted: %v", a.qform)
	}
	// bound to a connection, the same name overrides the global query there
	press(a, "esc", "G", "k", "i")
	typeKeys(a, "nope")
	ctrl(a, tea.KeyCtrlS)
	if a.qform == nil || !strings.Contains(a.qform.Err, "nope") {
		t.Fatal("unknown connection accepted")
	}
	press(a, "esc", "d", "i")
	typeKeys(a, "local")
	ctrl(a, tea.KeyCtrlS)
	if a.qform != nil || len(a.cfg.Queries) != 4 {
		t.Fatalf("not saved: %d queries (%s)", len(a.cfg.Queries), a.status)
	}
	if m, ok := a.resolveMacro("user-flags"); !ok || m.Signature() != "@user-flags(id, org)" {
		t.Fatalf("override: %q", m.Signature())
	}
	if e, ok := a.sideCurrent(); !ok || e.index != 3 {
		t.Fatalf("cursor not on the new query: %+v", e)
	}
	// saved in the config file
	if cfg, err := config.Load(); err != nil || len(cfg.Queries) != 4 || cfg.Queries[3].Connections[0] != "local" {
		t.Fatalf("config file: %+v %v", cfg, err)
	}

	// e: edit the SQL in the embedded vim editor
	press(a, "e")
	if a.qform == nil || a.qform.Index != 3 {
		t.Fatal("e did not open the form")
	}
	press(a, "G", "enter", "A")
	typeKeys(a, " limit 1")
	press(a, "esc", "esc") // insert → normal → back to the fields
	if a.qform == nil || a.qform.inSQL {
		t.Fatal("esc should come back to the fields")
	}
	ctrl(a, tea.KeyCtrlS)
	if a.qform != nil || !strings.HasSuffix(string(a.cfg.Queries[3].SQL), "org = :org limit 1") {
		t.Fatalf("edit: %q (%v)", a.cfg.Queries[3].SQL, a.qform)
	}

	// x asks, y deletes
	press(a, "x", "n")
	if len(a.cfg.Queries) != 4 {
		t.Fatal("deleted without confirmation")
	}
	press(a, "x", "y")
	if len(a.cfg.Queries) != 3 || a.cfg.ResolveQuery("user-flags", "local") != 0 {
		t.Fatalf("delete: %+v", a.cfg.Queries)
	}
}

// Renaming a connection follows in the queries bound to it.
func TestRenameConnectionFollowsQueries(t *testing.T) {
	a := queriesApp()
	a.saveConnection(&FormResult{OldName: "prod", Conn: config.Connection{Name: "production", Host: "db", User: "app"}})
	if got := a.cfg.Queries[2].Connections; len(got) != 1 || got[0] != "production" {
		t.Fatalf("%v", got)
	}
}

func TestQuerySidebarSmallTerminal(t *testing.T) {
	a := queriesApp()
	ctrl(a, tea.KeyCtrlQ)
	for _, size := range [][2]int{{50, 14}, {20, 6}, {200, 60}} {
		a.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		_ = a.View()
		press(a, "n")
		_ = a.View()
		press(a, "esc")
	}
}

// Debug rendering, run with: PGAK_RENDER=1 go test ./internal/ui -run TestPrintQueriesRender -v
func TestPrintQueriesRender(t *testing.T) {
	if os.Getenv("PGAK_RENDER") != "1" {
		t.Skip("PGAK_RENDER != 1")
	}
	a := queriesApp()
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	ctrl(a, tea.KeyCtrlQ)
	fmt.Println(a.View())
	press(a, "enter")
	typeKeys(a, "42, ")
	fmt.Println(a.View())
	press(a, "esc")
	a.ed.SetValue("")
	press(a, "i")
	typeKeys(a, "select @")
	fmt.Println(a.View())
	press(a, "esc", "esc")
	ctrl(a, tea.KeyCtrlQ)
	press(a, "e")
	fmt.Println(a.View())
}

func lipglossWidth(s string) int { return lipgloss.Width(s) }

// A DO block is one dollar-quoted string: its ':name' are still replaced.
func TestSavedQueryDoBlock(t *testing.T) {
	a := queriesApp()
	a.cfg.Queries = append(a.cfg.Queries, config.SavedQuery{Name: "set-owner",
		SQL: "DO $$\nDECLARE\n    v_schema text := ':schemaname';\n    v_owner  text := ':role';\nBEGIN\n    PERFORM 'pg_class'::regclass;\nEND;\n$$"})
	if m, _ := a.resolveMacro("set-owner"); m.Signature() != "@set-owner(schemaname, role)" {
		t.Fatalf("signature: %q", m.Signature())
	}
	a.ed.SetValue("@set-owner(msp13, gr_maiia_medecin_rw)")
	if _, cmd := ctrl(a, tea.KeyCtrlE); cmd == nil {
		t.Fatalf("not started: %s", a.status)
	}
	want := "DO $$\nDECLARE\n    v_schema text := 'msp13';\n    v_owner  text := 'gr_maiia_medecin_rw';\nBEGIN\n    PERFORM 'pg_class'::regclass;\nEND;\n$$"
	if a.lastSQL != want {
		t.Fatalf("ran %q", a.lastSQL)
	}
}
