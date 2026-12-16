package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/usage"
)

func compSchema() *db.SchemaInfo {
	cols := func(names ...string) []db.Column {
		out := make([]db.Column, len(names))
		for i, n := range names {
			out[i] = db.Column{Name: n}
		}
		return out
	}
	return &db.SchemaInfo{
		Schema: "public",
		Tables: []string{"Order Items", "employees", "order_lines", "orders", "shipments", "users"},
		Cols: map[string][]db.Column{
			"Order Items": cols("Qty"),
			"employees":   cols("id", "manager_id"),
			"order_lines": cols("order_id", "line_no", "sku"),
			"orders":      cols("id", "user_id", "total"),
			"shipments":   cols("id", "order_id", "line_no"),
			"users":       cols("id", "name", "email"),
		},
		FKs: []db.ForeignKey{
			{Schema: "public", Table: "employees", Columns: []string{"manager_id"},
				RefSchema: "public", RefTable: "employees", RefColumns: []string{"id"}},
			{Schema: "public", Table: "order_lines", Columns: []string{"order_id"},
				RefSchema: "public", RefTable: "orders", RefColumns: []string{"id"}},
			{Schema: "public", Table: "orders", Columns: []string{"user_id"},
				RefSchema: "public", RefTable: "users", RefColumns: []string{"id"}},
			{Schema: "public", Table: "shipments", Columns: []string{"order_id", "line_no"},
				RefSchema: "public", RefTable: "order_lines", RefColumns: []string{"order_id", "line_no"}},
			{Schema: "billing", Table: "invoices", Columns: []string{"user_id"},
				RefSchema: "public", RefTable: "users", RefColumns: []string{"id"}},
		},
	}
}

// compApp has the schema above loaded, employees pinned and orders used.
func compApp(t *testing.T) *App {
	t.Helper()
	a := newTestApp()
	a.database = "appdb"
	store := usage.New()
	a.SetUsage(store)
	store.TogglePin(a.usageKey(), "employees")
	now := time.Now()
	for i := 0; i < 3; i++ {
		store.Hit(a.usageKey(), "orders", now)
	}
	a.Update(completionsMsg{info: compSchema()})
	if a.schemaInfo == nil {
		t.Fatal("schema not loaded")
	}
	return a
}

// source asks the completion source with the cursor at the "|" of buf.
func source(a *App, buf string) ([]string, bool, bool) {
	off := strings.Index(buf, "|")
	if off < 0 {
		off = len(buf)
	} else {
		buf = buf[:off] + buf[off+1:]
	}
	return a.completionSource(buf, len([]rune(buf[:off])))
}

func head(cands []string, n int) string {
	if len(cands) > n {
		cands = cands[:n]
	}
	return strings.Join(cands, ", ")
}

var rankedTables = `employees, orders, "Order Items", order_lines, shipments, users`

func TestCompletionSourceTables(t *testing.T) {
	a := compApp(t)
	for _, buf := range []string{
		"select * from ",
		"select * from us",
		"\n\n   select * from ",
		"select 1;\n  update ",
		"select * from users u join ",
		"insert into |;\nselect 2",
		"select * from public.",
		"select * from |; select 1",
	} {
		cands, allowEmpty, ok := source(a, buf)
		if !ok || !allowEmpty || strings.Join(cands, ", ") != rankedTables {
			t.Errorf("%q: ok=%v allowEmpty=%v %v", buf, ok, allowEmpty, cands)
		}
	}
}

func TestCompletionSourceColumns(t *testing.T) {
	a := compApp(t)
	cands, allowEmpty, ok := source(a, "select | from orders o join users u on true")
	if !ok || allowEmpty {
		t.Fatalf("ok=%v allowEmpty=%v", ok, allowEmpty)
	}
	// statement columns (deduplicated), aliases, then the flat list
	want := "id, user_id, total, name, email, o, u, " + `"Order Items"`
	if got := head(cands, 8); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if !contains(cands, "WHERE") || !contains(cands, "manager_id") {
		t.Fatal("the flat list must follow")
	}
	// no alias: the table name; another schema: unknown, no columns
	cands, _, _ = source(a, "select * from public.users, billing.invoices where |")
	if got := head(cands, 5); got != "id, name, email, users, invoices" {
		t.Fatalf("qualified: %s", got)
	}
	// a quoted table: its columns and name quoted
	cands, _, _ = source(a, `select | from "Order Items"`)
	if got := head(cands, 2); got != `"Qty", "Order Items"` {
		t.Fatalf("quoted: %s", got)
	}
}

func TestCompletionSourceJoinOn(t *testing.T) {
	a := compApp(t)
	for _, tc := range []struct{ buf, want string }{
		{"select * from users u join orders o on ", "o.user_id = u.id"},
		{"select * from users join orders on ", "orders.user_id = users.id"},
		{"select * from orders o join users u on ", "u.id = o.user_id"},
		{"select * from orders o join users u on (", "u.id = o.user_id"},
		{"select * from order_lines l join shipments s on ",
			"s.order_id = l.order_id AND s.line_no = l.line_no"},
		{"select * from employees e join employees m on ", "m.manager_id = e.id, m.id = e.manager_id"},
		{"select * from users a, users b join orders o on ", "o.user_id = a.id, o.user_id = b.id"},
		{"select * from users u join orders o on o.user_id = u.id join order_lines l on ",
			"l.order_id = o.id"},
		{"select 1;\nselect * from users u\n  join orders o on |\n  where true", "o.user_id = u.id"},
	} {
		cands, allowEmpty, ok := source(a, tc.buf)
		n := strings.Count(tc.want, ", ") + 1
		if !ok || !allowEmpty || head(cands, n) != tc.want {
			t.Errorf("%q: ok=%v allowEmpty=%v %s", tc.buf, ok, allowEmpty, head(cands, n+1))
		}
		// then the column candidates
		if !contains(cands, "id") || !contains(cands, "WHERE") {
			t.Errorf("%q: no column candidates", tc.buf)
		}
	}
	// no foreign key between the tables: column candidates, a prefix needed
	cands, allowEmpty, ok := source(a, "select * from users u join shipments s on ")
	if !ok || allowEmpty || cands[0] != "id" {
		t.Fatalf("no FK: ok=%v allowEmpty=%v %s", ok, allowEmpty, head(cands, 3))
	}
}

func TestCompletionSourceNoOpinion(t *testing.T) {
	a := compApp(t)
	for _, buf := range []string{
		"select * from users ",    // past the table name
		"select 'from ",           // in a string
		"select * -- from ",       // in a comment
		"select * from billing.",  // another schema
		"select 1; ",              // nothing after the last statement
		"",                        // empty buffer
		"select * from users as ", // an alias is being named
	} {
		if cands, _, ok := source(a, buf); ok {
			t.Errorf("%q: ok with %s", buf, head(cands, 3))
		}
	}
	a.schemaInfo = nil
	if _, _, ok := source(a, "select * from "); ok {
		t.Error("no schema cache: ok")
	}
}

func TestSQLIdent(t *testing.T) {
	for in, want := range map[string]string{
		"users": "users", "user_2": "user_2", "Users": `"Users"`, "order items": `"order items"`,
		"user": `"user"`, "2fa": `"2fa"`, `a"b`: `"a""b"`,
	} {
		if got := sqlIdent(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// End to end: after "from " the popup lists the ranked tables at once, and
// enter breaks the line instead of inserting the first one.
func TestEditorTableCompletionAfterFrom(t *testing.T) {
	a := compApp(t)
	press(a, "enter", "i") // focus the editor, insert mode
	for _, r := range "select * from" {
		press(a, string(r))
	}
	if a.ed.CompletionActive() {
		press(a, "esc") // a keyword popup: close it, stay in insert mode
	}
	press(a, "space")
	if !a.ed.CompletionActive() {
		t.Fatal("the popup should open after FROM + space")
	}
	v := a.View()
	prev := -1
	for _, tbl := range []string{"employees", "orders", `"Order Items"`, "order_lines", "shipments", "users"} {
		i := strings.Index(v, " "+tbl+" ")
		if i < 0 || i < prev {
			t.Fatalf("%s missing or out of order:\n%s", tbl, v)
		}
		prev = i
	}
	press(a, "enter")
	if a.ed.Value() != "select * from \n" || a.ed.CompletionActive() {
		t.Fatalf("enter: %q active=%v", a.ed.Value(), a.ed.CompletionActive())
	}
	// on the new line, after "join ", tab picks the first (pinned) table
	for _, r := range "join" {
		press(a, string(r))
	}
	if a.ed.CompletionActive() {
		press(a, "esc")
	}
	press(a, "space", "tab")
	if a.ed.Value() != "select * from \njoin employees" {
		t.Fatalf("tab: %q", a.ed.Value())
	}
}
