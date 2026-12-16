package ui

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/i18n"
)

// Pickers (connections, databases, schemas, history, quick actions) and what
// their choices do.

func (a *App) openModal(purpose, title string, items []SelectItem) {
	m := NewSelectModal(title, items)
	m.SetSize(a.modalWidth(), a.modalHeight())
	a.modal = m
	a.modalPurp = purpose
}

// modalWidth is the inner width of the modal box.
func (a *App) modalWidth() int { return clampInt(a.width-20, 30, 90) }

func (a *App) modalHeight() int { return clampInt(a.height-8, 8, 24) }

func (a *App) openHistoryModal() {
	items := make([]SelectItem, 0, len(a.hist.Entries))
	for _, e := range a.hist.Entries {
		label := strings.Join(strings.Fields(e.Query), " ")
		items = append(items, SelectItem{
			Label: label,
			Desc:  e.Connection + "/" + e.Database,
			Value: e.Query,
		})
	}
	a.openModal(purpHistory, i18n.T("modal.history"), items)
}

func (a *App) openLanguageModal() {
	items := []SelectItem{
		{Label: i18n.T("language.english"), Desc: "English", Value: "en"},
		{Label: i18n.T("language.french"), Desc: "Français", Value: "fr"},
	}
	a.openModal(purpLanguage, i18n.T("language.select"), items)
}

func (a *App) openQuickActions() {
	items := []SelectItem{
		{Label: i18n.T("quickaction.tablesearch"), Desc: i18n.T("quickaction.tablesearch.desc"), Value: "table:select"},
		{Label: i18n.T("quickaction.columns"), Desc: i18n.T("quickaction.columns.desc"), Value: "table:columns"},
		{Label: i18n.T("quickaction.count"), Desc: i18n.T("quickaction.count.desc"), Value: "table:count"},
		{Label: i18n.T("quickaction.indexes"), Desc: i18n.T("quickaction.indexes.desc"), Value: "table:indexes"},
		{Label: i18n.T("quickaction.listtables"), Desc: fmt.Sprintf(i18n.T("quickaction.listtables.desc"), a.schema), Value: "sql:tables"},
		{Label: i18n.T("quickaction.sizes"), Desc: i18n.T("quickaction.sizes.desc"), Value: "sql:sizes"},
		{Label: i18n.T("quickaction.activity"), Desc: i18n.T("quickaction.activity.desc"), Value: "sql:activity"},
		{Label: i18n.T("quickaction.slow"), Desc: i18n.T("quickaction.slow.desc"), Value: "sql:slow"},
		{Label: i18n.T("quickaction.explain"), Desc: i18n.T("quickaction.explain.desc"), Value: "explain"},
		{Label: i18n.T("quickaction.explainanalyze"), Desc: i18n.T("quickaction.explainanalyze.desc"), Value: "explain:analyze"},
		{Label: i18n.T("quickaction.language"), Desc: i18n.T("quickaction.language.desc"), Value: "language"},
		{Label: i18n.T("quickaction.configlocation"), Desc: fmt.Sprintf(i18n.T("quickaction.configlocation.desc"), configPathHint()), Value: "config:location"},
		{Label: i18n.T("quickaction.editconfig"), Desc: i18n.T("quickaction.editconfig.desc"), Value: "config:edit"},
		{Label: i18n.T("quickaction.editconns"), Desc: fmt.Sprintf(i18n.T("quickaction.editconns.desc"), configPathHint()), Value: "connections"},
	}
	a.openModal(purpQuick, i18n.T("modal.quickactions"), items)
}

// openConfigEditor suspends the TUI and opens the config file in $EDITOR
// (then $VISUAL, then vi). The config is reloaded when the editor exits.
func (a *App) openConfigEditor() (tea.Model, tea.Cmd) {
	p, err := config.Path()
	if err != nil {
		a.setErr(fmt.Sprintf(i18n.T("status.error.editor"), err))
		return a, nil
	}
	ed := os.Getenv("EDITOR")
	if ed == "" {
		ed = os.Getenv("VISUAL")
	}
	if ed == "" {
		ed = "vi"
	}
	c := exec.Command(ed, p)
	return a, tea.ExecProcess(c, func(err error) tea.Msg {
		return editorFinishedMsg{err: err}
	})
}

func configPathHint() string {
	p, err := config.Path()
	if err != nil {
		return ""
	}
	return p
}

func (a *App) handleModalResult(res *SelectResult) (tea.Model, tea.Cmd) {
	purpose := a.modalPurp
	a.modal = nil
	a.modalPurp = ""

	if res.Canceled {
		return a, nil
	}

	switch purpose {
	case purpNav:
		if res.HasItem {
			return a.runNav(res.Item.Value.(navTarget))
		}

	case purpHistory:
		if res.HasItem {
			a.ed.SetValue(res.Item.Value.(string))
			a.zone = ZoneEditor
			a.setFocused(true)
		}

	case purpQuick:
		if res.HasItem {
			return a.handleQuickAction(res.Item.Value.(string))
		}

	case purpLanguage:
		if res.HasItem {
			lang := res.Item.Value.(string)
			i18n.SetLanguage(lang)
			a.cfg.Language = lang
			if err := a.cfg.Save(); err != nil {
				a.setErr(fmt.Sprintf(i18n.T("status.error.configsave"), err.Error()))
			} else {
				a.setOK(i18n.T("language.changed"))
			}
			// first launch: on to the connections (the form when there is none)
			if a.client == nil && a.modal == nil && a.form == nil && a.nav == nil {
				if len(a.cfg.Connections) == 0 {
					a.form = NewConnForm(nil)
				} else {
					a.openNavigator(lvlConn, "")
				}
			}
		}
	}
	return a, nil
}

func (a *App) handleQuickAction(action string) (tea.Model, tea.Cmd) {
	switch action {
	case "connections":
		return a, a.openNavigator(lvlConn, "")
	case "language":
		a.openLanguageModal()
		return a, nil
	case "config:location":
		if p := configPathHint(); p != "" {
			a.setOK(fmt.Sprintf(i18n.T("quickaction.configlocation.desc"), p))
		}
		return a, nil
	case "config:edit":
		return a.openConfigEditor()
	}
	if strings.HasPrefix(action, "table:") { // the navigator on the tables, l / ↵ = that action
		return a, a.openNavigator(lvlTable, strings.TrimPrefix(action, "table:"))
	}
	if a.client == nil {
		a.setErr(i18n.T("status.error.connectfirst"))
		return a, nil
	}
	switch action {
	case "explain", "explain:analyze":
		// the plan of the selection, or of the statement under the cursor;
		// the editor content is left as it is
		stmt, ok := a.ed.Selection()
		if !ok {
			stmt = db.StatementAt(a.ed.Value(), a.ed.Offset())
		}
		stmt = strings.TrimSpace(stmt)
		switch {
		case stmt == "":
			a.setErr(i18n.T("status.error.emptyquery"))
			return a, nil
		case action == "explain":
			return a.execute("EXPLAIN " + stmt)
		case !a.readsOnly(stmt): // ANALYZE really runs the statement
			a.setErr(i18n.T("status.error.explainwrite"))
			return a, nil
		}
		return a.execute("EXPLAIN (ANALYZE, BUFFERS) " + stmt)
	case "sql:tables":
		return a.runSQL(fmt.Sprintf(
			`SELECT table_name, table_type
FROM information_schema.tables
WHERE table_schema = '%s'
ORDER BY table_name`, a.schema))
	case "sql:sizes":
		return a.runSQL(fmt.Sprintf(
			`SELECT relname AS table,
       pg_size_pretty(pg_total_relation_size(c.oid)) AS total_size,
       pg_size_pretty(pg_relation_size(c.oid)) AS table_size
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = '%s' AND c.relkind = 'r'
ORDER BY pg_total_relation_size(c.oid) DESC`, a.schema))
	case "sql:activity":
		return a.runSQL(
			`SELECT pid, usename, datname, state, query_start, left(query, 80) AS query
FROM pg_stat_activity
WHERE state IS NOT NULL
ORDER BY query_start`)
	case "sql:slow":
		return a.runSQL(
			`SELECT pid, usename, now() - query_start AS duration, left(query, 100) AS query
FROM pg_stat_activity
WHERE state = 'active' AND now() - query_start > interval '5 seconds'
ORDER BY duration DESC`)
	}
	return a, nil
}

// readsOnly is db.ReadsOnly on a statement whose macro calls are expanded.
func (a *App) readsOnly(stmt string) bool {
	if sql, err := a.expandMacros(stmt); err == nil {
		stmt = sql
	}
	return db.ReadsOnly(stmt)
}

// qformWidth / qformHeight are the inner size of the saved query form: it
// holds a SQL editor, so it is larger than the other modals.
func (a *App) qformWidth() int { return clampInt(a.width-10, 30, 110) }

func (a *App) qformHeight() int { return clampInt(a.height-6, 14, 36) }

// ---------------------------------------------------------- table actions

// Table action keys of the navigator and the handleTablePicked action they
// run. l / ↵ runs the default action the navigator was opened with.
var tableKeyActions = map[string]string{"c": "columns", "n": "count", "x": "indexes"}

// schemaInfoReady reports whether the schema cache describes the current
// schema.
func (a *App) schemaInfoReady() bool {
	return a.schemaInfo != nil && a.schemaInfo.Schema == a.schema
}

func tableActionLabel(action string) string {
	switch action {
	case "columns", "count", "indexes":
		return i18n.T("tables.action." + action)
	}
	return i18n.T("tables.action.select")
}

// hitTable records a use of a table of the current schema.
func (a *App) hitTable(table string) {
	if a.usage == nil {
		return
	}
	a.usage.Hit(a.usageKey(), table, time.Now())
	a.saveUsage()
}

func (a *App) saveUsage() {
	if a.usage == nil {
		return
	}
	if err := a.usage.Save(); err != nil {
		log.Printf("usage: %v", err)
	}
}

// tablePreview describes a table from a schema description (no query):
// one line per column (name, type, PK, NOT NULL, → referenced column), then
// the foreign keys pointing to it.
func tablePreview(info *db.SchemaInfo, table string) string {
	if info == nil {
		return i18n.T("tables.preview.none")
	}
	cols := info.Columns(table)
	if t, ok := info.Table(table); ok {
		table = t
	}
	qualify := func(schema, name string) string {
		if schema != info.Schema {
			return schema + "." + name
		}
		return name
	}

	nameW, typeW := 0, 0
	for _, c := range cols {
		nameW = maxInt(nameW, runewidth.StringWidth(c.Name))
		typeW = maxInt(typeW, runewidth.StringWidth(c.Type))
	}
	lines := []string{fmt.Sprintf(i18n.T("tables.preview.columns"), len(cols))}
	for _, c := range cols {
		var marks []string
		if c.PK {
			marks = append(marks, "PK")
		}
		if c.NotNull {
			marks = append(marks, "NOT NULL")
		}
		for _, fk := range info.FKs {
			if fk.Schema != info.Schema || fk.Table != table {
				continue
			}
			for i, col := range fk.Columns {
				if col == c.Name && i < len(fk.RefColumns) {
					marks = append(marks, "→ "+qualify(fk.RefSchema, fk.RefTable)+"."+fk.RefColumns[i])
				}
			}
		}
		line := padCell(c.Name, nameW) + "  " + padCell(c.Type, typeW)
		if len(marks) > 0 {
			line += "  " + strings.Join(marks, " ")
		}
		lines = append(lines, strings.TrimRight(line, " "))
	}

	var refs []string
	for _, fk := range info.FKs {
		if fk.RefSchema != info.Schema || fk.RefTable != table {
			continue
		}
		cols := strings.Join(fk.Columns, ", ")
		if len(fk.Columns) > 1 {
			cols = "(" + cols + ")"
		}
		refs = append(refs, qualify(fk.Schema, fk.Table)+"."+cols)
	}
	if len(refs) > 0 {
		lines = append(lines, "", i18n.T("tables.preview.refby"))
		for _, r := range refs {
			lines = append(lines, "  "+r)
		}
	}
	return strings.Join(lines, "\n")
}

// handleTablePicked builds and runs the SQL of a table action. select and
// count name the table, so the run itself counts a use (recordUsage); the
// catalog queries of columns and indexes do not, so the use is recorded
// here — as for every action while the schema cache is not loaded.
func (a *App) handleTablePicked(action, table string) (tea.Model, tea.Cmd) {
	qualified := db.QuoteIdent(a.schema) + "." + db.QuoteIdent(table)
	if action == "columns" || action == "indexes" || !a.schemaInfoReady() {
		a.hitTable(table)
	}
	switch action {
	case "columns":
		return a.runSQL(db.ColumnsQuery(a.schema, table))
	case "count":
		return a.runSQL("SELECT count(*) FROM " + qualified)
	case "indexes":
		return a.runSQL(db.IndexesQuery(a.schema, table))
	default: // select
		return a.runSQL("SELECT *\nFROM " + qualified + "\nLIMIT 100")
	}
}
