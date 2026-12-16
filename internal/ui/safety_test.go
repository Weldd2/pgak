package ui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
)

// connectedApp is a test app that believes it is connected to "local".
func connectedApp() *App {
	a := newTestApp()
	a.client = &db.Client{}
	a.connName = "local"
	a.database = "postgres"
	return a
}

func ctrl(a *App, t tea.KeyType) (tea.Model, tea.Cmd) {
	return a.Update(tea.KeyMsg{Type: t})
}

// While an operation runs, keys are ignored; esc cancels it, and a second
// ctrl+c quits.
func TestBusyBlocksKeysAndEscCancels(t *testing.T) {
	a := connectedApp()
	a.ed.SetValue("select pg_sleep(60)")
	_, cmd := ctrl(a, tea.KeyCtrlE)
	if cmd == nil || !a.busy || a.cancel == nil {
		t.Fatalf("query not started: busy=%v", a.busy)
	}
	ctx := a.begin() // observe the context of a running operation
	if _, cmd := ctrl(a, tea.KeyCtrlE); cmd != nil {
		t.Fatal("a second query was started while busy")
	}
	press(a, "j", "k", "q")
	if a.zone != ZoneEditor || a.confirmQuit {
		t.Fatalf("keys handled while busy: zone=%d confirmQuit=%v", a.zone, a.confirmQuit)
	}
	press(a, "esc")
	if !a.canceling || ctx.Err() == nil {
		t.Fatalf("esc did not cancel: canceling=%v err=%v", a.canceling, ctx.Err())
	}
	if _, cmd := ctrl(a, tea.KeyCtrlC); cmd == nil {
		t.Fatal("second ctrl+c should quit")
	}
}

func TestCanceledQueryStatus(t *testing.T) {
	a := connectedApp()
	a.begin()
	a.Update(queryDoneMsg{query: "select 1", tx: db.TxIdle,
		results: []stmtResult{{sql: "select 1", err: context.Canceled}}})
	if a.busy || a.cancel != nil {
		t.Fatal("still busy after the outcome")
	}
	if !a.statusErr || a.status != "requête annulée" {
		t.Fatalf("status=%q", a.status)
	}
}

func TestTruncatedInfoAndTxBadge(t *testing.T) {
	a := connectedApp()
	a.Update(queryDoneMsg{query: "select", tx: db.TxActive, results: []stmtResult{{
		sql: "select", res: &db.Result{Columns: []string{"n"}, Rows: [][]string{{"1"}, {"2"}}, IsSelect: true, Truncated: true},
	}}})
	if !strings.Contains(a.resInfo, "tronqué") {
		t.Fatalf("info=%q", a.resInfo)
	}
	if !strings.Contains(a.View(), "TX") {
		t.Fatal("no transaction badge")
	}
	a.Update(queryDoneMsg{query: "rollback", tx: db.TxIdle, results: []stmtResult{{
		sql: "rollback", res: &db.Result{}}}})
	if strings.Contains(a.statusBar(), "TX") {
		t.Fatal("badge kept after the transaction ended")
	}
}

// ctrl+x runs the statement under the cursor, ctrl+e the visual selection.
func TestRunCurrentStatementAndSelection(t *testing.T) {
	a := connectedApp()
	a.ed.SetValue("select 1;\nselect 2;\nselect 3")
	press(a, "enter", "j") // focus the editor, second line
	var got string
	run := func(k tea.KeyType) {
		t.Helper()
		got = ""
		_, cmd := ctrl(a, k)
		if cmd == nil {
			t.Fatal("nothing started")
		}
		a.end()
	}
	// the statement is captured through the history of the outcome
	check := func(want string) {
		t.Helper()
		if got = a.lastSQL; got != want {
			t.Fatalf("ran %q, want %q", got, want)
		}
	}
	run(tea.KeyCtrlX)
	check("select 2")
	run(tea.KeyCtrlE)
	check("select 1;\nselect 2;\nselect 3")
	press(a, "V", "j")
	run(tea.KeyCtrlE)
	check("select 2;\nselect 3")
}

func TestConfirmDestructive(t *testing.T) {
	a := connectedApp()
	a.cfg.Connections[0].Confirm = true
	a.ed.SetValue("delete from users")
	if _, cmd := ctrl(a, tea.KeyCtrlE); cmd != nil || a.confirmSQL == "" {
		t.Fatal("destructive statement not held for confirmation")
	}
	if !strings.Contains(a.View(), "DELETE") {
		t.Fatal("confirmation overlay not rendered")
	}
	press(a, "enter") // anything but y cancels
	if a.confirmSQL != "" || a.busy {
		t.Fatal("enter should cancel")
	}
	ctrl(a, tea.KeyCtrlE)
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if cmd == nil || !a.busy {
		t.Fatal("y should run the statement")
	}
	a.end()
	// harmless statements go straight through
	a.ed.SetValue("delete from users where id = 1")
	if _, cmd := ctrl(a, tea.KeyCtrlE); cmd == nil {
		t.Fatal("safe statement held")
	}
	a.end()
	// no confirmation without the option
	a.cfg.Connections[0].Confirm = false
	a.ed.SetValue("drop table users")
	if _, cmd := ctrl(a, tea.KeyCtrlE); cmd == nil {
		t.Fatal("confirmation asked without the option")
	}
}

func TestHeaderShowsReadOnly(t *testing.T) {
	a := connectedApp()
	a.cfg.Connections[0].ReadOnly = true
	a.cfg.Connections[0].Color = "red"
	if !strings.Contains(a.View(), "lecture seule") {
		t.Fatal("no read-only badge")
	}
}

// Editing a connection in the form keeps (and validates) the safety fields.
func TestConnFormSafetyFields(t *testing.T) {
	c := config.Connection{Name: "prod", Host: "h", Port: 5432, User: "u", Color: "red", ReadOnly: true, Confirm: true}
	f := NewConnForm(&c)
	got, errMsg := f.connection()
	if errMsg != "" || got.Color != "red" || !got.ReadOnly || !got.Confirm {
		t.Fatalf("lost fields: %+v (%s)", got, errMsg)
	}
	f.fields[7].value = "pink"
	if _, errMsg := f.connection(); errMsg == "" {
		t.Fatal("unknown color accepted")
	}
	f.fields[7].value = ""
	f.fields[8].value = "maybe"
	if _, errMsg := f.connection(); errMsg == "" {
		t.Fatal("invalid yes/no accepted")
	}
	f.fields[8].value = "non"
	if got, errMsg := f.connection(); errMsg != "" || got.ReadOnly {
		t.Fatalf("non: %+v (%s)", got, errMsg)
	}
}
