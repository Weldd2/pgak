package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Weldd2/pgak/internal/db"
)

func rkeys(r *Results, keys ...string) {
	for _, k := range keys {
		r.Update(keyOf(k))
	}
}

func sampleResults() *Results {
	r := NewResults()
	r.SetSize(60, 10)
	r.SetFocused(true)
	r.SetData([]string{"id", "name"}, [][]string{
		{"10", "bob"}, {"9", "alice"}, {"NULL", "zed"}, {"100", "NULL"},
	})
	return r
}

func col(r *Results, c int) string {
	vals := make([]string, len(r.Rows))
	for i := range r.Rows {
		vals[i] = r.cell(i, c)
	}
	return strings.Join(vals, ",")
}

func TestResultsSort(t *testing.T) {
	r := sampleResults()
	rkeys(r, "s") // numeric, NULL last
	if got := col(r, 0); got != "9,10,100,NULL" {
		t.Fatalf("s: %s", got)
	}
	rkeys(r, "S")
	if got := col(r, 0); got != "100,10,9,NULL" {
		t.Fatalf("S: %s", got)
	}
	if !strings.Contains(r.View(), "id ▼") {
		t.Fatal("no sort indicator in the header")
	}
	rkeys(r, "l", "s") // text column
	if got := col(r, 1); got != "alice,bob,zed,NULL" {
		t.Fatalf("text: %s", got)
	}
}

func TestResultsDetailView(t *testing.T) {
	r := NewResults()
	r.SetSize(60, 12)
	r.SetFocused(true)
	long := strings.Repeat("x", 90)
	r.SetData([]string{"id", "payload", "note"}, [][]string{
		{"1", `{"a": {"b": [1, 2]}}`, long},
		{"2", "plain", "short"},
	})
	rkeys(r, "v")
	if !r.Detail() {
		t.Fatal("v should open the record view")
	}
	v := r.View()
	if !strings.Contains(v, `"b": [`) || !strings.Contains(v, "payload") {
		t.Fatalf("JSON not expanded:\n%s", v)
	}
	if strings.Contains(v, "…") {
		t.Fatalf("values must not be truncated:\n%s", v)
	}
	rkeys(r, "l")
	if r.CurRow() != 1 || !strings.Contains(r.View(), "plain") {
		t.Fatal("l should show the next row")
	}
	rkeys(r, "G", "esc")
	if r.Detail() {
		t.Fatal("esc should close the record view")
	}
}

func resultTabApp(t *testing.T) *App {
	t.Helper()
	a := connectedApp()
	res := &db.Result{
		Columns: []string{"id", "name"},
		Rows:    [][]string{{"1", "bob"}, {"2", "alice"}},
		Sources: []db.ColumnSource{{TableOID: 7, AttNum: 1}, {TableOID: 7, AttNum: 2}},
		Tables:  map[uint32]db.Table{7: db.NewTable("public", "users", []string{"id", "name"}, 1)},
	}
	a.Update(queryDoneMsg{query: "select", results: []stmtResult{{sql: "select", res: res}}})
	return a
}

func TestExportFromResults(t *testing.T) {
	a := resultTabApp(t)
	a.cfg.ExportDir = t.TempDir()
	press(a, "e", "c")
	if a.statusErr {
		t.Fatalf("export failed: %s", a.status)
	}
	files, _ := filepath.Glob(filepath.Join(a.cfg.ExportDir, "pgak-*.csv"))
	if len(files) != 1 {
		t.Fatalf("files=%v status=%s", files, a.status)
	}
	data, _ := os.ReadFile(files[0])
	if string(data) != "id,name\n1,bob\n2,alice\n" {
		t.Fatalf("csv:\n%s", data)
	}
	press(a, "e", "j")
	if files, _ := filepath.Glob(filepath.Join(a.cfg.ExportDir, "pgak-*.json")); len(files) != 1 {
		t.Fatalf("json: %v (%s)", files, a.status)
	}
}

// dd asks before deleting; the row leaves the grid once the server did it.
func TestDeleteRowConfirmation(t *testing.T) {
	a := resultTabApp(t)
	press(a, "j", "d", "d")
	if a.confirmDel == nil || a.confirmDel.where() != "id = 2" {
		t.Fatalf("no confirmation: %+v", a.confirmDel)
	}
	if !strings.Contains(a.View(), "id = 2") {
		t.Fatal("confirmation not rendered")
	}
	press(a, "enter") // not y: canceled
	if a.confirmDel != nil || a.busy {
		t.Fatal("enter should cancel")
	}
	press(a, "d", "d")
	d := a.confirmDel
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if cmd == nil || !a.busy {
		t.Fatal("y should delete")
	}
	a.Update(rowDeletedMsg{del: d, n: 1})
	if len(a.res.Rows) != 1 || a.res.cell(0, 0) != "1" {
		t.Fatalf("row not removed: %v", a.res.Rows)
	}
}

// EXPLAIN ANALYZE runs the statement: it is refused for a write.
func TestExplainQuickAction(t *testing.T) {
	a := connectedApp()
	a.ed.SetValue("select 1;\ndelete from users where id = 1")
	if _, cmd := a.handleQuickAction("explain:analyze"); cmd == nil || a.lastSQL != "EXPLAIN (ANALYZE, BUFFERS) select 1" {
		t.Fatalf("analyze: %q (%s)", a.lastSQL, a.status)
	}
	a.end()
	if a.ed.Value() != "select 1;\ndelete from users where id = 1" {
		t.Fatal("the editor content must be left alone")
	}
	press(a, "enter", "j")
	if _, cmd := a.handleQuickAction("explain:analyze"); cmd != nil || !a.statusErr {
		t.Fatal("EXPLAIN ANALYZE of a DELETE should be refused")
	}
	if _, cmd := a.handleQuickAction("explain"); cmd == nil || a.lastSQL != "EXPLAIN delete from users where id = 1" {
		t.Fatalf("explain: %q", a.lastSQL)
	}
}

// The search also matches column names: a matching column comes first, then
// n / N walk through the cells and wrap back to the header line.
func TestResultsSearchColumns(t *testing.T) {
	r := NewResults()
	r.SetSize(80, 8)
	r.SetData([]string{"id", "name", "email"}, [][]string{
		{"1", "alice", "a@x.io"},
		{"2", "email me", "b@x.io"},
	})
	rkeys(r, "j", "/")
	r.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("EMA")})
	r.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if r.curRow != 1 || r.curCol != 2 {
		t.Fatalf("/ema should jump to the email column on the same row: (%d,%d)", r.curRow, r.curCol)
	}
	rkeys(r, "n") // header line is before the cells: first cell match
	if r.curRow != 1 || r.curCol != 1 {
		t.Fatalf("n: (%d,%d)", r.curRow, r.curCol)
	}
	rkeys(r, "n") // wraps to the column name
	if r.curRow != 1 || r.curCol != 2 {
		t.Fatalf("n wrap: (%d,%d)", r.curRow, r.curCol)
	}
	rkeys(r, "N")
	if r.curRow != 1 || r.curCol != 1 {
		t.Fatalf("N: (%d,%d)", r.curRow, r.curCol)
	}
}

// Typing null in any case stores SQL NULL.
func TestResultsEditNullAnyCase(t *testing.T) {
	r := NewResults()
	r.SetSize(80, 8)
	r.SetData([]string{"id", "name"}, [][]string{{"1", "alice"}})
	rkeys(r, "l", "c")
	r.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("null")})
	r.Update(tea.KeyMsg{Type: tea.KeyEnter})
	e := r.TakeEdit()
	if e == nil || e.Value != "NULL" {
		t.Fatalf("edit=%+v, want NULL", e)
	}
}
