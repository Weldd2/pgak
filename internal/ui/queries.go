package ui

import (
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/i18n"
	"github.com/Weldd2/pgak/internal/macro"
	"github.com/Weldd2/pgak/internal/ui/editor"
)

// The saved queries panel: a sidebar on the right of the three zones,
// toggled with ctrl+q (or @ in window mode). It lists the saved queries
// with their signature and previews the one highlighted; ↵ writes its call
// in the editor, e / n open the form, x deletes.
//
// The panel stays visible while the editor or the results have the focus
// (esc gives it back without closing), as a reminder of the names and
// parameters; q closes it.

// QueryPanel is the state of the sidebar; what it lists is the config.
type QueryPanel struct {
	cursor    int // in the filtered entries
	filter    string
	filtering bool // typing the filter (/)
	confirm   bool // x pressed: y deletes the highlighted query
}

// sideEntry is a saved query listed by the panel.
type sideEntry struct {
	index  int // in cfg.Queries
	query  config.SavedQuery
	macro  macro.Macro
	usable bool // callable on the current connection
}

const (
	sideMinWidth = 32
	sideMaxWidth = 56
	sideMinMain  = 40 // below, the panel takes the whole screen
)

// sideWidth is the total width of the panel, 0 when closed. On a terminal
// too narrow for both, it takes the place of the zones.
func (a *App) sideWidth() int {
	if a.side == nil {
		return 0
	}
	w := clampInt(a.width*3/10, sideMinWidth, sideMaxWidth)
	if a.width-w < sideMinMain {
		return a.width
	}
	return w
}

// mainWidth is the width left to the three zones.
func (a *App) mainWidth() int {
	if w := a.width - a.sideWidth(); w > 0 {
		return w
	}
	return a.width
}

// toggleSide is ctrl+q: opens the panel with the focus, gives it the focus
// when it is open without it, closes it when it has it.
func (a *App) toggleSide() {
	switch {
	case a.side == nil:
		a.side = &QueryPanel{}
		a.sideFocus = true
	case !a.sideFocus:
		a.sideFocus = true
	default:
		a.closeSide()
		return
	}
	a.res.CancelEdit()
	a.layout()
}

func (a *App) closeSide() {
	a.side, a.sideFocus = nil, false
	a.layout()
}

// sideEntries lists the saved queries matching the filter: those callable
// on the current connection first, in the order of the config file.
func (a *App) sideEntries() []sideEntry {
	var out []sideEntry
	for i, q := range a.cfg.Queries {
		if a.side != nil && a.side.filter != "" && !fuzzyMatch(a.side.filter, q.Name+" "+q.Description) {
			continue
		}
		m, _ := queryMacro(q)
		out = append(out, sideEntry{index: i, query: q, macro: m,
			usable: a.cfg.ResolveQuery(q.Name, a.connName) == i})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].usable && !out[j].usable })
	return out
}

// sideCurrent returns the highlighted entry.
func (a *App) sideCurrent() (sideEntry, bool) {
	entries := a.sideEntries()
	if len(entries) == 0 {
		return sideEntry{}, false
	}
	a.side.cursor = clampInt(a.side.cursor, 0, len(entries)-1)
	return entries[a.side.cursor], true
}

// sideSelect puts the cursor on the query at a config index.
func (a *App) sideSelect(index int) {
	if a.side == nil {
		return
	}
	for i, e := range a.sideEntries() {
		if e.index == index {
			a.side.cursor = i
			return
		}
	}
}

func (a *App) sideMove(d int) {
	a.side.cursor = clampInt(a.side.cursor+d, 0, maxInt(0, len(a.sideEntries())-1))
}

// sideKey handles a key while the panel has the focus.
func (a *App) sideKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := a.side
	key := msg.String()

	if s.confirm { // only y deletes
		s.confirm = false
		if e, ok := a.sideCurrent(); ok && (key == "y" || key == "Y") {
			a.deleteQuery(e)
		} else {
			a.setOK(i18n.T("status.notrun"))
		}
		return a, nil
	}

	if s.filtering {
		switch key {
		case "enter":
			s.filtering = false
		case "esc":
			s.filter, s.filtering, s.cursor = "", false, 0
		case "backspace":
			if rs := []rune(s.filter); len(rs) > 0 {
				s.filter, s.cursor = string(rs[:len(rs)-1]), 0
			}
		case "up", "ctrl+p":
			a.sideMove(-1)
		case "down", "ctrl+n":
			a.sideMove(1)
		default:
			switch msg.Type {
			case tea.KeyRunes:
				s.filter, s.cursor = s.filter+string(msg.Runes), 0
			case tea.KeySpace:
				s.filter, s.cursor = s.filter+" ", 0
			}
		}
		return a, nil
	}

	switch key {
	case "q":
		a.closeSide()
	case "esc", "h", "left": // back to the zones, the panel stays open
		if key == "esc" && s.filter != "" {
			s.filter, s.cursor = "", 0
			break
		}
		a.sideFocus = false
		a.layout()
	case "j", "down", "ctrl+n":
		a.sideMove(1)
	case "k", "up", "ctrl+p":
		a.sideMove(-1)
	case "g", "home":
		s.cursor = 0
	case "G", "end":
		a.sideMove(len(a.cfg.Queries))
	case "ctrl+d":
		a.sideMove(5)
	case "ctrl+u":
		a.sideMove(-5)
	case "/":
		s.filtering = true
	case "enter", "i", "l", "right":
		a.sideInsert()
	case "e":
		if e, ok := a.sideCurrent(); ok {
			a.openQueryForm(e.index, e.query)
		}
	case "n", "a":
		a.openQueryForm(-1, a.draftQuery())
	case "x":
		if _, ok := a.sideCurrent(); ok {
			s.confirm = true
		}
	case "y":
		if e, ok := a.sideCurrent(); ok {
			if err := editor.WriteClipboard(string(e.query.SQL)); err != nil {
				a.setErr(err.Error())
			} else {
				a.setOK(fmt.Sprintf(i18n.T("queries.status.copied"), e.macro.Name))
			}
		}
	}
	return a, nil
}

// sideInsert writes the call of the highlighted query at the cursor of the
// editor, which takes the focus in insert mode — between the parentheses
// when the query takes arguments.
func (a *App) sideInsert() {
	e, ok := a.sideCurrent()
	if !ok {
		return
	}
	if !e.usable {
		a.setErr(fmt.Sprintf(i18n.T("queries.error.unavailable"), e.macro.Name, orDash(a.connName)))
		return
	}
	text, back := macroCallText(e.macro)
	a.ed.InsertText(text, back)
	a.zone, a.focused, a.sideFocus = ZoneEditor, true, false
	a.setOK(e.macro.Signature())
	a.layout()
}

// draftQuery is what a new query starts from: the statement under the
// cursor of the editor (or its selection). Its macro calls are kept.
func (a *App) draftQuery() config.SavedQuery {
	sql, ok := a.ed.Selection()
	if !ok {
		sql = db.StatementAt(a.ed.Value(), a.ed.Offset())
	}
	return config.SavedQuery{SQL: config.SQLText(strings.TrimSpace(sql))}
}

func (a *App) openQueryForm(index int, q config.SavedQuery) {
	names := make([]string, len(a.cfg.Connections))
	for i, c := range a.cfg.Connections {
		names[i] = c.Name
	}
	f := NewQueryForm(index, q, names)
	// the SQL editor completes like the main one
	ed := f.Editor()
	ed.SetCompletionSource(a.completionSource)
	ed.SetCompletions(a.compFlat)
	if a.schemaInfo != nil {
		ed.SetTableColumns(a.schemaInfo.ColumnNames())
	}
	a.installMacros(ed)
	a.qform = f
	a.layout()
}

// queryFormDone closes the form: a submitted query is saved once it does
// not clash with another one and its connections exist; otherwise the form
// stays open on the error.
func (a *App) queryFormDone(res *QueryFormResult) {
	if res.Canceled {
		a.qform = nil
		return
	}
	q := res.Query
	for _, c := range q.Connections {
		if _, ok := a.cfg.Get(c); !ok {
			a.qform.Err = fmt.Sprintf(i18n.T("queries.error.connection"), c)
			return
		}
	}
	if i := a.cfg.QueryConflict(q, res.Index); i >= 0 {
		a.qform.Err = fmt.Sprintf(i18n.T("queries.error.exists"), q.Name)
		return
	}
	index := a.cfg.PutQuery(res.Index, q)
	a.qform = nil
	if err := a.cfg.Save(); err != nil {
		a.setErr(fmt.Sprintf(i18n.T("status.error.configsave"), err.Error()))
	} else {
		a.setOK(fmt.Sprintf(i18n.T("queries.status.saved"), q.Name))
	}
	if a.side != nil {
		a.side.filter = ""
		a.sideSelect(index)
	}
}

func (a *App) deleteQuery(e sideEntry) {
	a.cfg.DeleteQuery(e.index)
	if err := a.cfg.Save(); err != nil {
		a.setErr(fmt.Sprintf(i18n.T("status.error.configsave"), err.Error()))
	} else {
		a.setOK(fmt.Sprintf(i18n.T("queries.status.deleted"), e.macro.Name))
	}
	a.sideMove(0)
}

// ------------------------------------------------------------------ view

var sideSelStyle = lipgloss.NewStyle().Bold(true).Foreground(colAccent)

// sideView renders the panel, sideWidth x h (border included).
func (a *App) sideView(h int) string {
	s := a.side
	sw := a.sideWidth()
	w, bodyH := maxInt(8, sw-4), maxInt(4, h-2) // border and padding excluded

	entries := a.sideEntries()
	s.cursor = clampInt(s.cursor, 0, maxInt(0, len(entries)-1))
	footer := a.sideFooter(w)

	var lines []string
	if len(entries) == 0 {
		text := i18n.T("queries.empty")
		if s.filter != "" {
			text = i18n.T("queries.nomatch")
		}
		lines = strings.Split(dimText.Width(w).Render(text), "\n")
	} else {
		// the list takes up to half of the panel, the preview the rest
		listH := clampInt(len(entries), 1, maxInt(3, (bodyH-len(footer)-2)/2))
		top := paneScroll(s.cursor, listH, len(entries))
		for i := top; i < top+listH && i < len(entries); i++ {
			e := entries[i]
			line := fitCell(e.macro.Signature(), w-2)
			switch {
			case i == s.cursor && a.sideFocus:
				line = headerSelStyle.Render("▸ " + line)
			case i == s.cursor:
				line = sideSelStyle.Render("▸ " + line)
			case !e.usable:
				line = dimText.Render("  " + line)
			default:
				line = "  " + line
			}
			lines = append(lines, line)
		}
		lines = append(lines, dimText.Render(strings.Repeat("─", w)))
		lines = append(lines, a.sidePreview(entries[s.cursor], w)...)
	}

	// the footer sticks to the bottom
	room := maxInt(0, bodyH-len(footer)-1)
	if len(lines) > room {
		lines = lines[:room]
	}
	for len(lines) < room {
		lines = append(lines, "")
	}
	lines = append(lines, dimText.Render(strings.Repeat("─", w)))
	lines = append(lines, footer...)

	border, titleStyle := dimBorder, dimText
	if a.sideFocus {
		border = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colAccent)
		titleStyle = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	}
	box := border.Padding(0, 1).Width(sw - 2).Height(bodyH).Render(strings.Join(lines, "\n"))
	out := strings.Split(box, "\n")
	out[0] = overlayTitle(out[0], titleStyle.Render(" "+i18n.T("queries.title")+" "), 2)
	return strings.Join(out, "\n")
}

// sidePreview describes a query: its signature, its description, where it
// is available, then its SQL.
func (a *App) sidePreview(e sideEntry, w int) []string {
	// the whole signature: the list cuts the long ones
	lines := strings.Split(sideSelStyle.Render(ansi.Hardwrap(e.macro.Signature(), w, true)), "\n")
	if e.query.Description != "" {
		lines = append(lines, strings.Split(lipgloss.NewStyle().Width(w).Render(e.query.Description), "\n")...)
	}
	where := i18n.T("queries.connections.all")
	if !e.query.Global() {
		where = strings.Join(e.query.Connections, ", ")
	}
	scope := truncLine(dimText.Render(i18n.T("queries.connections")+" ")+where, w)
	if !e.usable {
		scope = truncLine(statusBad.Render(i18n.T("queries.connections")+" "+where), w)
	}
	lines = append(lines, scope, "")
	sql := strings.ReplaceAll(string(e.query.SQL), "\t", "    ")
	return append(lines, strings.Split(ansi.Hardwrap(sql, w, true), "\n")...)
}

// sideFooter lists the keys of the panel, wrapped on whole segments.
func (a *App) sideFooter(w int) []string {
	s := a.side
	switch {
	case s.confirm:
		name := ""
		if e, ok := a.sideCurrent(); ok {
			name = e.macro.Name
		}
		return []string{truncLine(statusBad.Render(fmt.Sprintf(i18n.T("queries.confirm.delete"), name)), w)}
	case s.filtering:
		return []string{truncLine("/"+s.filter+"▌  "+dimText.Render(i18n.T("navigator.hint.filter")), w)}
	case !a.sideFocus:
		return []string{truncLine(dimText.Render(i18n.T("queries.hint.unfocused")), w)}
	}
	segs := strings.Split(i18n.T("queries.hint.focused"), " · ")
	var out []string
	line := ""
	if s.filter != "" {
		line = "/" + s.filter
	}
	for _, seg := range segs {
		next := seg
		if line != "" {
			next = line + " · " + seg
		}
		if line != "" && lipgloss.Width(next) > w {
			out = append(out, line)
			next = seg
		}
		line = next
	}
	out = append(out, line)
	for i := range out {
		out[i] = dimText.Render(truncLine(out[i], w))
	}
	return out
}
