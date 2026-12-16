package ui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/i18n"
)

// Writes from the results grid: cell edits, draft rows, row deletion, and
// exports.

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
	a.setOK(i18n.T("status.cell.updating"))
	return a, updateCellCmd(a.begin(), a.client, tab, target, keyVals, e.Col, e.Value)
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
	if act == RowDelete {
		return a.askDeleteRow(tab)
	}
	if act == RowCommit {
		a.setOK(i18n.T("status.row.inserting"))
		return a, insertRowCmd(a.begin(), a.client, tab, tab.insert, a.res.DraftValues())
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

// rowDelete is a row deletion waiting for its confirmation, then running.
type rowDelete struct {
	tab     *resultTab
	target  db.EditTarget
	keyCols []int
	keyVals []string
}

// where renders the key of the row for the confirmation ("id = 42").
func (d *rowDelete) where() string {
	parts := make([]string, len(d.target.Key))
	for i, k := range d.target.Key {
		parts[i] = k.Name + " = " + d.keyVals[i]
	}
	return strings.Join(parts, ", ")
}

type rowDeletedMsg struct {
	del *rowDelete
	n   int64
	err error
}

func deleteRowCmd(ctx context.Context, client *db.Client, d *rowDelete) tea.Cmd {
	return func() tea.Msg {
		n, err := client.DeleteRow(ctx, d.target, d.keyVals)
		if err != nil {
			log.Printf("row delete: %s.%s: %v", d.target.Schema, d.target.Table, err)
		}
		return rowDeletedMsg{del: d, n: n, err: err}
	}
}

// askDeleteRow opens the confirmation to delete the current row from the
// table the current column comes from (its primary key must be in the row).
func (a *App) askDeleteRow(tab *resultTab) (tea.Model, tea.Cmd) {
	target, err := tab.result.EditTarget(a.res.CurCol())
	if err != nil {
		a.setErr(canEditFunc(tab.result)(a.res.CurCol()).Error())
		return a, nil
	}
	d := &rowDelete{tab: tab, target: target}
	for _, k := range target.Key {
		d.keyCols = append(d.keyCols, k.Col)
		d.keyVals = append(d.keyVals, a.res.cell(a.res.CurRow(), k.Col))
	}
	a.confirmDel = d
	return a, nil
}

// exportResults writes the rows of the current tab to a file in the export
// directory (config "export_dir", else the working directory).
func (a *App) exportResults(format string) {
	if a.curTab >= len(a.tabs) || a.tabs[a.curTab].res != a.res || a.tabs[a.curTab].result == nil {
		a.setErr(i18n.T("status.error.export.nothing"))
		return
	}
	res := a.tabs[a.curTab].result
	dir := a.cfg.ExportDir
	if strings.HasPrefix(dir, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, dir[2:])
		}
	}
	name := filepath.Join(dir, "pgak-"+time.Now().Format("20060102-150405")+"."+format)
	if abs, err := filepath.Abs(name); err == nil {
		name = abs
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		a.setErr(fmt.Sprintf(i18n.T("status.error.export"), err.Error()))
		return
	}
	rows := a.res.DataRows()
	if format == "json" {
		err = res.WriteJSON(f, rows)
	} else {
		err = res.WriteCSV(f, rows)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		a.setErr(fmt.Sprintf(i18n.T("status.error.export"), err.Error()))
		return
	}
	a.setOK(fmt.Sprintf(i18n.T("status.exported"), len(rows), name))
}
