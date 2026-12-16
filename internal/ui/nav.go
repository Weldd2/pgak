package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/i18n"
)

// Foreign key navigation from the results grid: gd follows the foreign key
// of the current cell to the referenced row, gr lists the rows that
// reference the current one. The hop runs as a single SELECT whose result is
// appended as a new tab (H goes back), without touching the editor or the
// history.
//
// The foreign keys come from the schema cache (a.schemaInfo, every FK with
// either side in the current schema); the cell is tied to its table column
// by the column origins the server reports (Result.Sources), so aliases work
// and computed columns are refused.

// navigation directions, as raised by Results.TakeNav
const (
	navDef byte = 'd' // gd: go to the referenced row
	navRef byte = 'r' // gr: go to the referencing rows
)

// navRefLimit caps the rows fetched by gr (a parent may have many children).
const navRefLimit = 100

// navTarget is a resolved hop: the statement to run and its labels.
type navTarget struct {
	item  string // modal entry: orders.user_id, s.orders.(a, b)
	label string // tab label: → users.id=42
	sql   string
}

// resolveNav computes the hop(s) from cell (row, col) of a result: one
// target for gd, every referencing foreign key for gr. schema is the current
// schema (other schemas are qualified in the labels). Errors are user-facing.
//
// gd: the cell must come from a table column that belongs to a foreign key
// of that table. A single-column FK is preferred, else the first FK whose
// columns are all in the result (matched by table and column number, so
// aliases work); the values come from the current row.
//
// gr: the foreign keys that reference the table of the cell. When the
// cursor column is one of their referenced columns, only those FKs are
// kept; otherwise all of them. Each kept FK needs every referenced column
// in the result; NULL values are skipped.
func resolveNav(res *db.Result, info *db.SchemaInfo, schema string, row []string, col int, dir byte) ([]navTarget, error) {
	notColumn := errors.New(i18n.T("status.nav.notcolumn"))
	if res == nil || col < 0 || col >= len(res.Sources) || col >= len(row) {
		return nil, notColumn
	}
	src := res.Sources[col]
	if src.TableOID == 0 {
		return nil, notColumn
	}
	t, ok := res.Tables[src.TableOID]
	if !ok {
		return nil, notColumn
	}
	colName, ok := t.Column(src.AttNum)
	if !ok {
		return nil, notColumn
	}
	if info == nil {
		return nil, errors.New(i18n.T("status.nav.noschema"))
	}
	// index in the row of column name of the cell's table (-1: absent)
	index := func(name string) int {
		if name == colName {
			return col
		}
		for i, s := range res.Sources {
			if s.TableOID != src.TableOID || i >= len(row) {
				continue
			}
			if n, ok := t.Column(s.AttNum); ok && n == name {
				return i
			}
		}
		return -1
	}
	// values of the given columns in the row; missing names the first
	// absent column
	values := func(cols []string) (vals []string, missing string, null bool) {
		for _, c := range cols {
			i := index(c)
			if i < 0 {
				return nil, c, false
			}
			if row[i] == db.NullLiteral {
				null = true
			}
			vals = append(vals, row[i])
		}
		return vals, "", null
	}
	qualify := func(s, name string) string {
		if s != schema {
			return s + "." + name
		}
		return name
	}

	if dir == navDef {
		var cands []db.ForeignKey
		for _, fk := range info.FKs {
			if fk.Schema == t.Schema && fk.Table == t.Name && contains(fk.Columns, colName) {
				cands = append(cands, fk)
			}
		}
		if len(cands) == 0 {
			return nil, fmt.Errorf(i18n.T("status.nav.nofk"), colName)
		}
		pick := -1
		for i, fk := range cands {
			if len(fk.Columns) == 1 {
				pick = i
				break
			}
		}
		if pick < 0 {
			for i, fk := range cands {
				if _, missing, _ := values(fk.Columns); missing == "" {
					pick = i
					break
				}
			}
		}
		if pick < 0 {
			_, missing, _ := values(cands[0].Columns)
			return nil, fmt.Errorf(i18n.T("status.nav.fkmissing"), missing)
		}
		fk := cands[pick]
		vals, _, null := values(fk.Columns)
		if null {
			return nil, errors.New(i18n.T("status.nav.null"))
		}
		return []navTarget{{
			item:  qualify(fk.RefSchema, fk.RefTable) + "." + navCols(fk.RefColumns),
			label: "→ " + qualify(fk.RefSchema, fk.RefTable) + "." + navCols(fk.RefColumns) + "=" + navCols(vals),
			sql:   db.NavSQL(fk.RefSchema, fk.RefTable, fk.RefColumns, vals, 0),
		}}, nil
	}

	var refs, onCursor []db.ForeignKey
	for _, fk := range info.FKs {
		if fk.RefSchema == t.Schema && fk.RefTable == t.Name {
			refs = append(refs, fk)
			if contains(fk.RefColumns, colName) {
				onCursor = append(onCursor, fk)
			}
		}
	}
	if len(refs) == 0 {
		return nil, fmt.Errorf(i18n.T("status.nav.norefs"), qualify(t.Schema, t.Name))
	}
	if len(onCursor) > 0 {
		refs = onCursor
	}
	var out []navTarget
	seen := map[string]bool{}
	firstMissing, sawNull := "", false
	for _, fk := range refs {
		vals, missing, null := values(fk.RefColumns)
		switch {
		case missing != "":
			if firstMissing == "" {
				firstMissing = missing
			}
			continue
		case null:
			sawNull = true
			continue
		}
		sql := db.NavSQL(fk.Schema, fk.Table, fk.Columns, vals, navRefLimit)
		if seen[sql] { // two constraints on the same columns
			continue
		}
		seen[sql] = true
		item := qualify(fk.Schema, fk.Table) + "." + navCols(fk.Columns)
		out = append(out, navTarget{item: item, label: "← " + item + "=" + navCols(vals), sql: sql})
	}
	switch {
	case len(out) > 0:
		return out, nil
	case sawNull:
		return nil, errors.New(i18n.T("status.nav.null"))
	default:
		return nil, fmt.Errorf(i18n.T("status.nav.refmissing"), firstMissing)
	}
}

// navCols renders a column (or value) list: a, or (a, b) when composite.
func navCols(cols []string) string {
	if len(cols) == 1 {
		return cols[0]
	}
	return "(" + strings.Join(cols, ", ") + ")"
}

// navigate resolves gd / gr on the current cell, then runs the hop, or lets
// the user pick one when several foreign keys reference the row.
func (a *App) navigate(dir byte) (tea.Model, tea.Cmd) {
	targets, err := a.navTargets(dir)
	if err != nil {
		a.setErr(err.Error())
		return a, nil
	}
	if len(targets) == 1 {
		return a.runNav(targets[0])
	}
	items := make([]SelectItem, len(targets))
	for i, t := range targets {
		items[i] = SelectItem{Label: t.item, Value: t}
	}
	tab := a.tabs[a.curTab]
	tbl := tab.result.Tables[tab.result.Sources[a.res.CurCol()].TableOID]
	name := tbl.Name
	if tbl.Schema != a.schema {
		name = tbl.Schema + "." + name
	}
	a.openModal(purpNav, fmt.Sprintf(i18n.T("modal.nav.refs"), name), items)
	return a, nil
}

// navTargets resolves gd / gr on the current cell of the current tab.
func (a *App) navTargets(dir byte) ([]navTarget, error) {
	if a.curTab >= len(a.tabs) || a.tabs[a.curTab].res != a.res || a.tabs[a.curTab].result == nil ||
		len(a.res.Rows) == 0 {
		return nil, errors.New(i18n.T("status.nav.notcolumn"))
	}
	tab := a.tabs[a.curTab]
	if a.res.onDraft() {
		return nil, errors.New(i18n.T("status.nav.draft"))
	}
	if a.client == nil || tab.connName != a.connName || tab.database != a.database {
		return nil, errors.New(i18n.T("status.nav.otherdb"))
	}
	info := a.schemaInfo
	if !a.schemaInfoReady() {
		info = nil // reported once the cell is known to be a table column
	}
	// sorting (s / S) reorders Rows itself: the cursor row is the shown one
	row := a.res.Rows[a.res.CurRow()]
	return resolveNav(tab.result, info, a.schema, row, a.res.CurCol(), dir)
}

// runNav runs a hop; its result is appended as a new tab. It is a SELECT:
// the confirmation of destructive statements does not apply.
func (a *App) runNav(t navTarget) (tea.Model, tea.Cmd) {
	if a.client == nil {
		a.setErr(i18n.T("status.error.noconn"))
		return a, nil
	}
	a.setOK(i18n.T("status.executing.hint"))
	a.client.MaxRows = a.cfg.RowLimit()
	return a, navCmd(a.begin(), a.client, a.schema, t)
}

// navCmd runs the statement of a hop like a normal run (search_path,
// cancellation, connection loss) and marks the outcome to be appended.
func navCmd(ctx context.Context, client *db.Client, schema string, t navTarget) tea.Cmd {
	run := queryCmd(ctx, client, schema, t.sql, t.sql)
	return func() tea.Msg {
		msg := run().(queryDoneMsg)
		msg.append, msg.label = true, t.label
		return msg
	}
}
