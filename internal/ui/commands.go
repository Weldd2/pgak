package ui

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/i18n"
)

// Asynchronous work: the commands sent to the server and the messages
// carrying their outcome back to Update.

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
		log.Printf("connection test: name=%s host=%s port=%d user=%s db=%s sslmode=%s",
			c.Name, c.Host, c.Port, c.User, c.Database, c.SSLMode)
		err := test(c, pw)
		if err != nil {
			log.Printf("connection test: failed: %v", err)
		}
		return connTestMsg{seq: seq, res: res, err: err}
	}
}

// saveConnection stores a connection whose test passed, then opens it when
// it is the active one or when nothing is connected yet.
func (a *App) saveConnection(res *FormResult) (tea.Model, tea.Cmd) {
	a.cfg.Upsert(res.OldName, res.Conn)
	if res.OldName != "" && res.OldName != res.Conn.Name {
		a.cfg.RenameConnectionInQueries(res.OldName, res.Conn.Name)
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
	if a.nav != nil { // back to the navigator, on that connection
		a.navGoto(lvlConn, res.Conn.Name)
	}
	switch {
	case res.OldName != "" && res.OldName == a.connName: // edited the active one
		a.navWait(res.Conn.Name, false)
		return a, connectCmd(a.begin(), res.Conn, a.database)
	case a.client == nil: // not connected yet: it just passed the test, open it
		a.navWait(res.Conn.Name, true)
		return a, connectCmd(a.begin(), res.Conn, "")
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
	tx      byte         // transaction state of the session afterwards
	query   string       // the script as typed, macro calls included (for the history)
	results []stmtResult // one per statement, in order
	err     error        // global failure (search_path), nothing was run

	// append: a foreign key hop (gd / gr, nav.go). Its result is added as a
	// new tab after the existing ones, labeled label, and the run is not
	// added to the history.
	append bool
	label  string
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
func updateCellCmd(ctx context.Context, client *db.Client, tab *resultTab, t db.EditTarget, keyVals []string, col int, value string) tea.Cmd {
	keyCols := make([]int, len(t.Key))
	for i, k := range t.Key {
		keyCols[i] = k.Col
	}
	return func() tea.Msg {
		stored, err := client.UpdateCell(ctx, t, keyVals, value)
		if err != nil {
			log.Printf("cell update: %s.%s.%s: %v", t.Schema, t.Table, t.Column, err)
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
func insertRowCmd(ctx context.Context, client *db.Client, tab *resultTab, t db.InsertTarget, values map[int]string) tea.Cmd {
	return func() tea.Msg {
		stored, err := client.InsertRow(ctx, t, values)
		if err != nil {
			log.Printf("row insert: %s.%s: %v", t.Schema, t.Table, err)
		}
		return rowInsertedMsg{tab: tab, table: t.Table, stored: stored, err: err}
	}
}

type completionsMsg struct {
	info *db.SchemaInfo // tables, columns and foreign keys of the schema
	err  error
}

// completionsCmd loads the description of a schema (see db.LoadSchema): it
// is cached on the App and feeds the editor autocompletion.
func completionsCmd(client *db.Client, schema string) tea.Cmd {
	return func() tea.Msg {
		info, err := client.LoadSchema(context.Background(), schema)
		if err != nil {
			return completionsMsg{err: err}
		}
		return completionsMsg{info: info}
	}
}

func connectCmd(ctx context.Context, c config.Connection, database string) tea.Cmd {
	return func() tea.Msg {
		log.Printf("connect: name=%s host=%s port=%d user=%s db=%s sslmode=%s",
			c.Name, c.Host, c.Port, c.User, database, c.SSLMode)
		if c.PasswordEnv != "" && c.Password() == "" {
			err := fmt.Errorf(i18n.T("status.error.envvar"), c.PasswordEnv)
			log.Printf("connect: %v", err)
			return connectedMsg{connName: c.Name, err: err}
		}
		client, err := db.Connect(ctx, c, database)
		if err != nil {
			log.Printf("connect: failed: %v", err)
			return connectedMsg{connName: c.Name, err: err}
		}
		dbs, err := client.ListDatabases(ctx)
		if err != nil {
			log.Printf("connect: listing databases: %v", err)
			client.Close(ctx)
			return connectedMsg{connName: c.Name, err: err}
		}
		schemas, err := client.ListSchemas(ctx)
		if err != nil {
			log.Printf("connect: listing schemas: %v", err)
			client.Close(ctx)
			return connectedMsg{connName: c.Name, err: err}
		}
		log.Printf("connect: ok (%d databases, %d schemas)", len(dbs), len(schemas))
		return connectedMsg{client: client, databases: dbs, schemas: schemas, connName: c.Name}
	}
}

// queryCmd runs every statement of sql (split on top-level semicolons)
// sequentially on the connection, one result per statement. Canceling ctx
// cancels the running statement and skips the following ones. src is the
// script as typed (sql is src with its macro calls expanded).
func queryCmd(ctx context.Context, client *db.Client, schema, sql, src string) tea.Cmd {
	stmts := db.SplitStatements(sql)
	if len(stmts) == 0 {
		stmts = []string{sql}
	}
	return func() tea.Msg {
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := client.SetSearchPath(sctx, schema)
		cancel()
		if err != nil {
			log.Printf("query: set search_path %s: %v", schema, err)
			return queryDoneMsg{query: src, tx: client.TxStatus(),
				err: fmt.Errorf("set search_path %s: %w", schema, err)}
		}
		results := make([]stmtResult, 0, len(stmts))
		for _, st := range stmts {
			if ctx.Err() != nil {
				break // canceled: the following statements are not run
			}
			// no timeout: a long statement is stopped with esc
			res, err := client.Query(ctx, st)
			if err != nil {
				log.Printf("query: failed: %v — sql: %s", err, strings.Join(strings.Fields(st), " "))
			}
			results = append(results, stmtResult{sql: st, res: res, err: err})
		}
		return queryDoneMsg{query: src, results: results, tx: client.TxStatus()}
	}
}
