package ui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/history"
	"github.com/Weldd2/pgak/internal/i18n"
	"github.com/Weldd2/pgak/internal/ui/editor"
	"github.com/Weldd2/pgak/internal/usage"
)

type Zone int

const (
	ZoneHeader Zone = iota
	ZoneEditor
	ZoneResults
	zoneCount
)

// modal purposes
const (
	purpHistory  = "history"
	purpQuick    = "quick"
	purpLanguage = "language"
	purpNav      = "nav" // gr: pick the foreign key to follow
)

// help overlay kinds (showHelp)
const (
	helpNone    = ""
	helpResults = "results"
	helpWindow  = "window"
)

type App struct {
	cfg  *config.Config
	hist *history.History

	client   *db.Client
	connName string
	database string
	schema   string

	databases []string
	schemas   []string

	// schemaInfo describes the current schema (tables, columns, foreign
	// keys); nil until loaded, reloaded on connection, schema change and
	// after DDL statements.
	schemaInfo *db.SchemaInfo
	usage      *usage.Store // table usage and pins; nil = not tracked
	compFlat   []string     // flat completion list of schemaInfo (tables, columns, keywords)

	zone      Zone // selected window
	focused   bool // false = window-selection mode, true = zone has focus
	headerSel int  // 0 connexion, 1 database, 2 schema

	ed  *editor.Editor
	res *Results // results of the current tab (an empty table before any run)

	tabs   []*resultTab // one tab per statement of the last run
	curTab int

	modal       *SelectModal
	modalPurp   string
	nav         *Navigator // connection → database → schema → table navigator (space)
	form        *ConnForm
	side        *QueryPanel // saved queries sidebar (ctrl+q); nil = closed
	sideFocus   bool        // the sidebar has the focus (it may be open without it)
	qform       *QueryForm  // saved query form, opened from the sidebar
	showHelp    string      // help overlay (?): helpNone, helpResults or helpWindow
	confirmQuit bool        // quit confirmation overlay (q)

	// destructive statements waiting for a confirmation (connections with
	// "confirm"): the script to run and the reasons shown in the overlay
	confirmSQL string
	confirmSrc string // the same script as typed (macro calls not expanded)
	lastSQL    string // last script sent to the server

	confirmDel *rowDelete // row waiting for a delete confirmation (dd)
	confirmWhy []string

	recent   []string                                         // connection names, last opened first
	connTest func(c config.Connection, password string) error // tests a connection before it is saved
	testSeq  int                                              // id of the running form test (stale results are dropped)

	initialConn string // --connection or restored session: connect at startup
	initialDB   string // database to open at startup (restored session)

	width, height int

	status    string
	statusErr bool
	busy      bool
	cancel    context.CancelFunc // cancels the running operation (busy)
	canceling bool               // cancel requested, waiting for the outcome
	txStatus  byte               // transaction state of the session (db.Tx*)
	resInfo   string             // "42 lignes · 12ms"
}

func NewApp(cfg *config.Config, hist *history.History) *App {
	a := &App{
		cfg:    cfg,
		hist:   hist,
		zone:   ZoneEditor,
		ed:     editor.New(),
		res:    NewResults(),
		schema: "public",
		connTest: func(c config.Connection, password string) error {
			return db.Test(context.Background(), c, password)
		},
	}
	a.ed.SetCompletionSource(a.completionSource)
	a.installMacros(a.ed)
	return a
}

// SetUsage sets the table usage store, fed by the executed statements. A
// nil store (the default) disables the tracking.
func (a *App) SetUsage(s *usage.Store) { a.usage = s }

// usageKey is the usage store key of the current database and schema.
func (a *App) usageKey() string { return usage.Key(a.database, a.schema) }

// SetInitialConnection makes the app connect to the named saved connection
// at startup (--connection) instead of opening the picker.
func (a *App) SetInitialConnection(name string) { a.initialConn = name }

// RestoreSession restores the last session (connection, database, schema,
// editor content). --connection, when set, keeps priority for the connection.
func (a *App) RestoreSession(s *config.Session) {
	if s == nil {
		return
	}
	a.recent = s.Recent
	if a.initialConn == "" && s.Connection != "" {
		if _, ok := a.cfg.Get(s.Connection); ok {
			a.initialConn = s.Connection
			a.initialDB = s.Database
		}
	}
	if s.Schema != "" {
		a.schema = s.Schema // kept after connect if still valid
	}
	if s.Query != "" {
		a.ed.SetValue(s.Query)
	}
}

// saveSession persists the current state for the next launch.
func (a *App) saveSession() {
	s := config.Session{
		Connection: a.connName,
		Database:   a.database,
		Schema:     a.schema,
		Query:      a.ed.Value(),
		Recent:     a.recent,
	}
	if err := s.Save(); err != nil {
		log.Printf("session: save: %v", err)
	}
}

// begin marks the app busy and returns the context of the operation that
// starts: esc / ctrl+c cancel it, every other key waits for its outcome.
func (a *App) begin() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	a.busy, a.canceling, a.cancel = true, false, cancel
	return ctx
}

// end is called with the outcome of the operation started by begin.
func (a *App) end() {
	if a.cancel != nil {
		a.cancel() // release the context
	}
	a.busy, a.canceling, a.cancel = false, false, nil
}

// errText is the user-facing message of a failed statement.
func errText(err error) string {
	switch {
	case db.IsCanceled(err):
		return i18n.T("status.canceled")
	case errors.Is(err, db.ErrConnLost):
		return fmt.Sprintf(i18n.T("status.error.connlost"), err.Error())
	}
	return err.Error()
}

func (a *App) quit() (tea.Model, tea.Cmd) {
	a.saveSession()
	return a, tea.Quit
}

func (a *App) Init() tea.Cmd {
	// First launch: ask for language
	if a.cfg.Language == "" {
		a.openLanguageModal()
		return nil
	}

	// --connection or restored session: connect right away
	if a.initialConn != "" {
		if c, ok := a.cfg.Get(a.initialConn); ok {
			a.setOK(fmt.Sprintf(i18n.T("status.connecting"), c.Name))
			return connectCmd(a.begin(), c, a.initialDB)
		}
		a.setErr(fmt.Sprintf(i18n.T("status.error.unknown"), a.initialConn))
	}
	// open the navigator on the connections right away (or the form if
	// none is saved)
	if len(a.cfg.Connections) == 0 {
		a.form = NewConnForm(nil)
		return nil
	}
	return a.openNavigator(lvlConn, "")
}

// ---------------------------------------------------------------- update

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		a.layout()
		return a, nil

	case connectedMsg:
		a.end()
		var pending *navPending // what the navigator was waiting for
		if a.nav != nil {
			pending, a.nav.pending = a.nav.pending, nil
		}
		if msg.err != nil {
			a.setErr(fmt.Sprintf(i18n.T("status.error.connect"), msg.connName, errText(msg.err)))
			switch {
			case a.nav != nil: // it stays where it was, on the failing entry
				a.navConnected(pending, false)
			case a.client == nil && a.modal == nil && a.form == nil && len(a.cfg.Connections) > 0:
				// not connected to anything: the navigator on the failing
				// connection, so it can be edited (e) or another one chosen
				a.openNavigator(lvlConn, "")
				a.navSelect(msg.connName)
			}
			return a, nil
		}
		if a.client != nil {
			a.client.Close(context.Background())
		}
		a.client = msg.client
		a.schemaInfo = nil // another database: reloaded below
		a.txStatus = db.TxIdle
		a.connName = msg.connName
		a.database = msg.client.Database
		a.databases = msg.databases
		a.schemas = msg.schemas
		if !contains(a.schemas, a.schema) {
			if contains(a.schemas, "public") {
				a.schema = "public"
			} else if len(a.schemas) > 0 {
				a.schema = a.schemas[0]
			}
		}
		a.updateBanner()
		a.setOK(fmt.Sprintf(i18n.T("status.connected"), msg.connName, a.database))
		a.touchRecent(msg.connName)
		a.saveSession()
		if a.nav != nil {
			a.navConnected(pending, true)
			return a, tea.Batch(completionsCmd(a.client, a.schema), a.navNeeds())
		}
		return a, completionsCmd(a.client, a.schema)

	case connTestMsg:
		if a.form == nil || !a.form.Testing || msg.seq != a.testSeq {
			return a, nil // form closed or test canceled meanwhile
		}
		a.form.Testing = false
		if msg.err != nil {
			a.form.Err = fmt.Sprintf(i18n.T("form.error.test"), msg.err.Error())
			return a, nil
		}
		a.form = nil
		return a.saveConnection(msg.res)

	case completionsMsg:
		if msg.err != nil {
			log.Printf("completion: %v", msg.err)
			return a, nil
		}
		if msg.info.Schema != a.schema {
			return a, nil // the schema changed meanwhile: its own load is on the way
		}
		a.applySchemaInfo(msg.info)
		return a, nil

	case navSchemaMsg:
		return a.navSchemaLoaded(msg)

	case queryDoneMsg:
		a.end()
		a.txStatus = msg.tx
		if msg.err != nil {
			a.setErr(errText(msg.err))
			return a, nil
		}
		// a single failing statement: keep the previous results and the focus
		if len(msg.results) == 1 && msg.results[0].err != nil {
			a.setErr(errText(msg.results[0].err))
			return a, nil
		}
		if msg.append {
			return a.appendTab(msg)
		}
		a.tabs = a.tabs[:0]
		firstErr, nErr := -1, 0
		for i, r := range msg.results {
			t := a.newResultTab(r)
			if t.err {
				nErr++
				if firstErr < 0 {
					firstErr = i
				}
			}
			a.tabs = append(a.tabs, t)
		}
		switch {
		case nErr > 0:
			a.setErr(fmt.Sprintf(i18n.T("status.executed.errors"), nErr, len(msg.results)))
		case len(msg.results) > 1:
			a.setOK(fmt.Sprintf(i18n.T("status.executed.multi"), len(msg.results)))
		default:
			a.setOK(i18n.T("status.executed"))
		}
		if nErr < len(msg.results) {
			a.hist.Add(msg.query, a.connName, a.database)
			_ = a.hist.Save()
		}
		a.recordUsage(msg.results)
		a.zone = ZoneResults
		a.focused = true
		a.selectTab(maxInt(firstErr, 0)) // also calls layout()
		if a.client != nil && ranDDL(msg.results) {
			return a, completionsCmd(a.client, a.schema) // tables or columns may have changed
		}
		return a, nil

	case cellUpdatedMsg:
		a.end()
		if msg.err != nil {
			a.setErr(fmt.Sprintf(i18n.T("status.error.cell"), errText(msg.err)))
			return a, nil
		}
		// refresh every displayed row of that record (joins may repeat it)
		for i := range msg.tab.res.Rows {
			if msg.tab.res.rowHasKey(i, msg.keyCols, msg.keyVals) {
				msg.tab.res.SetCell(i, msg.col, msg.value)
			}
		}
		a.setOK(fmt.Sprintf(i18n.T("status.cell.updated"), msg.column, msg.value))
		return a, nil

	case rowInsertedMsg:
		a.end()
		if msg.err != nil { // the draft stays, to be fixed and retried
			a.setErr(fmt.Sprintf(i18n.T("status.error.row"), errText(msg.err)))
			return a, nil
		}
		msg.tab.res.CommitDraft(msg.stored)
		a.setOK(fmt.Sprintf(i18n.T("status.row.inserted"), msg.table))
		return a, nil

	case rowDeletedMsg:
		a.end()
		if msg.err != nil {
			a.setErr(fmt.Sprintf(i18n.T("status.error.rowdelete"), errText(msg.err)))
			return a, nil
		}
		msg.del.tab.res.RemoveRows(msg.del.keyCols, msg.del.keyVals)
		a.setOK(fmt.Sprintf(i18n.T("status.row.deleted"), msg.n, msg.del.target.Table))
		return a, nil

	case editorFinishedMsg:
		if msg.err != nil {
			a.setErr(fmt.Sprintf(i18n.T("status.error.editor"), msg.err))
			return a, nil
		}
		// reload the config edited externally (connections, language)
		if cfg, err := config.Load(); err == nil {
			*a.cfg = *cfg
			if a.cfg.Language != "" {
				i18n.SetLanguage(a.cfg.Language)
			}
		}
		a.setOK(i18n.T("status.configreloaded"))
		a.checkQueries() // saved queries written by hand
		return a, nil

	case tea.KeyMsg:
		return a.handleKey(msg)
	}
	return a, nil
}

// applySchemaInfo caches the description of the current schema and feeds
// the editor completion with it.
func (a *App) applySchemaInfo(info *db.SchemaInfo) {
	a.schemaInfo = info
	cols := info.ColumnNames()
	a.compFlat = buildCompletions(info.Tables, cols)
	a.ed.SetCompletions(a.compFlat)
	a.ed.SetTableColumns(cols)
}

// newResultTab builds the tab of one statement of a run.
func (a *App) newResultTab(r stmtResult) *resultTab {
	t := &resultTab{sql: r.sql, label: tabLabel(r.sql), res: NewResults(),
		result: r.res, connName: a.connName, database: a.database}
	t.res.CanEdit = canEditFunc(r.res)
	if r.res != nil {
		t.res.InsertSQL = r.res.InsertSQL
	}
	if r.err != nil {
		t.err = true
		t.res.SetError(errText(r.err))
		t.info = i18n.T("results.info.error")
		return t
	}
	t.res.SetData(r.res.Columns, r.res.Rows)
	t.info = fmt.Sprintf(i18n.T("results.info.rows"), len(r.res.Rows), r.res.Duration.Round(time.Millisecond))
	switch {
	case r.res.Truncated:
		t.info = fmt.Sprintf(i18n.T("results.info.truncated"), len(r.res.Rows), r.res.Duration.Round(time.Millisecond))
	case !r.res.IsSelect:
		t.info = fmt.Sprintf(i18n.T("results.info.affected"), r.res.Affected, r.res.Duration.Round(time.Millisecond))
	}
	return t
}

// appendTab adds the result of a foreign key hop (gd / gr) after the
// existing tabs and selects it. A failure never gets here: like any single
// failing statement, it is reported in the status bar and the tabs stay.
// The editor and the history are left alone.
func (a *App) appendTab(msg queryDoneMsg) (tea.Model, tea.Cmd) {
	if len(msg.results) == 0 { // canceled before the statement ran
		a.setOK(i18n.T("status.canceled"))
		return a, nil
	}
	t := a.newResultTab(msg.results[0])
	if msg.label != "" {
		t.label = tabLabel(msg.label)
	}
	a.tabs = append(a.tabs, t)
	a.setOK(i18n.T("status.nav.opened"))
	a.recordUsage(msg.results[:1])
	a.zone = ZoneResults
	a.focused = true
	a.selectTab(len(a.tabs) - 1)
	return a, nil
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func (a *App) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// ----- an operation is running: esc / ctrl+c cancel it (a second ctrl+c
	// quits), the other keys wait — the connection runs one statement at a time
	if a.busy {
		switch key {
		case "ctrl+c", "esc":
			if a.cancel != nil && !a.canceling {
				a.canceling = true
				a.cancel()
				a.setOK(i18n.T("status.canceling"))
				return a, nil
			}
			if key == "ctrl+c" {
				return a.quit()
			}
		}
		return a, nil
	}

	if key == "ctrl+c" {
		return a.quit()
	}

	// ----- quit confirmation overlay (q): ↵/y confirm, esc/n cancel
	if a.confirmQuit {
		switch key {
		case "y", "Y", "enter":
			return a.quit()
		case "n", "N", "esc", "q":
			a.confirmQuit = false
		}
		return a, nil
	}

	// ----- destructive statement confirmation: only y runs it
	if a.confirmSQL != "" {
		sql, src := a.confirmSQL, a.confirmSrc
		a.confirmSQL, a.confirmSrc, a.confirmWhy = "", "", nil
		if key == "y" || key == "Y" {
			return a.start(sql, src)
		}
		a.setOK(i18n.T("status.notrun"))
		return a, nil
	}

	// ----- row delete confirmation: only y deletes
	if a.confirmDel != nil {
		d := a.confirmDel
		a.confirmDel = nil
		if key == "y" || key == "Y" {
			a.setOK(i18n.T("status.row.deleting"))
			return a, deleteRowCmd(a.begin(), a.client, d)
		}
		a.setOK(i18n.T("status.notrun"))
		return a, nil
	}

	// ----- help overlay: any key closes it
	if a.showHelp != helpNone {
		a.showHelp = helpNone
		return a, nil
	}

	// ----- form modal
	if a.form != nil {
		if res := a.form.Update(msg); res != nil {
			if !res.Canceled {
				// mandatory test: the form stays open until it passes
				a.form.Testing = true
				return a, a.connTestCmd(res)
			}
			a.form = nil
			switch {
			case a.nav != nil: // opened from the navigator: back to it
				a.navSelect("")
			case a.client == nil && a.modal == nil && len(a.cfg.Connections) > 0:
				return a, a.openNavigator(lvlConn, "")
			}
		}
		return a, nil
	}

	// ----- saved query form
	if a.qform != nil {
		if res := a.qform.Update(msg); res != nil {
			a.queryFormDone(res)
		}
		return a, nil
	}

	// ----- select modal
	if a.modal != nil {
		if res := a.modal.Update(msg); res != nil {
			return a.handleModalResult(res)
		}
		return a, nil
	}

	// ----- navigator (space)
	if a.nav != nil {
		return a.navKey(msg)
	}

	// ----- global keys
	switch key {
	case "ctrl+e", "f5":
		// in visual mode, the selection is what runs
		if a.focused && a.zone == ZoneEditor {
			if sel, ok := a.ed.Selection(); ok {
				return a.execute(sel)
			}
		}
		return a.runQuery()
	case "ctrl+x", "f6":
		return a.runCurrent()
	case "ctrl+p":
		// with the completion popup open, ctrl+p cycles the suggestions
		compNav := a.focused && a.zone == ZoneEditor && a.ed.CompletionActive()
		if !compNav && (a.zone == ZoneEditor || a.zone == ZoneHeader) {
			a.openHistoryModal()
			return a, nil
		}
	case "ctrl+t":
		a.openQuickActions()
		return a, nil
	case "ctrl+o":
		return a.openConfigEditor()
	case "ctrl+q":
		a.toggleSide()
		return a, nil
	case "ctrl+j":
		a.setZone((a.zone + 1) % zoneCount)
		return a, nil
	case "ctrl+k":
		a.setZone((a.zone + zoneCount - 1) % zoneCount)
		return a, nil
	case "tab", "shift+tab":
		inInsert := a.focused && a.zone == ZoneEditor && a.ed.Typing()
		if !inInsert {
			if key == "tab" {
				a.setZone((a.zone + 1) % zoneCount)
			} else {
				a.setZone((a.zone + zoneCount - 1) % zoneCount)
			}
			return a, nil
		}
	}

	// ----- saved queries sidebar: it has the keys while it has the focus
	// (the global ones above still work, and tab goes back to the zones)
	if a.side != nil && a.sideFocus {
		return a.sideKey(msg)
	}

	// ----- header: never takes the focus. It has no vertical action, so h/l
	// pick connection / database / schema right away and ↵ opens the
	// navigator on that level. space opens it too, as in window-selection
	// mode.
	if a.zone == ZoneHeader {
		switch key {
		case "j", "down", "2":
			a.leaveHeader(ZoneEditor)
		case "G", "3":
			a.leaveHeader(ZoneResults)
		case "?":
			a.showHelp = helpWindow
		case "q":
			a.confirmQuit = true
		case "Q":
			return a.quit()
		case " ", "space":
			return a, a.openNavigator(lvlTable, "")
		case "@":
			a.toggleSide()
		default:
			return a, a.handleHeaderKey(key)
		}
		return a, nil
	}

	// ----- window-selection mode: hjkl move, enter focuses
	if !a.focused {
		switch key {
		case "enter", "i":
			a.setFocused(true)
		case " ", "space":
			return a, a.openNavigator(lvlTable, "")
		case "@":
			a.toggleSide()
		case "j", "l", "down", "right":
			if a.zone < ZoneResults {
				a.setZone(a.zone + 1)
			}
		case "k", "h", "up", "left":
			if a.zone > ZoneHeader {
				a.setZone(a.zone - 1)
			}
		case "g", "1":
			a.setZone(ZoneHeader)
		case "G", "3":
			a.setZone(ZoneResults)
		case "2":
			a.setZone(ZoneEditor)
		case "?":
			a.showHelp = helpWindow
		case "q":
			a.confirmQuit = true
		case "Q":
			return a.quit()
		}
		return a, nil
	}

	// ----- focused zone: space opens the navigator when nothing is pending
	if isSpace(key) && a.canOpenNavigator() {
		return a, a.openNavigator(lvlTable, "")
	}

	// ----- focused zone: esc (in normal mode) returns to window selection
	if key == "esc" {
		switch a.zone {
		case ZoneEditor:
			if a.ed.Mode() == editor.Normal && a.ed.PendingKeys() == "" {
				a.setFocused(false)
				return a, nil
			}
		case ZoneResults:
			if a.resIdle() && a.res.HasDraft() { // esc first discards the draft row
				a.res.DiscardDraft()
				a.setOK(i18n.T("status.row.discarded"))
				return a, nil
			}
			if a.resIdle() {
				a.setFocused(false)
				return a, nil
			}
		}
	}

	// q quits from the results zone (vim-ish habit) — Q skips confirmation
	if key == "q" && a.zone == ZoneResults && a.resIdle() {
		a.confirmQuit = true
		return a, nil
	}
	if key == "Q" && a.zone == ZoneResults && a.resIdle() {
		return a.quit()
	}

	// ? shows the results help (navigation + copy)
	if key == "?" && a.zone == ZoneResults && a.resIdle() {
		a.showHelp = helpResults
		return a, nil
	}

	// H / L switch between result tabs
	if a.zone == ZoneResults && a.resIdle() {
		switch key {
		case "H":
			a.prevTab()
			return a, nil
		case "L":
			a.nextTab()
			return a, nil
		}
	}

	// ----- zone dispatch
	switch a.zone {
	case ZoneEditor:
		a.ed.Update(msg)
	case ZoneResults:
		a.res.Update(msg)
		if a.res.Status != "" {
			a.setOK(a.res.Status)
		}
		if e := a.res.TakeEdit(); e != nil {
			return a.applyCellEdit(e)
		}
		if act := a.res.TakeRowAction(); act != RowNone {
			return a.applyRowAction(act)
		}
		if f := a.res.TakeExport(); f != "" {
			a.exportResults(f)
		}
		if dir := a.res.TakeNav(); dir != 0 {
			return a.navigate(dir)
		}
	}
	return a, nil
}

// resIdle reports whether the results zone is in plain normal mode (no
// pending keys, no search prompt, no cell editor).
func (a *App) resIdle() bool {
	return a.res.PendingKeys() == "" && !a.res.Editing() && !a.res.Detail()
}

func (a *App) setZone(z Zone) {
	a.res.CancelEdit()
	a.sideFocus = false
	a.zone = z
	a.layout()
}

// leaveHeader moves from the header to another zone, back in
// window-selection mode (the header itself never holds the focus).
func (a *App) leaveHeader(z Zone) {
	a.focused = false
	a.setZone(z)
}

func (a *App) setFocused(b bool) {
	a.res.CancelEdit()
	a.sideFocus = false
	a.focused = b
	a.layout()
}

func (a *App) handleHeaderKey(key string) tea.Cmd {
	switch key {
	case "h", "left", "b":
		if a.headerSel > 0 {
			a.headerSel--
		}
	case "l", "right", "w":
		if a.headerSel < 2 {
			a.headerSel++
		}
	case "0":
		a.headerSel = 0
	case "$":
		a.headerSel = 2
	case "enter", "i": // the navigator on that level, on the current entry
		return a.openNavigator([]navLevel{lvlConn, lvlDB, lvlSchema}[a.headerSel], "")
	}
	return nil
}

// ------------------------------------------------------------- run query

// runQuery runs the whole editor content.
func (a *App) runQuery() (tea.Model, tea.Cmd) {
	return a.execute(a.ed.Value())
}

// runCurrent runs the visual selection, or else the statement under the
// cursor.
func (a *App) runCurrent() (tea.Model, tea.Cmd) {
	if sel, ok := a.ed.Selection(); ok {
		return a.execute(sel)
	}
	return a.execute(db.StatementAt(a.ed.Value(), a.ed.Offset()))
}

// execute runs a script on the connection, its macro calls (@name(args))
// replaced by their SQL. On a connection with "confirm", destructive
// statements first ask for a confirmation. The history keeps the script as
// typed.
func (a *App) execute(src string) (tea.Model, tea.Cmd) {
	if a.client == nil {
		a.setErr(i18n.T("status.error.noconn"))
		return a, nil
	}
	src = strings.TrimSpace(src)
	sql, err := a.expandMacros(src)
	if err != nil {
		a.setErr(macroErrText(err))
		return a, nil
	}
	if sql = strings.TrimSpace(sql); sql == "" {
		a.setErr(i18n.T("status.error.emptyquery"))
		return a, nil
	}
	if c, ok := a.cfg.Get(a.connName); ok && c.Confirm {
		var why []string
		for _, st := range db.SplitStatements(sql) {
			if d := db.Danger(st); d != "" {
				why = append(why, d+" — "+tabLabel(st))
			}
		}
		if len(why) > 0 {
			a.confirmSQL, a.confirmSrc, a.confirmWhy = sql, src, why
			return a, nil
		}
	}
	return a.start(sql, src)
}

// start sends a script to the server; src is the same script as typed,
// kept by the history.
func (a *App) start(sql, src string) (tea.Model, tea.Cmd) {
	a.lastSQL = sql
	a.setOK(i18n.T("status.executing.hint"))
	a.client.MaxRows = a.cfg.RowLimit()
	return a, queryCmd(a.begin(), a.client, a.schema, sql, src)
}

func (a *App) runSQL(sql string) (tea.Model, tea.Cmd) {
	a.ed.SetValue(sql)
	return a.runQuery()
}

// ---------------------------------------------------------------- status

func (a *App) setOK(s string)  { a.status, a.statusErr = s, false }
func (a *App) setErr(s string) { a.status, a.statusErr = s, true }

// updateBanner reflects the implicit search_path in the editor header line.
func (a *App) updateBanner() {
	if a.client == nil || a.schema == "" {
		a.ed.SetBanner("")
		return
	}
	a.ed.SetBanner(fmt.Sprintf(i18n.T("editor.banner"), a.schema))
}

// recordUsage counts a use of every table of the current schema named by
// the successful statements of a run, then saves the usage store once.
// Names are checked against the schema cache: nothing is recorded before
// it is loaded.
func (a *App) recordUsage(results []stmtResult) {
	if a.usage == nil || a.schemaInfo == nil || a.schemaInfo.Schema != a.schema {
		return
	}
	keep := func(ref db.TableRef) (string, bool) {
		if ref.Schema != "" && ref.Schema != a.schema {
			return "", false
		}
		return a.schemaInfo.Table(ref.Name)
	}
	now := time.Now()
	n := 0
	for _, r := range results {
		if r.err == nil {
			n += a.usage.HitStatement(a.usageKey(), r.sql, now, keep)
		}
	}
	if n > 0 {
		if err := a.usage.Save(); err != nil {
			log.Printf("usage: %v", err)
		}
	}
}

// ranDDL reports whether a successful statement of a run may have changed
// the schema (CREATE, ALTER, DROP).
func ranDDL(results []stmtResult) bool {
	for _, r := range results {
		if r.err == nil && db.IsDDL(r.sql) {
			return true
		}
	}
	return false
}
