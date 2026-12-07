package ui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/history"
	"github.com/Weldd2/pgak/internal/i18n"
	"github.com/Weldd2/pgak/internal/ui/editor"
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
	purpConn     = "conn"
	purpDB       = "db"
	purpSchema   = "schema"
	purpHistory  = "history"
	purpQuick    = "quick"
	purpTable    = "table"
	purpLanguage = "language"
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

	zone      Zone // selected window
	focused   bool // false = window-selection mode, true = zone has focus
	headerSel int  // 0 connexion, 1 database, 2 schema

	ed  *editor.Editor
	res *Results // results of the current tab (an empty table before any run)

	tabs   []*resultTab // one tab per statement of the last run
	curTab int

	modal       *SelectModal
	modalPurp   string
	tableAction string // pending quick action needing a table
	form        *ConnForm
	showHelp    string // help overlay (?): helpNone, helpResults or helpWindow
	confirmQuit bool   // quit confirmation overlay (q)

	recent   []string                                         // connection names, last opened first
	connTest func(c config.Connection, password string) error // tests a connection before it is saved
	testSeq  int                                              // id of the running form test (stale results are dropped)

	initialConn string // --connexion or restored session: connect at startup
	initialDB   string // database to open at startup (restored session)

	width, height int

	status    string
	statusErr bool
	busy      bool
	resInfo   string // "42 lignes · 12ms"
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
	return a
}

// SetInitialConnection makes the app connect to the named saved connection
// at startup (--connexion) instead of opening the picker.
func (a *App) SetInitialConnection(name string) { a.initialConn = name }

// RestoreSession restores the last session (connection, database, schema,
// editor content). --connexion, when set, keeps priority for the connection.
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
		log.Printf("session: sauvegarde: %v", err)
	}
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

	// --connexion or restored session: connect right away
	if a.initialConn != "" {
		if c, ok := a.cfg.Get(a.initialConn); ok {
			a.busy = true
			a.setOK(fmt.Sprintf(i18n.T("status.connecting"), c.Name))
			return connectCmd(c, a.initialDB)
		}
		a.setErr(fmt.Sprintf(i18n.T("status.error.unknown"), a.initialConn))
	}
	// open the connection selector right away (or the form if none saved)
	if len(a.cfg.Connections) == 0 {
		a.form = NewConnForm(nil)
	} else {
		a.openConnModal()
	}
	return nil
}

// ------------------------------------------------------------ async msgs

// connTestMsg is the outcome of the mandatory test run when the connection
// form is submitted.
type connTestMsg struct {
	seq int
	res *FormResult
	err error
}

// connTestCmd tries to open the connection described by the form, with the
// typed password (nothing is saved yet).
func (a *App) connTestCmd(res *FormResult) tea.Cmd {
	a.testSeq++
	seq, test := a.testSeq, a.connTest
	return func() tea.Msg {
		c, pw := res.Conn, res.Password
		if pw == "" && c.PasswordEnv != "" {
			pw = os.Getenv(c.PasswordEnv) // same fallback as a real connection
		}
		log.Printf("test connexion: name=%s host=%s port=%d user=%s db=%s sslmode=%s",
			c.Name, c.Host, c.Port, c.User, c.Database, c.SSLMode)
		err := test(c, pw)
		if err != nil {
			log.Printf("test connexion: échec: %v", err)
		}
		return connTestMsg{seq: seq, res: res, err: err}
	}
}

// saveConnection stores a connection whose test passed, then opens it when
// it is the active one or when nothing is connected yet.
func (a *App) saveConnection(res *FormResult) (tea.Model, tea.Cmd) {
	a.cfg.Upsert(res.OldName, res.Conn)
	if res.OldName != "" && res.OldName != res.Conn.Name {
		_ = config.DeleteStoredPassword(res.OldName)
		for i, n := range a.recent {
			if n == res.OldName {
				a.recent[i] = res.Conn.Name
			}
		}
	}
	if err := a.cfg.Save(); err != nil {
		a.setErr(fmt.Sprintf(i18n.T("status.error.configsave"), err.Error()))
	} else if err := config.SetStoredPassword(res.Conn.Name, res.Password); err != nil {
		a.setErr(fmt.Sprintf(i18n.T("status.error.keychain"), err.Error()))
	} else {
		a.setOK(fmt.Sprintf(i18n.T("status.saved"), res.Conn.Name))
	}
	switch {
	case res.OldName != "" && res.OldName == a.connName: // edited the active one
		a.busy = true
		return a, connectCmd(res.Conn, a.database)
	case a.client == nil: // not connected yet: it just passed the test, open it
		a.busy = true
		return a, connectCmd(res.Conn, "")
	}
	return a, nil
}

// touchRecent moves a connection to the front of the last-opened list.
func (a *App) touchRecent(name string) {
	out := []string{name}
	for _, n := range a.recent {
		if n != name {
			out = append(out, n)
		}
	}
	a.recent = out
}

type connectedMsg struct {
	client    *db.Client
	databases []string
	schemas   []string
	connName  string
	err       error
}

// stmtResult is the outcome of one statement of a multi-statement run.
type stmtResult struct {
	sql string
	res *db.Result
	err error
}

type queryDoneMsg struct {
	query   string       // full editor text (for the history)
	results []stmtResult // one per statement, in order
	err     error        // global failure (search_path), nothing was run
}

type tablesMsg struct {
	tables []string
	action string
	err    error
}

type editorFinishedMsg struct {
	err error
}

// cellUpdatedMsg is the outcome of a cell edition (UPDATE on the source table).
type cellUpdatedMsg struct {
	tab     *resultTab
	col     int
	keyCols []int    // result columns holding the primary key
	keyVals []string // key of the updated row
	value   string   // stored value as rendered by the server
	column  string   // table column name
	err     error
}

// updateCellCmd runs the UPDATE of one cell and returns the stored value.
func updateCellCmd(client *db.Client, tab *resultTab, t db.EditTarget, keyVals []string, col int, value string) tea.Cmd {
	keyCols := make([]int, len(t.Key))
	for i, k := range t.Key {
		keyCols[i] = k.Col
	}
	return func() tea.Msg {
		stored, err := client.UpdateCell(context.Background(), t, keyVals, value)
		if err != nil {
			log.Printf("édition: %s.%s.%s: %v", t.Schema, t.Table, t.Column, err)
		}
		return cellUpdatedMsg{tab: tab, col: col, keyCols: keyCols, keyVals: keyVals,
			value: stored, column: t.Column, err: err}
	}
}

// rowInsertedMsg is the outcome of the insertion of the draft row.
type rowInsertedMsg struct {
	tab    *resultTab
	table  string
	stored map[int]string // stored values by result column
	err    error
}

// insertRowCmd runs the INSERT of the draft row and returns the stored row.
func insertRowCmd(client *db.Client, tab *resultTab, t db.InsertTarget, values map[int]string) tea.Cmd {
	return func() tea.Msg {
		stored, err := client.InsertRow(context.Background(), t, values)
		if err != nil {
			log.Printf("insertion: %s.%s: %v", t.Schema, t.Table, err)
		}
		return rowInsertedMsg{tab: tab, table: t.Table, stored: stored, err: err}
	}
}

type completionsMsg struct {
	tables  []string
	columns []string
	err     error
}

// completionsCmd fetches table and column names of a schema to feed the
// editor autocompletion.
func completionsCmd(client *db.Client, schema string) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		tables, err := client.ListTables(ctx, schema)
		if err != nil {
			return completionsMsg{err: err}
		}
		columns, err := client.ListColumns(ctx, schema)
		if err != nil {
			return completionsMsg{err: err}
		}
		return completionsMsg{tables: tables, columns: columns}
	}
}

func connectCmd(c config.Connection, database string) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		log.Printf("connexion: name=%s host=%s port=%d user=%s db=%s sslmode=%s",
			c.Name, c.Host, c.Port, c.User, database, c.SSLMode)
		if c.PasswordEnv != "" && c.Password() == "" {
			err := fmt.Errorf(i18n.T("status.error.envvar"), c.PasswordEnv)
			log.Printf("connexion: %v", err)
			return connectedMsg{connName: c.Name, err: err}
		}
		client, err := db.Connect(ctx, c, database)
		if err != nil {
			log.Printf("connexion: échec: %v", err)
			return connectedMsg{connName: c.Name, err: err}
		}
		dbs, err := client.ListDatabases(ctx)
		if err != nil {
			log.Printf("connexion: liste des bases: %v", err)
			client.Close(ctx)
			return connectedMsg{connName: c.Name, err: err}
		}
		schemas, err := client.ListSchemas(ctx)
		if err != nil {
			log.Printf("connexion: liste des schémas: %v", err)
			client.Close(ctx)
			return connectedMsg{connName: c.Name, err: err}
		}
		log.Printf("connexion: ok (%d bases, %d schémas)", len(dbs), len(schemas))
		return connectedMsg{client: client, databases: dbs, schemas: schemas, connName: c.Name}
	}
}

// queryCmd runs every statement of sql (split on top-level semicolons)
// sequentially on the connection, one result per statement.
func queryCmd(client *db.Client, schema, sql string) tea.Cmd {
	stmts := db.SplitStatements(sql)
	if len(stmts) == 0 {
		stmts = []string{sql}
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := client.SetSearchPath(ctx, schema)
		cancel()
		if err != nil {
			log.Printf("requête: set search_path %s: %v", schema, err)
			return queryDoneMsg{query: sql, err: fmt.Errorf("set search_path %s : %w", schema, err)}
		}
		results := make([]stmtResult, 0, len(stmts))
		for _, st := range stmts {
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			res, err := client.Query(ctx, st)
			cancel()
			if err != nil {
				log.Printf("requête: échec: %v — sql: %s", err, strings.Join(strings.Fields(st), " "))
			}
			results = append(results, stmtResult{sql: st, res: res, err: err})
		}
		return queryDoneMsg{query: sql, results: results}
	}
}

func tablesCmd(client *db.Client, schema, action string) tea.Cmd {
	return func() tea.Msg {
		tables, err := client.ListTables(context.Background(), schema)
		return tablesMsg{tables: tables, action: action, err: err}
	}
}

// ---------------------------------------------------------------- update

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		a.layout()
		return a, nil

	case connectedMsg:
		a.busy = false
		if msg.err != nil {
			a.setErr(fmt.Sprintf("connexion « %s » : %v", msg.connName, msg.err))
			// not connected to anything: back to the picker, on the failing
			// connection, so it can be edited (e) or another one chosen
			if a.client == nil && a.modal == nil && a.form == nil && len(a.cfg.Connections) > 0 {
				a.openConnModal()
				a.modal.Select(msg.connName)
			}
			return a, nil
		}
		if a.client != nil {
			a.client.Close(context.Background())
		}
		a.client = msg.client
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
			log.Printf("complétion: %v", msg.err)
			return a, nil
		}
		a.ed.SetCompletions(buildCompletions(msg.tables, msg.columns))
		return a, nil

	case queryDoneMsg:
		a.busy = false
		if msg.err != nil {
			a.setErr(msg.err.Error())
			return a, nil
		}
		// a single failing statement: keep the previous results and the focus
		if len(msg.results) == 1 && msg.results[0].err != nil {
			a.setErr(msg.results[0].err.Error())
			return a, nil
		}
		a.tabs = a.tabs[:0]
		firstErr, nErr := -1, 0
		for i, r := range msg.results {
			t := &resultTab{sql: r.sql, label: tabLabel(r.sql), res: NewResults(),
				result: r.res, connName: a.connName, database: a.database}
			t.res.CanEdit = canEditFunc(r.res)
			if r.res != nil {
				t.res.InsertSQL = r.res.InsertSQL
			}
			if r.err != nil {
				t.err = true
				t.res.SetError(r.err.Error())
				t.info = i18n.T("results.info.error")
				nErr++
				if firstErr < 0 {
					firstErr = i
				}
			} else {
				t.res.SetData(r.res.Columns, r.res.Rows)
				t.info = fmt.Sprintf(i18n.T("results.info.rows"), len(r.res.Rows), r.res.Duration.Round(time.Millisecond))
				if !r.res.IsSelect {
					t.info = fmt.Sprintf(i18n.T("results.info.affected"), r.res.Affected, r.res.Duration.Round(time.Millisecond))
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
		a.zone = ZoneResults
		a.focused = true
		a.selectTab(maxInt(firstErr, 0)) // also calls layout()
		return a, nil

	case tablesMsg:
		a.busy = false
		if msg.err != nil {
			a.setErr(msg.err.Error())
			return a, nil
		}
		items := make([]SelectItem, len(msg.tables))
		for i, t := range msg.tables {
			items[i] = SelectItem{Label: t, Value: t}
		}
		a.tableAction = msg.action
		a.openModal(purpTable, fmt.Sprintf(i18n.T("modal.tables"), a.schema), items)
		return a, nil

	case cellUpdatedMsg:
		a.busy = false
		if msg.err != nil {
			a.setErr(fmt.Sprintf(i18n.T("status.error.cell"), msg.err.Error()))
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
		a.busy = false
		if msg.err != nil { // the draft stays, to be fixed and retried
			a.setErr(fmt.Sprintf(i18n.T("status.error.row"), msg.err.Error()))
			return a, nil
		}
		msg.tab.res.CommitDraft(msg.stored)
		a.setOK(fmt.Sprintf(i18n.T("status.row.inserted"), msg.table))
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
		return a, nil

	case tea.KeyMsg:
		return a.handleKey(msg)
	}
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
			if a.client == nil && a.modal == nil {
				a.openConnModal()
			}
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

	// ----- global keys
	switch key {
	case "ctrl+e", "f5":
		return a.runQuery()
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

	// ----- header: never takes the focus. It has no vertical action, so h/l
	// pick connection / database / schema right away and ↵ opens the picker.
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
		default:
			a.handleHeaderKey(key)
		}
		return a, nil
	}

	// ----- window-selection mode: hjkl move, enter focuses
	if !a.focused {
		switch key {
		case "enter", "i", " ", "space":
			a.setFocused(true)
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
	}
	return a, nil
}

// resIdle reports whether the results zone is in plain normal mode (no
// pending keys, no search prompt, no cell editor).
func (a *App) resIdle() bool {
	return a.res.PendingKeys() == "" && !a.res.Editing()
}

func (a *App) setZone(z Zone) {
	a.res.CancelEdit()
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
	a.focused = b
	a.layout()
}

// ------------------------------------------------------------ cell edit

// canEditFunc maps the db reasons for a non-editable column to messages.
func canEditFunc(res *db.Result) func(col int) error {
	return func(col int) error {
		if res == nil {
			return errors.New(i18n.T("status.error.cell.computed"))
		}
		_, err := res.EditTarget(col)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, db.ErrNotATable):
			return errors.New(i18n.T("status.error.cell.notatable"))
		case errors.Is(err, db.ErrNoPrimaryKey):
			return errors.New(i18n.T("status.error.cell.nopk"))
		case errors.Is(err, db.ErrKeyNotInRows):
			return errors.New(i18n.T("status.error.cell.pkmissing"))
		default:
			return errors.New(i18n.T("status.error.cell.computed"))
		}
	}
}

// applyCellEdit turns a committed cell edition into an UPDATE on the table
// the column comes from.
func (a *App) applyCellEdit(e *CellEdit) (tea.Model, tea.Cmd) {
	if a.curTab >= len(a.tabs) || a.tabs[a.curTab].res != a.res || a.tabs[a.curTab].result == nil {
		a.setErr(i18n.T("status.error.cell.computed"))
		return a, nil
	}
	tab := a.tabs[a.curTab]
	if a.client == nil || tab.connName != a.connName || tab.database != a.database {
		a.setErr(i18n.T("status.error.cell.otherdb"))
		return a, nil
	}
	if e.Value == a.res.cell(e.Row, e.Col) {
		return a, nil // nothing changed
	}
	target, err := tab.result.EditTarget(e.Col)
	if err != nil {
		a.setErr(canEditFunc(tab.result)(e.Col).Error())
		return a, nil
	}
	keyVals := make([]string, len(target.Key))
	for i, k := range target.Key {
		keyVals[i] = a.res.cell(e.Row, k.Col)
	}
	a.busy = true
	a.setOK(i18n.T("status.cell.updating"))
	return a, updateCellCmd(a.client, tab, target, keyVals, e.Col, e.Value)
}

// applyRowAction opens a draft row (new / duplicate) in the table the current
// column comes from, or inserts the draft.
func (a *App) applyRowAction(act RowAction) (tea.Model, tea.Cmd) {
	if a.curTab >= len(a.tabs) || a.tabs[a.curTab].res != a.res || a.tabs[a.curTab].result == nil {
		a.setErr(i18n.T("status.error.cell.computed"))
		return a, nil
	}
	tab := a.tabs[a.curTab]
	if a.client == nil || tab.connName != a.connName || tab.database != a.database {
		a.setErr(i18n.T("status.error.cell.otherdb"))
		return a, nil
	}
	if act == RowCommit {
		a.busy = true
		a.setOK(i18n.T("status.row.inserting"))
		return a, insertRowCmd(a.client, tab, tab.insert, a.res.DraftValues())
	}
	target, err := tab.result.InsertTarget(a.res.CurCol())
	if err != nil {
		if errors.Is(err, db.ErrNotATable) {
			a.setErr(i18n.T("status.error.cell.notatable"))
		} else {
			a.setErr(i18n.T("status.error.cell.computed"))
		}
		return a, nil
	}
	editable := map[int]bool{}
	values := map[int]string{}
	for _, c := range target.Cols {
		if c.Generated {
			continue
		}
		editable[c.Col] = true
		// a copy keeps everything but the primary key (left to its default)
		if act == RowDuplicate && !c.PK {
			values[c.Col] = a.res.cell(a.res.CurRow(), c.Col)
		}
	}
	tab.insert = target
	a.res.StartDraft(editable, values)
	a.setOK(fmt.Sprintf(i18n.T("status.row.draft"), target.Table))
	return a, nil
}

func (a *App) handleHeaderKey(key string) {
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
	case "enter", "space", " ", "i":
		switch a.headerSel {
		case 0:
			a.openConnModal()
		case 1:
			a.openDBModal()
		case 2:
			a.openSchemaModal()
		}
	}
}

// ------------------------------------------------------------- run query

func (a *App) runQuery() (tea.Model, tea.Cmd) {
	if a.client == nil {
		a.setErr(i18n.T("status.error.noconn"))
		return a, nil
	}
	sql := strings.TrimSpace(a.ed.Value())
	if sql == "" {
		a.setErr(i18n.T("status.error.emptyquery"))
		return a, nil
	}
	a.busy = true
	a.setOK(i18n.T("status.executing"))
	return a, queryCmd(a.client, a.schema, sql)
}

func (a *App) runSQL(sql string) (tea.Model, tea.Cmd) {
	a.ed.SetValue(sql)
	return a.runQuery()
}

// --------------------------------------------------------------- modals

func (a *App) openModal(purpose, title string, items []SelectItem) {
	m := NewSelectModal(title, items)
	m.SetSize(a.modalWidth(), a.modalHeight())
	a.modal = m
	a.modalPurp = purpose
}

func (a *App) modalWidth() int  { return clampInt(a.width-20, 30, 90) }
func (a *App) modalHeight() int { return clampInt(a.height-8, 8, 24) }

func (a *App) openConnModal() {
	// last opened first; the ones never opened keep the config order after
	rank := func(name string) int {
		for i, n := range a.recent {
			if n == name {
				return i
			}
		}
		return len(a.recent)
	}
	conns := append([]config.Connection(nil), a.cfg.Connections...)
	sort.SliceStable(conns, func(i, j int) bool { return rank(conns[i].Name) < rank(conns[j].Name) })

	items := make([]SelectItem, len(conns))
	for i, c := range conns {
		items[i] = SelectItem{
			Label: c.Name,
			Desc:  fmt.Sprintf("%s@%s:%d", c.User, c.Host, defaultPort(c.Port)),
			Value: c.Name,
		}
	}
	a.openModal(purpConn, i18n.T("modal.connections"), items)
	a.modal.Actions = map[string]string{"e": i18n.T("modal.actions.edit"), "n": i18n.T("modal.actions.new"), "x": i18n.T("modal.actions.delete")}
}

func (a *App) openDBModal() {
	if a.client == nil {
		a.setErr(i18n.T("status.error.connectfirst"))
		return
	}
	items := make([]SelectItem, len(a.databases))
	for i, d := range a.databases {
		items[i] = SelectItem{Label: d, Value: d}
	}
	a.openModal(purpDB, i18n.T("modal.databases"), items)
}

func (a *App) openSchemaModal() {
	if a.client == nil {
		a.setErr(i18n.T("status.error.connectfirst"))
		return
	}
	items := make([]SelectItem, len(a.schemas))
	for i, s := range a.schemas {
		items[i] = SelectItem{Label: s, Value: s}
	}
	a.openModal(purpSchema, i18n.T("modal.schemas"), items)
}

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
	case purpConn:
		switch res.Action {
		case "e":
			if res.HasItem {
				if c, ok := a.cfg.Get(res.Item.Value.(string)); ok {
					a.form = NewConnForm(&c)
					a.form.SetSize(a.modalWidth(), a.modalHeight())
				}
			}
		case "n":
			a.form = NewConnForm(nil)
			a.form.SetSize(a.modalWidth(), a.modalHeight())
		case "x":
			if res.HasItem {
				name := res.Item.Value.(string)
				a.cfg.Delete(name)
				_ = config.DeleteStoredPassword(name)
				for i, n := range a.recent {
					if n == name {
						a.recent = append(a.recent[:i], a.recent[i+1:]...)
						break
					}
				}
				if err := a.cfg.Save(); err != nil {
					a.setErr(fmt.Sprintf(i18n.T("status.error.configsave"), err.Error()))
				} else {
					a.setOK(fmt.Sprintf(i18n.T("status.deleted"), name))
				}
				a.openConnModal()
			}
		default:
			if res.HasItem {
				name := res.Item.Value.(string)
				if c, ok := a.cfg.Get(name); ok {
					a.busy = true
					a.setOK(fmt.Sprintf(i18n.T("status.connecting"), name))
					return a, connectCmd(c, "")
				}
			}
		}

	case purpDB:
		if res.HasItem {
			dbName := res.Item.Value.(string)
			if c, ok := a.cfg.Get(a.connName); ok {
				a.busy = true
				a.setOK(fmt.Sprintf(i18n.T("status.connecting"), dbName))
				return a, connectCmd(c, dbName)
			}
		}

	case purpSchema:
		if res.HasItem {
			a.schema = res.Item.Value.(string)
			a.updateBanner()
			a.setOK(fmt.Sprintf("%s: %s", i18n.T("header.schema"), a.schema))
			if a.client != nil {
				return a, completionsCmd(a.client, a.schema)
			}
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

	case purpTable:
		if res.HasItem {
			return a.handleTablePicked(res.Item.Value.(string))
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
			// If this was the first launch (no connections yet), open the connection form/modal
			if a.client == nil && a.modal == nil && a.form == nil {
				if len(a.cfg.Connections) == 0 {
					a.form = NewConnForm(nil)
				} else {
					a.openConnModal()
				}
			}
		}
	}
	return a, nil
}

func (a *App) handleQuickAction(action string) (tea.Model, tea.Cmd) {
	switch action {
	case "connections":
		a.openConnModal()
		return a, nil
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
	if a.client == nil {
		a.setErr(i18n.T("status.error.connectfirst"))
		return a, nil
	}
	switch action {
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
	default: // table:* actions need a table picker
		if strings.HasPrefix(action, "table:") {
			a.busy = true
			return a, tablesCmd(a.client, a.schema, strings.TrimPrefix(action, "table:"))
		}
	}
	return a, nil
}

func (a *App) handleTablePicked(table string) (tea.Model, tea.Cmd) {
	qualified := db.QuoteIdent(a.schema) + "." + db.QuoteIdent(table)
	switch a.tableAction {
	case "columns":
		return a.runSQL(db.ColumnsQuery(a.schema, table))
	case "count":
		return a.runSQL("SELECT count(*) FROM " + qualified)
	case "indexes":
		return a.runSQL(fmt.Sprintf(
			`SELECT indexname, indexdef
FROM pg_indexes
WHERE schemaname = '%s' AND tablename = '%s'
ORDER BY indexname`, a.schema, table))
	default: // select
		return a.runSQL("SELECT *\nFROM " + qualified + "\nLIMIT 100")
	}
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
