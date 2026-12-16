package editor

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func key(e *Editor, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "backspace":
			msg = tea.KeyMsg{Type: tea.KeyBackspace}
		case "space":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		case "ctrl+r":
			msg = tea.KeyMsg{Type: tea.KeyCtrlR}
		case "ctrl+n":
			msg = tea.KeyMsg{Type: tea.KeyCtrlN}
		case "ctrl+p":
			msg = tea.KeyMsg{Type: tea.KeyCtrlP}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		e.Update(msg)
	}
}

func typeText(e *Editor, s string) {
	for _, r := range s {
		if r == '\n' {
			key(e, "enter")
		} else {
			key(e, string(r))
		}
	}
}

func TestInsertAndEscape(t *testing.T) {
	e := New()
	key(e, "i")
	if e.Mode() != Insert {
		t.Fatal("expected insert mode")
	}
	typeText(e, "select 1")
	key(e, "esc")
	if e.Mode() != Normal {
		t.Fatal("expected normal mode after esc")
	}
	if e.Value() != "select 1" {
		t.Fatalf("got %q", e.Value())
	}
}

func TestDDAndPaste(t *testing.T) {
	e := New()
	e.SetValue("line1\nline2\nline3")
	key(e, "d", "d")
	if e.Value() != "line2\nline3" {
		t.Fatalf("after dd got %q", e.Value())
	}
	key(e, "p")
	if e.Value() != "line2\nline1\nline3" {
		t.Fatalf("after p got %q", e.Value())
	}
}

func TestYankYY(t *testing.T) {
	e := New()
	e.SetValue("abc\ndef")
	key(e, "y", "y", "j", "p")
	if e.Value() != "abc\ndef\nabc" {
		t.Fatalf("got %q", e.Value())
	}
}

func TestDW(t *testing.T) {
	e := New()
	e.SetValue("hello world")
	key(e, "d", "w")
	if e.Value() != "world" {
		t.Fatalf("after dw got %q", e.Value())
	}
}

func TestMotions(t *testing.T) {
	e := New()
	e.SetValue("foo bar baz")
	key(e, "w")
	if e.col != 4 {
		t.Fatalf("w: col=%d", e.col)
	}
	key(e, "e")
	if e.col != 6 {
		t.Fatalf("e: col=%d", e.col)
	}
	key(e, "b")
	if e.col != 4 {
		t.Fatalf("b: col=%d", e.col)
	}
	key(e, "$")
	if e.col != 10 {
		t.Fatalf("$: col=%d", e.col)
	}
	key(e, "0")
	if e.col != 0 {
		t.Fatalf("0: col=%d", e.col)
	}
}

func TestGGAndG(t *testing.T) {
	e := New()
	e.SetValue("a\nb\nc\nd")
	key(e, "G")
	if e.row != 3 {
		t.Fatalf("G: row=%d", e.row)
	}
	key(e, "g", "g")
	if e.row != 0 {
		t.Fatalf("gg: row=%d", e.row)
	}
	key(e, "2", "G")
	if e.row != 1 {
		t.Fatalf("2G: row=%d", e.row)
	}
}

func TestUndoRedo(t *testing.T) {
	e := New()
	e.SetValue("keep")
	key(e, "d", "d")
	if e.Value() != "" {
		t.Fatalf("dd got %q", e.Value())
	}
	key(e, "u")
	if e.Value() != "keep" {
		t.Fatalf("undo got %q", e.Value())
	}
	key(e, "ctrl+r")
	if e.Value() != "" {
		t.Fatalf("redo got %q", e.Value())
	}
}

func TestVisualYank(t *testing.T) {
	e := New()
	e.SetValue("hello")
	key(e, "v", "l", "l", "y") // select "hel", yank
	key(e, "$", "p")
	if e.Value() != "hellohel" {
		t.Fatalf("got %q", e.Value())
	}
}

func TestVisualLineDelete(t *testing.T) {
	e := New()
	e.SetValue("a\nb\nc")
	key(e, "V", "j", "d")
	if e.Value() != "c" {
		t.Fatalf("got %q", e.Value())
	}
}

func TestOpenLine(t *testing.T) {
	e := New()
	e.SetValue("top")
	key(e, "o")
	typeText(e, "bottom")
	key(e, "esc")
	if e.Value() != "top\nbottom" {
		t.Fatalf("got %q", e.Value())
	}
	key(e, "O")
	typeText(e, "middle")
	key(e, "esc")
	if e.Value() != "top\nmiddle\nbottom" {
		t.Fatalf("got %q", e.Value())
	}
}

func TestCW(t *testing.T) {
	e := New()
	e.SetValue("foo bar")
	key(e, "c", "w")
	if e.Mode() != Insert {
		t.Fatal("cw should enter insert")
	}
	typeText(e, "baz") // vim: cw does not eat the blank after the word
	key(e, "esc")
	if e.Value() != "baz bar" {
		t.Fatalf("got %q", e.Value())
	}
}

func TestCountMotion(t *testing.T) {
	e := New()
	e.SetValue("abcdef")
	key(e, "3", "l")
	if e.col != 3 {
		t.Fatalf("3l: col=%d", e.col)
	}
	key(e, "2", "x")
	if e.Value() != "abcf" {
		t.Fatalf("2x: got %q", e.Value())
	}
}

func TestReplaceChar(t *testing.T) {
	e := New()
	e.SetValue("cat")
	key(e, "r", "b")
	if e.Value() != "bat" {
		t.Fatalf("r: got %q", e.Value())
	}
}

func TestJoin(t *testing.T) {
	e := New()
	e.SetValue("select *\n  from t")
	key(e, "J")
	if e.Value() != "select * from t" {
		t.Fatalf("J: got %q", e.Value())
	}
}

func TestDollarDelete(t *testing.T) {
	e := New()
	e.SetValue("hello world")
	key(e, "w", "D")
	if e.Value() != "hello " {
		t.Fatalf("D: got %q", e.Value())
	}
}

func TestCiw(t *testing.T) {
	e := New()
	e.SetValue("select users from t")
	key(e, "w", "l", "l") // cursor inside "users"
	key(e, "c", "i", "w")
	if e.Mode() != Insert {
		t.Fatal("ciw should enter insert")
	}
	typeText(e, "orders")
	key(e, "esc")
	if e.Value() != "select orders from t" {
		t.Fatalf("ciw: got %q", e.Value())
	}
}

func TestDiwDaw(t *testing.T) {
	e := New()
	e.SetValue("foo bar baz")
	key(e, "w", "d", "i", "w") // delete "bar"
	if e.Value() != "foo  baz" {
		t.Fatalf("diw: got %q", e.Value())
	}
	e.SetValue("foo bar baz")
	key(e, "w", "d", "a", "w") // delete "bar "
	if e.Value() != "foo baz" {
		t.Fatalf("daw: got %q", e.Value())
	}
}

func TestYiwPaste(t *testing.T) {
	e := New()
	e.SetValue("alpha beta")
	key(e, "y", "i", "w") // yank "alpha"
	key(e, "$", "p")
	if e.Value() != "alpha betaalpha" {
		t.Fatalf("yiw+p: got %q", e.Value())
	}
}

func TestQuoteObjects(t *testing.T) {
	e := New()
	e.SetValue(`where name = 'alice' and x`)
	key(e, "f", "a", ";") // cursor on the 'a' of alice (2nd 'a')
	key(e, "c", "i", "'")
	typeText(e, "bob")
	key(e, "esc")
	if e.Value() != `where name = 'bob' and x` {
		t.Fatalf("ci': got %q", e.Value())
	}
	e.SetValue(`say "hello world" now`)
	key(e, "f", "h", "d", "a", `"`) // a" includes the trailing blank (vim)
	if e.Value() != `say now` {
		t.Fatalf(`da": got %q`, e.Value())
	}
}

func TestParenObjects(t *testing.T) {
	e := New()
	e.SetValue("count(id, name)")
	key(e, "f", "(", "l") // cursor inside parens
	key(e, "d", "i", "(")
	if e.Value() != "count()" {
		t.Fatalf("di(: got %q", e.Value())
	}
	e.SetValue("count(id, name)")
	key(e, "f", "(", "l", "d", "a", "b")
	if e.Value() != "count" {
		t.Fatalf("dab: got %q", e.Value())
	}
}

func TestParenObjectMultiline(t *testing.T) {
	e := New()
	e.SetValue("f(\n  a,\n  b\n)")
	key(e, "j", "c", "i", "(") // from inside, change inner parens
	if e.Mode() != Insert {
		t.Fatal("ci( should enter insert")
	}
	typeText(e, "x")
	key(e, "esc")
	if e.Value() != "f(x)" {
		t.Fatalf("ci( multiline: got %q", e.Value())
	}
}

func TestFindMotions(t *testing.T) {
	e := New()
	e.SetValue("select * from users;")
	key(e, "f", "m")
	if e.col != 12 { // the 'm' of "from"
		t.Fatalf("fm: col=%d", e.col)
	}
	key(e, ";") // no more 'm' → stays
	if e.col != 12 {
		t.Fatalf(";: col=%d", e.col)
	}
	key(e, "f", "u") // 'u' of users
	if e.col != 14 {
		t.Fatalf("fu: col=%d", e.col)
	}
	key(e, ",") // back to previous 'u'... none before except col 14? 'u' not before → stays? there is no earlier u
	key(e, "0", "t", "*")
	if e.col != 6 { // just before '*'
		t.Fatalf("t*: col=%d", e.col)
	}
	key(e, "0", "d", "t", "f") // delete until 'f' of from
	if e.Value() != "from users;" {
		t.Fatalf("dtf: got %q", e.Value())
	}
}

func TestDfInclusive(t *testing.T) {
	e := New()
	e.SetValue("abc,def")
	key(e, "d", "f", ",")
	if e.Value() != "def" {
		t.Fatalf("df,: got %q", e.Value())
	}
}

func TestPercentMotion(t *testing.T) {
	e := New()
	e.SetValue("sum(a + (b))")
	key(e, "%") // first bracket after cursor is '(' at 3 → match at 11
	if e.col != 11 {
		t.Fatalf("%%: col=%d", e.col)
	}
	key(e, "%")
	if e.col != 3 {
		t.Fatalf("%% back: col=%d", e.col)
	}
}

func TestVisualTextObject(t *testing.T) {
	e := New()
	e.SetValue("foo (bar baz) qux")
	key(e, "f", "b")           // cursor on 'b' of bar
	key(e, "v", "i", "(", "y") // viw( yank "bar baz"
	key(e, "g", "g", "0", "P")
	if e.Value() != "bar bazfoo (bar baz) qux" {
		t.Fatalf("vi(y: got %q", e.Value())
	}
}

func newCompEditor() *Editor {
	e := New()
	e.SetSize(60, 10)
	e.SetCompletions([]string{"users", "user_roles", "SELECT", "FROM"})
	return e
}

func TestCompletionAutoOpenAndAccept(t *testing.T) {
	e := newCompEditor()
	key(e, "i")
	typeText(e, "us") // 2 chars: auto-open
	if !e.CompletionActive() {
		t.Fatal("popup should auto-open after 2 chars")
	}
	if len(e.compItems) != 2 {
		t.Fatalf("items=%v", e.compItems)
	}
	key(e, "tab")
	if e.Value() != "users" {
		t.Fatalf("accept: got %q", e.Value())
	}
	if e.CompletionActive() {
		t.Fatal("popup should close after accept")
	}
	if e.Mode() != Insert {
		t.Fatal("accept should stay in insert mode")
	}
}

func TestCompletionNavigateAndEnter(t *testing.T) {
	e := newCompEditor()
	key(e, "i")
	typeText(e, "us")
	key(e, "ctrl+n") // select 2nd item
	key(e, "enter")
	if e.Value() != "user_roles" {
		t.Fatalf("got %q", e.Value())
	}
	// ctrl+p wraps back
	key(e, "esc", "d", "d", "i")
	typeText(e, "us")
	key(e, "ctrl+p", "ctrl+p", "enter") // down 2 with wrap → back to first... (2 items: p,p = same)
	if e.Value() != "users" {
		t.Fatalf("got %q", e.Value())
	}
}

func TestCompletionKeywordCase(t *testing.T) {
	e := newCompEditor()
	key(e, "i")
	typeText(e, "sel")
	if !e.CompletionActive() {
		t.Fatal("popup should be open")
	}
	key(e, "enter")
	if e.Value() != "select" {
		t.Fatalf("lowercase prefix should insert lowercase keyword, got %q", e.Value())
	}
	key(e, "esc", "d", "d", "i")
	typeText(e, "SEL")
	key(e, "enter")
	if e.Value() != "SELECT" {
		t.Fatalf("uppercase prefix keeps the keyword case, got %q", e.Value())
	}
}

func TestCompletionEscClosesAndStaysInsert(t *testing.T) {
	e := newCompEditor()
	key(e, "i")
	typeText(e, "us")
	key(e, "esc")
	if e.CompletionActive() {
		t.Fatal("esc should close the popup")
	}
	if e.Mode() != Insert {
		t.Fatal("first esc only closes the popup")
	}
	key(e, "esc")
	if e.Mode() != Normal {
		t.Fatal("second esc leaves insert mode")
	}
}

func TestCompletionRefilterAndClose(t *testing.T) {
	e := newCompEditor()
	key(e, "i")
	typeText(e, "user_")
	if !e.CompletionActive() || len(e.compItems) != 1 {
		t.Fatalf("expected 1 item, got %v", e.compItems)
	}
	typeText(e, "x") // no match → closes
	if e.CompletionActive() {
		t.Fatal("popup should close when nothing matches")
	}
	key(e, "backspace") // backspace alone must not reopen
	if e.CompletionActive() {
		t.Fatal("popup should stay closed after backspace")
	}
	// exact word fully typed: not proposed
	key(e, "esc", "d", "d", "i")
	typeText(e, "users")
	if e.CompletionActive() {
		t.Fatal("exact match only should not open the popup")
	}
}

func TestCompletionManualCtrlN(t *testing.T) {
	e := newCompEditor()
	key(e, "i")
	typeText(e, "u") // 1 char: no auto-open
	if e.CompletionActive() {
		t.Fatal("popup must not auto-open below 2 chars")
	}
	key(e, "ctrl+n")
	if !e.CompletionActive() {
		t.Fatal("ctrl+n should open the popup manually")
	}
	key(e, "enter")
	if e.Value() != "users" {
		t.Fatalf("got %q", e.Value())
	}
}

func TestCompletionPopupRender(t *testing.T) {
	e := newCompEditor()
	e.SetFocused(true)
	key(e, "i")
	typeText(e, "us")
	v := e.View()
	if !strings.Contains(v, "users") || !strings.Contains(v, "user_roles") {
		t.Fatalf("popup items not rendered:\n%s", v)
	}
}

func TestFindCancelEsc(t *testing.T) {
	e := New()
	e.SetValue("abc")
	key(e, "d", "f", "esc") // cancel df
	if e.Value() != "abc" {
		t.Fatalf("df<esc>: got %q", e.Value())
	}
	if e.PendingKeys() != "" {
		t.Fatalf("pending=%q", e.PendingKeys())
	}
}

// After "table." or "alias." only the columns of that table are proposed,
// without waiting for a prefix.
func TestCompletionQualifiedColumns(t *testing.T) {
	e := newCompEditor()
	e.SetTableColumns(map[string][]string{
		"users":  {"id", "email"},
		"Orders": {"id", "user_id", "total"},
	})
	key(e, "i")
	typeText(e, "select users.")
	if !e.CompletionActive() || len(e.compItems) != 2 || e.compItems[1] != "email" {
		t.Fatalf("table.: active=%v items=%v", e.CompletionActive(), e.compItems)
	}
	typeText(e, "e")
	key(e, "tab")
	if e.Value() != "select users.email" {
		t.Fatalf("accept: %q", e.Value())
	}
	// alias declared later in the buffer, with and without AS
	e.SetValue("select  from orders as o join users u on u.id = o.user_id")
	key(e, "0", "f", " ", "a")
	typeText(e, "o.")
	if !e.CompletionActive() || len(e.compItems) != 3 {
		t.Fatalf("alias AS: items=%v", e.compItems)
	}
	typeText(e, "t")
	key(e, "tab")
	typeText(e, ", u.")
	if !e.CompletionActive() || len(e.compItems) != 2 {
		t.Fatalf("alias: items=%v", e.compItems)
	}
	key(e, "esc", "esc")
	// unknown qualifier: nothing forced open
	e.SetValue("")
	key(e, "i")
	typeText(e, "public.")
	if e.CompletionActive() {
		t.Fatalf("unknown qualifier opened the popup: %v", e.compItems)
	}
}

// Named registers, as in vim with clipboard=unnamed: "a keeps its text for
// itself, "A appends, "0 holds the last yank, "_ discards.
func TestNamedRegisters(t *testing.T) {
	e := New()
	e.SetSize(60, 10)
	e.SetValue("one\ntwo\nthree")
	key(e, `"`, "a", "y", "y") // "ayy
	if e.PendingKeys() != "" {
		t.Fatalf("pending after \"ayy: %q", e.PendingKeys())
	}
	key(e, "j", "y", "y") // unnamed + "0 = two
	key(e, "j", "d", "d") // unnamed = three, "0 still two
	if e.Value() != "one\ntwo" {
		t.Fatalf("dd: %q", e.Value())
	}
	key(e, `"`, "a", "p")
	if e.Value() != "one\ntwo\none" {
		t.Fatalf("\"ap: %q", e.Value())
	}
	key(e, `"`, "0", "p")
	if e.Value() != "one\ntwo\none\ntwo" {
		t.Fatalf("\"0p: %q", e.Value())
	}
	key(e, "p") // unnamed: the deleted line
	if e.Value() != "one\ntwo\none\ntwo\nthree" {
		t.Fatalf("p: %q", e.Value())
	}
	// "_dd: nothing is remembered
	key(e, "g", "g", `"`, "_", "d", "d", "G", "p")
	if e.Value() != "two\none\ntwo\nthree\nthree" {
		t.Fatalf("\"_dd then p: %q", e.Value())
	}
	// "A appends (charwise + charwise)
	e.SetValue("foo bar")
	key(e, `"`, "b", "y", "w", "w", `"`, "B", "y", "w", "$", `"`, "b", "p")
	if e.Value() != "foo barfoo bar" {
		t.Fatalf("\"B append: %q", e.Value())
	}
	// counts on either side of the register, and visual mode
	e.SetValue("a\nb\nc\nd")
	key(e, `"`, "c", "2", "y", "y", "G", `"`, "c", "p")
	if e.Value() != "a\nb\nc\nd\na\nb" {
		t.Fatalf("\"c2yy: %q", e.Value())
	}
	e.SetValue("hello world")
	key(e, "v", "e", `"`, "d", "y", "$", `"`, "d", "p")
	if e.Value() != "hello worldhello" {
		t.Fatalf("visual \"dy: %q", e.Value())
	}
	// the register only applies to the next command
	e.SetValue("x\ny")
	key(e, "y", "y", `"`, "q", "j", "p")
	if e.Value() != "x\ny\nx" {
		t.Fatalf("register kept after a motion: %q", e.Value())
	}
	// text objects still see " as a quote
	e.SetValue(`say "hi there" now`)
	key(e, "f", "h", "d", "i", `"`)
	if e.Value() != `say "" now` {
		t.Fatalf("di\": %q", e.Value())
	}
}

func TestNamedRegisterDotRepeat(t *testing.T) {
	e := New()
	e.SetSize(60, 10)
	e.SetValue("a\nb\nc")
	key(e, `"`, "z", "d", "d", ".")
	if e.Value() != "c" {
		t.Fatalf("dot: %q", e.Value())
	}
	key(e, `"`, "z", "p") // the repeat wrote to "z again
	if e.Value() != "c\nb" {
		t.Fatalf("\"zp: %q", e.Value())
	}
}

func TestOffsetAndSelection(t *testing.T) {
	e := New()
	e.SetSize(60, 10)
	e.SetValue("select 1;\nselect 2")
	key(e, "j", "w")
	if e.Offset() != 17 {
		t.Fatalf("offset=%d", e.Offset())
	}
	if _, ok := e.Selection(); ok {
		t.Fatal("selection outside visual mode")
	}
	key(e, "v", "b")
	if s, ok := e.Selection(); !ok || s != "select 2" {
		t.Fatalf("visual: %q", s)
	}
	key(e, "esc", "V", "k")
	if s, _ := e.Selection(); s != "select 1;\nselect 2" {
		t.Fatalf("visual line: %q", s)
	}
}

// fakeSource answers like the host source, by looking at the text before
// the cursor: after "from " tables only (empty prefix allowed), after
// "on " a join condition first (empty prefix allowed), after "where "
// columns then the flat list, elsewhere no opinion.
func fakeSource(calls *int) CompletionSource {
	flat := []string{"users", "user_roles", "SELECT", "FROM", "WHERE"}
	return func(buf string, off int) ([]string, bool, bool) {
		if calls != nil {
			*calls++
		}
		before := strings.ToLower(string([]rune(buf)[:off]))
		before = strings.TrimRight(before, "abcdefghijklmnopqrstuvwxyz_")
		switch {
		case strings.HasSuffix(before, "from "):
			return []string{"orders", "users", "user_roles"}, true, true
		case strings.HasSuffix(before, "on "):
			return append([]string{"o.user_id = u.id", "id", "user_id"}, flat...), true, true
		case strings.HasSuffix(before, "where "):
			return append([]string{"id", "user_id"}, flat...), false, true
		}
		return nil, false, false
	}
}

func newSourceEditor() *Editor {
	e := newCompEditor()
	e.SetCompletionSource(fakeSource(nil))
	return e
}

// A space where the source allows an empty prefix opens the popup with
// nothing selected: enter breaks the line, no table is inserted.
func TestCompletionSourceEmptyPrefixNoPreselection(t *testing.T) {
	e := newSourceEditor()
	e.SetFocused(true)
	key(e, "i")
	typeText(e, "select * from")
	if e.CompletionActive() && e.compSel >= 0 {
		t.Fatalf("keyword popup: %v sel=%d", e.compItems, e.compSel)
	}
	if e.CompletionActive() {
		key(e, "esc") // close a keyword popup, stay in insert
	}
	key(e, "space")
	if !e.CompletionActive() || len(e.compItems) != 3 || e.compItems[0] != "orders" {
		t.Fatalf("space after from: active=%v items=%v", e.CompletionActive(), e.compItems)
	}
	if e.compSel != -1 {
		t.Fatalf("nothing must be preselected, sel=%d", e.compSel)
	}
	// rendered without a highlighted row (the selection style is made
	// visible without colors)
	e.popupSelStyle = lipgloss.NewStyle().Transform(func(s string) string { return "[" + s + "]" })
	if v := e.View(); !strings.Contains(v, "orders") || strings.Contains(v, "[") {
		t.Fatalf("popup render:\n%s", v)
	}
	e.compSel = 0
	if v := e.View(); !strings.Contains(v, "[ orders") {
		t.Fatalf("popup render with a selection:\n%s", v)
	}
	e.compSel = -1
	key(e, "enter")
	if e.Value() != "select * from \n" || e.CompletionActive() {
		t.Fatalf("enter: %q active=%v", e.Value(), e.CompletionActive())
	}
	if e.Mode() != Insert {
		t.Fatal("enter keeps insert mode")
	}
}

// tab accepts the first item; ctrl+n / down select the first item, then
// move; ctrl+p / up select the last one.
func TestCompletionSourceExplicitChoice(t *testing.T) {
	for _, tc := range []struct {
		keys []string
		want string
	}{
		{[]string{"tab"}, "from orders"},
		{[]string{"ctrl+n", "enter"}, "from orders"},
		{[]string{"down", "down", "enter"}, "from users"},
		{[]string{"ctrl+n", "tab"}, "from orders"},
		{[]string{"ctrl+p", "enter"}, "from user_roles"},
		{[]string{"up", "up", "tab"}, "from users"},
	} {
		e := newSourceEditor()
		key(e, "i")
		typeText(e, "from ")
		if !e.CompletionActive() || e.compSel != -1 {
			t.Fatalf("%v: active=%v sel=%d", tc.keys, e.CompletionActive(), e.compSel)
		}
		key(e, tc.keys...)
		if e.Value() != tc.want || e.CompletionActive() {
			t.Errorf("%v: got %q active=%v", tc.keys, e.Value(), e.CompletionActive())
		}
	}
}

// Typing after an empty-prefix open filters and preselects; backspacing
// back to the empty prefix keeps the popup open with nothing selected.
func TestCompletionSourceTypeThenBackspace(t *testing.T) {
	e := newSourceEditor()
	key(e, "i")
	typeText(e, "from u")
	if !e.CompletionActive() || len(e.compItems) != 2 || e.compSel != 0 {
		t.Fatalf("typed u: items=%v sel=%d", e.compItems, e.compSel)
	}
	key(e, "backspace")
	if !e.CompletionActive() || len(e.compItems) != 3 || e.compSel != -1 {
		t.Fatalf("back to empty: active=%v items=%v sel=%d", e.CompletionActive(), e.compItems, e.compSel)
	}
	key(e, "backspace") // "from": the source has no opinion, the flat list needs a prefix
	if e.CompletionActive() {
		t.Fatalf("past the space: items=%v", e.compItems)
	}
	typeText(e, " us")
	key(e, "enter") // a prefix is typed: enter accepts the preselected item
	if e.Value() != "from users" {
		t.Fatalf("enter with a prefix: %q", e.Value())
	}
	// a space typed with a prefix accepts nothing
	e.SetValue("")
	key(e, "i")
	typeText(e, "from use")
	key(e, "space")
	if e.Value() != "from use " {
		t.Fatalf("space: %q", e.Value())
	}
}

// ctrl+n opens the popup at an empty prefix where the source allows it, the
// first item selected (an explicit request).
func TestCompletionSourceCtrlNEmptyPrefix(t *testing.T) {
	e := newSourceEditor()
	key(e, "i")
	typeText(e, "from ")
	key(e, "esc")
	if e.CompletionActive() {
		t.Fatal("esc closes the popup")
	}
	key(e, "ctrl+n")
	if !e.CompletionActive() || e.compSel != 0 {
		t.Fatalf("ctrl+n: active=%v sel=%d", e.CompletionActive(), e.compSel)
	}
	key(e, "enter")
	if e.Value() != "from orders" {
		t.Fatalf("got %q", e.Value())
	}
	// where the source needs a prefix, ctrl+n with nothing typed opens nothing
	e.SetValue("")
	key(e, "i")
	typeText(e, "where ")
	key(e, "ctrl+n")
	if e.CompletionActive() {
		t.Fatalf("where + ctrl+n: %v", e.compItems)
	}
}

// Source candidates are filtered by prefix like the flat list (order kept,
// exact match skipped, duplicates of the appended flat list dropped), and
// the flat list appended by the source keeps keywords completing.
func TestCompletionSourceFilter(t *testing.T) {
	e := newSourceEditor()
	key(e, "i")
	typeText(e, "where us")
	want := []string{"user_id", "users", "user_roles"}
	if strings.Join(e.compItems, ",") != strings.Join(want, ",") {
		t.Fatalf("items=%v", e.compItems)
	}
	key(e, "esc", "esc", "c", "c")
	typeText(e, "where wh")
	if len(e.compItems) != 1 || e.compItems[0] != "WHERE" {
		t.Fatalf("keyword fallback: %v", e.compItems)
	}
	key(e, "tab")
	if e.Value() != "where where" {
		t.Fatalf("got %q", e.Value())
	}
}

// ok false keeps the flat list; the table./alias. qualifier path wins over
// the source.
func TestCompletionSourceFallbackAndQualifier(t *testing.T) {
	calls := 0
	e := newCompEditor()
	e.SetCompletionSource(fakeSource(&calls))
	e.SetTableColumns(map[string][]string{"users": {"id", "email"}})
	key(e, "i")
	typeText(e, "sel")
	if !e.CompletionActive() || e.compItems[0] != "SELECT" || e.compSel != 0 {
		t.Fatalf("flat: %v sel=%d", e.compItems, e.compSel)
	}
	if calls == 0 {
		t.Fatal("the source should have been asked")
	}
	key(e, "esc", "esc", "c", "c")
	typeText(e, "from users.")
	if !e.CompletionActive() || strings.Join(e.compItems, ",") != "id,email" || e.compSel != 0 {
		t.Fatalf("qualifier: %v sel=%d", e.compItems, e.compSel)
	}
}

// Dotted / multi-word candidates replace just the typed prefix.
func TestCompletionSourceJoinCondition(t *testing.T) {
	e := newSourceEditor()
	key(e, "i")
	typeText(e, "join orders o on ")
	if !e.CompletionActive() || e.compItems[0] != "o.user_id = u.id" || e.compSel != -1 {
		t.Fatalf("on: %v sel=%d", e.compItems, e.compSel)
	}
	key(e, "tab")
	if e.Value() != "join orders o on o.user_id = u.id" {
		t.Fatalf("empty prefix: %q", e.Value())
	}
	e.SetValue("")
	key(e, "i")
	typeText(e, "join orders o on o")
	if !e.CompletionActive() || e.compItems[0] != "o.user_id = u.id" || e.compSel != 0 {
		t.Fatalf("prefix o: %v sel=%d", e.compItems, e.compSel)
	}
	key(e, "enter")
	if e.Value() != "join orders o on o.user_id = u.id" {
		t.Fatalf("prefix o: %q", e.Value())
	}
}

// A quoted candidate matches the name inside its quotes and replaces an
// opening quote already typed.
func TestCompletionQuotedCandidate(t *testing.T) {
	e := New()
	e.SetSize(60, 10)
	e.SetCompletions([]string{`"Order Items"`, "orders"})
	key(e, "i")
	typeText(e, "or")
	if strings.Join(e.compItems, ",") != `"Order Items",orders` {
		t.Fatalf("items=%v", e.compItems)
	}
	key(e, "tab")
	if e.Value() != `"Order Items"` {
		t.Fatalf("got %q", e.Value())
	}
	e.SetValue("")
	key(e, "i")
	typeText(e, `"Or`)
	key(e, "tab")
	if e.Value() != `"Order Items"` {
		t.Fatalf("typed quote: %q", e.Value())
	}
}

// A trigger opens its own popup on its sigil; its candidates replace the
// whole word and may leave the cursor inside what they write.
func TestTriggerCompletion(t *testing.T) {
	e := newCompEditor()
	e.SetFocused(true)
	var asked []string
	e.AddTrigger(Trigger{
		Rune: '@',
		Word: func(r rune) bool { return r == '-' || classOf(r) == 1 },
		Source: func(buf string, off int, word string) []Candidate {
			asked = append(asked, word)
			var out []Candidate
			for _, n := range []string{"user-flags", "now"} {
				if strings.Contains(n, word) {
					out = append(out, Candidate{Label: "@" + n + "(…)", Insert: "@" + n + "()", Back: 1})
				}
			}
			return out
		},
	})
	key(e, "i")
	typeText(e, "select @")
	if !e.CompletionActive() || len(e.compItems) != 2 || e.compSel != 0 {
		t.Fatalf("after @: active=%v items=%v sel=%d", e.CompletionActive(), e.compItems, e.compSel)
	}
	typeText(e, "user-f") // "-" is part of the word
	if !e.CompletionActive() || len(e.compItems) != 1 || asked[len(asked)-1] != "user-f" {
		t.Fatalf("filtered: items=%v asked=%v", e.compItems, asked)
	}
	key(e, "enter")
	typeText(e, "1")
	if e.Value() != "select @user-flags(1)" {
		t.Fatalf("accepted: %q", e.Value())
	}
	// the sigil glued to a word is not a trigger; nothing matching closes
	key(e, "esc")
	e.SetValue("")
	key(e, "i")
	typeText(e, "a@")
	if e.CompletionActive() {
		t.Fatalf("a@ opened the popup: %v", e.compItems)
	}
	typeText(e, " @zzz")
	if e.CompletionActive() {
		t.Fatalf("no candidate, popup open: %v", e.compItems)
	}
}

func TestInsertTextAndHint(t *testing.T) {
	e := New()
	e.SetSize(40, 6)
	e.SetFocused(true)
	e.SetValue("select ")
	key(e, "$")
	e.InsertText("@q()", 1)
	if e.Mode() != Insert || e.Value() != "select @q()" {
		t.Fatalf("%q mode=%v", e.Value(), e.Mode())
	}
	typeText(e, "42")
	if e.Value() != "select @q(42)" {
		t.Fatalf("cursor: %q", e.Value())
	}
	key(e, "esc", "u")
	if e.Value() != "select " {
		t.Fatalf("undo: %q", e.Value())
	}
	e.SetHintSource(func(buf string, off int) (Hint, bool) {
		return Hint{Text: "@q(a, b)", From: 3, To: 4}, strings.HasSuffix(buf[:off], "(")
	})
	key(e, "A")
	if strings.Contains(e.View(), "@q(a, b)") {
		t.Fatal("hint shown where the source has none")
	}
	typeText(e, "@q(")
	if v := e.View(); !strings.Contains(v, "@q(") || !strings.Contains(v, ", b)") {
		t.Fatalf("hint not rendered:\n%s", v)
	}
	key(e, "esc")
	if strings.Contains(e.View(), ", b)") {
		t.Fatal("hint shown in normal mode")
	}
}
