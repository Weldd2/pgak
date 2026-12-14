package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/i18n"
	"github.com/Weldd2/pgak/internal/ui/editor"
	"github.com/Weldd2/pgak/internal/usage"
)

// The navigator browses connection → database → schema → table like the
// directories of a file manager (yazi, ranger): three panes side by side,
// the parent level on the left, the current level in the middle, a preview
// of the highlighted entry (its children) on the right. h goes up, l goes
// down — connecting, switching database or schema on the way — and l on a
// table runs its action.
//
// The path is always the app's own state: the parent of the database level
// is the open connection, the parent of the tables is the current schema.
// Going down into another entry switches to it, so there is no separate
// "browsing" path to keep in sync.

type navLevel int

const (
	lvlConn navLevel = iota
	lvlDB
	lvlSchema
	lvlTable
)

// navPending is the connection (or database switch) started by l and still
// running: the navigator stays open and shows it, and descends into it when
// it succeeds (descend) or stays on it with the error when it fails.
type navPending struct {
	level   navLevel
	name    string
	descend bool
}

// Navigator is the state of the navigator modal; what it lists comes from
// the App (connections, databases, schemas, schema cache, usage).
type Navigator struct {
	level     navLevel
	cursor    int // in the filtered entries of the current level
	scroll    int
	filter    string
	filtering bool   // typing the filter (/)
	before    string // entry highlighted when / was typed
	action    string // l / ↵ action on a table: select, columns, count, indexes

	pending *navPending

	// Schemas other than the current one, loaded for the preview while
	// navigating (the current one is a.schemaInfo). Dropped with the
	// navigator, and when the connection or the database changes (gen).
	gen     int
	cache   map[string]*db.SchemaInfo
	loading map[string]bool
	failed  map[string]string
}

// navSchemaMsg is the outcome of a schema loaded for the navigator preview.
type navSchemaMsg struct {
	nav    *Navigator
	gen    int
	client *db.Client
	schema string
	info   *db.SchemaInfo
	err    error
}

// navLoadCmd loads a schema for the navigator. It does not make the app
// busy: the client serializes it with any statement (its mutex), and the
// navigator only opens when nothing runs.
func navLoadCmd(n *Navigator, client *db.Client, schema string) tea.Cmd {
	gen := n.gen
	return func() tea.Msg {
		info, err := client.LoadSchema(context.Background(), schema)
		return navSchemaMsg{nav: n, gen: gen, client: client, schema: schema, info: info, err: err}
	}
}

// navEntry is a line of a level: the name and its marker (★ pinned table or
// schema, ● the current connection / database / schema).
type navEntry struct {
	name string
	mark string
}

// canOpenNavigator reports whether space opens the navigator in the focused
// zone: the editor in normal mode with no command being typed (count,
// register, operator, f/t/r argument, prefix, search prompt — the same
// guard as esc), the results grid when idle. Elsewhere space keeps its
// meaning. Window mode and the header always open it (handleKey).
func (a *App) canOpenNavigator() bool {
	switch a.zone {
	case ZoneEditor:
		return a.ed.Mode() == editor.Normal && a.ed.PendingKeys() == ""
	case ZoneResults:
		return a.resIdle()
	}
	return false
}

// isSpace reports whether a key string is the space bar.
func isSpace(key string) bool { return key == " " || key == "space" }

// openNavigator opens the navigator on a level (the deepest one available
// when it is not: without a connection, the connections), the cursor on the
// current entry — on the first (best ranked) table at the table level.
// action is the l / ↵ action on a table ("" = select).
func (a *App) openNavigator(level navLevel, action string) tea.Cmd {
	if action == "" {
		action = "select"
	}
	a.nav = &Navigator{
		action:  action,
		cache:   map[string]*db.SchemaInfo{},
		loading: map[string]bool{},
		failed:  map[string]string{},
	}
	if a.client == nil {
		level = lvlConn
	}
	a.navGoto(level, a.navCurrent(level))
	return a.navNeeds()
}

// navCurrent is the entry of a level the app is on ("" at the table level).
func (a *App) navCurrent(level navLevel) string {
	switch level {
	case lvlConn:
		if a.client != nil {
			return a.connName
		}
	case lvlDB:
		return a.database
	case lvlSchema:
		return a.schema
	}
	return ""
}

// navGoto moves to a level, clears the filter and puts the cursor on sel
// (the first entry when it is not listed).
func (a *App) navGoto(level navLevel, sel string) {
	n := a.nav
	n.level, n.filter, n.filtering = level, "", false
	n.cursor, n.scroll = 0, 0
	if level == lvlSchema && sel == a.schema {
		sel = a.schemaLanding()
	}
	a.navSelect(sel)
}

// schemaLanding is the schema the cursor lands on when arriving on the
// schema level: the current one, except that while the app still sits on
// the default "public" and it is not pinned, the first pinned schema is
// preferred — pinned schemas are where the user wants to go next.
func (a *App) schemaLanding() string {
	key := a.schemaPinKey()
	if a.schema != "public" || a.usage.Pinned(key, a.schema) {
		return a.schema
	}
	for _, e := range a.rankedSchemas() { // pinned first
		if a.usage.Pinned(key, e.name) {
			return e.name
		}
		break
	}
	return a.schema
}

// navSelect puts the cursor on the named entry of the current level, if it
// is listed; otherwise the cursor is only kept in range.
func (a *App) navSelect(name string) {
	vis := a.navVisible()
	for i, e := range vis {
		if e.name == name {
			a.nav.cursor = i
			return
		}
	}
	a.nav.cursor = clampInt(a.nav.cursor, 0, maxInt(0, len(vis)-1))
}

// navInfo is the description of a schema of the current database: the
// app's cache for the current schema, else the navigator's.
func (a *App) navInfo(schema string) *db.SchemaInfo {
	if a.schemaInfo != nil && a.schemaInfo.Schema == schema {
		return a.schemaInfo
	}
	if a.nav != nil {
		return a.nav.cache[schema]
	}
	return nil
}

// sortedConnections lists the saved connections, last opened first; the
// ones never opened keep the config order after.
func (a *App) sortedConnections() []config.Connection {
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
	return conns
}

// rankedTables lists the tables of a schema of the current database, pinned
// first, then the most used, then the others (usage.Rank), each with its ★.
func (a *App) rankedTables(info *db.SchemaInfo) []navEntry {
	key := usage.Key(a.database, info.Schema)
	ranked := a.usage.Rank(key, info.Tables)
	out := make([]navEntry, len(ranked))
	for i, t := range ranked {
		out[i] = navEntry{name: t}
		if a.usage.Pinned(key, t) {
			out[i].mark = "★"
		}
	}
	return out
}

// schemaPinKey is the usage store key holding the pinned schemas of the
// current database: the table keys are "database/schema" with a schema, so
// "database/" cannot collide with them. Like table pins, it is shared by
// every connection to a database of that name.
func (a *App) schemaPinKey() string { return usage.Key(a.database, "") }

// rankedSchemas lists the schemas of the current database, pinned first.
// The marker column shows ● on the current schema and ★ on pinned ones; it
// is two cells wide as soon as a schema is pinned, so names stay aligned.
func (a *App) rankedSchemas() []navEntry {
	key := a.schemaPinKey()
	ranked := a.usage.Rank(key, a.schemas)
	if len(ranked) != len(a.schemas) { // no store
		ranked = a.schemas
	}
	anyPinned := false
	for _, s := range ranked {
		anyPinned = anyPinned || a.usage.Pinned(key, s)
	}
	out := make([]navEntry, len(ranked))
	for i, s := range ranked {
		cur, pin := "", ""
		if s == a.schema {
			cur = "●"
		}
		if a.usage.Pinned(key, s) {
			pin = "★"
		}
		if anyPinned {
			if cur == "" {
				cur = " "
			}
			if pin == "" {
				pin = " "
			}
		}
		out[i] = navEntry{name: s, mark: cur + pin}
	}
	return out
}

// navEntries lists a level, unfiltered.
func (a *App) navEntries(level navLevel) []navEntry {
	cur := a.navCurrent(level)
	plain := func(names []string) []navEntry {
		out := make([]navEntry, len(names))
		for i, s := range names {
			out[i] = navEntry{name: s}
			if s == cur {
				out[i].mark = "●"
			}
		}
		return out
	}
	switch level {
	case lvlConn:
		conns := a.sortedConnections()
		names := make([]string, len(conns))
		for i, c := range conns {
			names[i] = c.Name
		}
		return plain(names)
	case lvlDB:
		return plain(a.databases)
	case lvlSchema:
		return a.rankedSchemas()
	}
	if info := a.navInfo(a.schema); info != nil {
		return a.rankedTables(info)
	}
	return nil
}

// navVisible lists the current level, filtered.
func (a *App) navVisible() []navEntry {
	all := a.navEntries(a.nav.level)
	if a.nav.filter == "" {
		return all
	}
	var out []navEntry
	for _, e := range all {
		if fuzzyMatch(a.nav.filter, e.name) {
			out = append(out, e)
		}
	}
	return out
}

// navHighlighted is the entry under the cursor.
func (a *App) navHighlighted() (string, bool) {
	vis := a.navVisible()
	if a.nav.cursor < 0 || a.nav.cursor >= len(vis) {
		return "", false
	}
	return vis[a.nav.cursor].name, true
}

// navNeeds starts the schema loads the navigator is waiting for: the
// current schema at the table level when it is not cached yet, the
// highlighted schema at the schema level (for its preview).
func (a *App) navNeeds() tea.Cmd {
	n := a.nav
	if n == nil || a.client == nil {
		return nil
	}
	var schema string
	switch n.level {
	case lvlTable:
		schema = a.schema
	case lvlSchema:
		schema, _ = a.navHighlighted()
	}
	if schema == "" || a.navInfo(schema) != nil || n.loading[schema] || n.failed[schema] != "" {
		return nil
	}
	n.loading[schema] = true
	return navLoadCmd(n, a.client, schema)
}

// navSchemaLoaded files a schema loaded for the navigator. A load for the
// current schema also fills the app's cache when it is still empty (the
// completion gets it too); a stale answer (other connection, database or
// navigator) is otherwise dropped.
func (a *App) navSchemaLoaded(msg navSchemaMsg) (tea.Model, tea.Cmd) {
	if msg.client != a.client {
		return a, nil
	}
	if msg.err == nil && msg.info != nil && msg.schema == a.schema && !a.schemaInfoReady() {
		a.applySchemaInfo(msg.info)
	}
	n := a.nav
	if n == nil || msg.nav != n || msg.gen != n.gen {
		return a, nil
	}
	sel, _ := a.navHighlighted()
	delete(n.loading, msg.schema)
	if msg.err != nil {
		n.failed[msg.schema] = msg.err.Error()
	} else {
		n.cache[msg.schema] = msg.info
	}
	if n.level == lvlTable && sel == "" {
		n.cursor = 0 // the tables just arrived: on the best ranked one
	} else {
		a.navSelect(sel)
	}
	return a, a.navNeeds()
}

// reset drops what the navigator knows of the previous connection or
// database: loaded schemas and loads still running.
func (n *Navigator) reset() {
	n.gen++
	n.cache = map[string]*db.SchemaInfo{}
	n.loading = map[string]bool{}
	n.failed = map[string]string{}
}

// ------------------------------------------------------------------ keys

// navKey handles a key while the navigator is open.
func (a *App) navKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := a.nav
	key := msg.String()

	if n.filtering {
		sel, _ := a.navHighlighted()
		switch key {
		case "enter": // keep the filter, back to the list
			n.filtering = false
		case "esc": // drop the filter, back on the entry highlighted
			if sel == "" {
				sel = n.before
			}
			n.filter, n.filtering = "", false
			a.navSelect(sel)
		case "backspace":
			if rs := []rune(n.filter); len(rs) > 0 {
				n.filter = string(rs[:len(rs)-1])
				n.cursor = 0
			}
		case "up", "ctrl+p", "ctrl+k":
			a.navMove(-1)
		case "down", "ctrl+n", "ctrl+j":
			a.navMove(1)
		default:
			switch msg.Type {
			case tea.KeyRunes:
				n.filter += string(msg.Runes)
				n.cursor = 0
			case tea.KeySpace:
				n.filter += " "
				n.cursor = 0
			}
		}
		return a, a.navNeeds()
	}

	switch key {
	case "esc", "q":
		a.nav = nil
		return a, nil
	case "j", "down", "ctrl+n":
		a.navMove(1)
	case "k", "up", "ctrl+p":
		a.navMove(-1)
	case "g", "home":
		n.cursor = 0
	case "G", "end":
		n.cursor = maxInt(0, len(a.navVisible())-1)
	case "ctrl+d":
		a.navMove(maxInt(1, a.navBodyHeight()/2))
	case "ctrl+u":
		a.navMove(-maxInt(1, a.navBodyHeight()/2))
	case "h", "left":
		if n.level > lvlConn {
			a.navGoto(n.level-1, a.navCurrent(n.level-1))
		}
	case "l", "right", "enter":
		return a.navOpen()
	case "/":
		n.filtering = true
		n.before, _ = a.navHighlighted()
	default:
		switch n.level {
		case lvlTable:
			return a.navTableKey(key)
		case lvlConn:
			return a.navConnKey(key)
		case lvlSchema:
			a.navSchemaKey(key)
		}
	}
	return a, a.navNeeds()
}

func (a *App) navMove(d int) {
	a.nav.cursor = clampInt(a.nav.cursor+d, 0, maxInt(0, len(a.navVisible())-1))
}

// navOpen goes down into the highlighted entry (l / → / ↵). Into the entry
// the app is already on, it only descends; into another connection or
// database it connects first (asynchronously, the navigator stays open);
// into another schema it switches to it; on a table it runs the action.
func (a *App) navOpen() (tea.Model, tea.Cmd) {
	n := a.nav
	name, ok := a.navHighlighted()
	if !ok {
		return a, nil
	}
	switch n.level {
	case lvlConn:
		if a.client != nil && name == a.connName {
			a.navGoto(lvlDB, a.database)
			return a, a.navNeeds()
		}
		c, ok := a.cfg.Get(name)
		if !ok {
			return a, nil
		}
		n.pending = &navPending{level: lvlConn, name: name, descend: true}
		a.setOK(fmt.Sprintf(i18n.T("status.connecting"), name))
		return a, connectCmd(a.begin(), c, "")
	case lvlDB:
		if name == a.database {
			a.navGoto(lvlSchema, a.schema)
			return a, a.navNeeds()
		}
		c, ok := a.cfg.Get(a.connName)
		if !ok {
			a.setErr(fmt.Sprintf(i18n.T("status.error.unknown"), a.connName))
			return a, nil
		}
		n.pending = &navPending{level: lvlDB, name: name, descend: true}
		a.setOK(fmt.Sprintf(i18n.T("status.connecting"), name))
		return a, connectCmd(a.begin(), c, name)
	case lvlSchema:
		var cmd tea.Cmd
		if name != a.schema {
			cmd = a.switchSchema(name)
		}
		a.navGoto(lvlTable, "")
		return a, tea.Batch(cmd, a.navNeeds())
	}
	a.nav = nil
	return a.handleTablePicked(n.action, name)
}

// switchSchema makes name the current schema: search_path banner, schema
// cache (from the navigator when it already loaded it, reloaded anyway),
// session.
func (a *App) switchSchema(name string) tea.Cmd {
	var known *db.SchemaInfo
	if a.nav != nil {
		known = a.nav.cache[name]
	}
	a.schema = name
	a.schemaInfo = nil
	if known != nil {
		a.applySchemaInfo(known)
	}
	a.updateBanner()
	a.setOK(fmt.Sprintf("%s: %s", i18n.T("header.schema"), a.schema))
	a.saveSession()
	if a.client == nil {
		return nil
	}
	return completionsCmd(a.client, a.schema)
}

// navTableKey runs a table action key: c / n / x run their query and close
// the navigator, y copies the qualified name, m pins (the navigator stays,
// the cursor follows the table to its new rank).
func (a *App) navTableKey(key string) (tea.Model, tea.Cmd) {
	table, ok := a.navHighlighted()
	if !ok {
		return a, nil
	}
	if act, ok := tableKeyActions[key]; ok {
		a.nav = nil
		return a.handleTablePicked(act, table)
	}
	switch key {
	case "y":
		name := db.QuoteIdent(a.schema) + "." + db.QuoteIdent(table)
		if err := editor.WriteClipboard(name); err != nil {
			a.setErr(fmt.Sprintf(i18n.T("status.error.clipboard"), err.Error()))
			return a, nil
		}
		a.nav = nil
		a.hitTable(table)
		a.setOK(fmt.Sprintf(i18n.T("status.copied"), name))
	case "m":
		pinned := a.usage.TogglePin(a.usageKey(), table)
		a.saveUsage()
		a.navSelect(table)
		if pinned {
			a.setOK(fmt.Sprintf(i18n.T("status.table.pinned"), table))
		} else {
			a.setOK(fmt.Sprintf(i18n.T("status.table.unpinned"), table))
		}
	}
	return a, nil
}

// navSchemaKey runs a schema action key: m pins / unpins the highlighted
// schema (the cursor follows it to its new rank).
func (a *App) navSchemaKey(key string) {
	schema, ok := a.navHighlighted()
	if !ok || key != "m" {
		return
	}
	pinned := a.usage.TogglePin(a.schemaPinKey(), schema)
	a.saveUsage()
	a.navSelect(schema)
	if pinned {
		a.setOK(fmt.Sprintf(i18n.T("status.table.pinned"), schema))
	} else {
		a.setOK(fmt.Sprintf(i18n.T("status.table.unpinned"), schema))
	}
}

// navConnKey runs a connection action key: e edits the highlighted
// connection, n creates one (the form opens over the navigator, which is
// back once it closes), x deletes it.
func (a *App) navConnKey(key string) (tea.Model, tea.Cmd) {
	name, has := a.navHighlighted()
	switch key {
	case "e":
		if c, ok := a.cfg.Get(name); has && ok {
			a.form = NewConnForm(&c)
			a.form.SetSize(a.modalWidth(), a.modalHeight())
		}
	case "n":
		a.form = NewConnForm(nil)
		a.form.SetSize(a.modalWidth(), a.modalHeight())
	case "x":
		if has {
			a.deleteConnection(name)
			a.navSelect("")
		}
	}
	return a, nil
}

// deleteConnection removes a saved connection, its stored password and its
// place in the last-opened list.
func (a *App) deleteConnection(name string) {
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
}

// navWait makes the open navigator, if any, wait for the connection that
// starts: it shows it on the entry and descends into it once open.
func (a *App) navWait(name string, descend bool) {
	if a.nav != nil {
		a.nav.pending = &navPending{level: lvlConn, name: name, descend: descend}
	}
}

// navConnected updates the navigator with the outcome of a connection: on
// success it lists the new connection / database and descends into it when
// the navigator asked for it; on failure it stays where it was, the cursor
// on the entry that failed (the error is in the status bar).
func (a *App) navConnected(p *navPending, ok bool) {
	n := a.nav
	if !ok {
		if p != nil {
			a.navSelect(p.name)
		}
		return
	}
	n.reset()
	switch {
	case p != nil && p.descend:
		a.navGoto(p.level+1, a.navCurrent(p.level+1))
	case p != nil:
		a.navSelect(p.name)
	default:
		a.navSelect(a.navCurrent(n.level))
	}
}

// ---------------------------------------------------------------- render

const (
	navSep          = " │ "
	navParentMin    = 80 // inner width from which the parent pane shows
	navPreviewMin   = 40 // inner width from which the preview pane shows
	navChrome       = 4  // title, two separators, footer
	navMaxWidth     = 120
	navMaxBodyLines = 26
)

// navWidth / navHeight are the inner size of the navigator box (border and
// padding excluded); the box keeps the status bar visible below it.
func (a *App) navWidth() int { return clampInt(a.width-6, 20, navMaxWidth) }

func (a *App) navHeight() int { return clampInt(a.height-5, navChrome+1, navChrome+navMaxBodyLines) }

func (a *App) navBodyHeight() int { return a.navHeight() - navChrome }

// navPanes returns the widths of the parent, current and preview panes (0 =
// not shown): about 1 : 2 : 3; the parent goes first when the box narrows,
// then the preview.
func (a *App) navPanes() (int, int, int) {
	w := a.navWidth()
	sw := len([]rune(navSep))
	switch {
	case w >= navParentMin:
		avail := w - 2*sw
		p := avail / 6
		c := avail / 3
		return p, c, avail - p - c
	case w >= navPreviewMin:
		avail := w - sw
		c := avail * 2 / 5
		return 0, c, avail - c
	}
	return 0, w, 0
}

// fitCell cuts a plain string to w cells (… when cut) and pads it.
func fitCell(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) > w {
		s = runewidth.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", maxInt(0, w-runewidth.StringWidth(s)))
}

// entryText is the plain text of an entry: marker column, then the name.
func entryText(e navEntry) string {
	mark := e.mark
	if mark == "" {
		mark = " "
	}
	return mark + " " + e.name
}

// paneScroll is the first line shown for a cursor kept visible in h lines.
func paneScroll(cursor, h, total int) int {
	if cursor < h {
		return 0
	}
	return clampInt(cursor-h+1, 0, maxInt(0, total-h))
}

// navView renders the navigator, navWidth x navHeight.
func (a *App) navView() string {
	n := a.nav
	w, bh := a.navWidth(), a.navBodyHeight()
	pw, cw, vw := a.navPanes()
	curStyle := lipgloss.NewStyle().Reverse(true)

	// current level
	vis := a.navVisible()
	n.cursor = clampInt(n.cursor, 0, maxInt(0, len(vis)-1))
	// the list scrolls only to keep the cursor visible
	if n.cursor < n.scroll {
		n.scroll = n.cursor
	}
	if n.cursor >= n.scroll+bh {
		n.scroll = n.cursor - bh + 1
	}
	n.scroll = clampInt(n.scroll, 0, maxInt(0, len(vis)-bh))
	cur := make([]string, bh)
	for i := range cur {
		idx := n.scroll + i
		switch {
		case idx < len(vis):
			text := entryText(vis[idx])
			if n.pending != nil && a.busy && idx == n.cursor && vis[idx].name == n.pending.name {
				text += "  " + i18n.T("navigator.connecting")
			}
			if idx == n.cursor {
				cur[i] = curStyle.Render(fitCell(text, cw))
			} else {
				cur[i] = fitCell(text, cw)
			}
		case i == 0 && len(vis) == 0:
			cur[i] = dimText.Render(fitCell(a.navEmptyText(), cw))
		default:
			cur[i] = fitCell("", cw)
		}
	}

	// parent level, the entry we are in highlighted
	var parent []string
	if pw > 0 {
		parent = make([]string, bh)
		if n.level > lvlConn {
			entries := a.navEntries(n.level - 1)
			in := a.navCurrent(n.level - 1)
			at := 0
			for i, e := range entries {
				if e.name == in {
					at = i
				}
			}
			off := paneScroll(at, bh, len(entries))
			for i := range parent {
				idx := off + i
				switch {
				case idx >= len(entries):
					parent[i] = fitCell("", pw)
				case entries[idx].name == in:
					parent[i] = accText.Bold(true).Render(fitCell(entryText(entries[idx]), pw))
				default:
					parent[i] = dimText.Render(fitCell(entryText(entries[idx]), pw))
				}
			}
		} else {
			for i := range parent {
				parent[i] = fitCell("", pw)
			}
		}
	}

	// preview of the highlighted entry
	var preview []string
	if vw > 0 {
		var lines []string
		if name, ok := a.navHighlighted(); ok {
			lines = strings.Split(a.navPreview(n.level, name), "\n")
		}
		preview = make([]string, bh)
		for i := range preview {
			if i < len(lines) {
				preview[i] = fitCell(lines[i], vw)
			} else {
				preview[i] = fitCell("", vw)
			}
		}
	}

	sep := dimText.Render(navSep)
	var sb strings.Builder
	sb.WriteString(truncLine(a.navTitle(), w))
	sb.WriteByte('\n')
	sb.WriteString(dimText.Render(navRule(pw, cw, vw, "┬")))
	for i := 0; i < bh; i++ {
		sb.WriteByte('\n')
		var row []string
		if pw > 0 {
			row = append(row, parent[i])
		}
		row = append(row, cur[i])
		if vw > 0 {
			row = append(row, preview[i])
		}
		sb.WriteString(strings.Join(row, sep))
	}
	sb.WriteByte('\n')
	sb.WriteString(dimText.Render(navRule(pw, cw, vw, "┴")))
	sb.WriteByte('\n')
	sb.WriteString(dimText.Render(a.navFooter(w)))
	return sb.String()
}

// navRule is a horizontal line across the panes, joint at each separator.
func navRule(pw, cw, vw int, joint string) string {
	var parts []string
	for _, x := range []int{pw, cw, vw} {
		if x > 0 {
			parts = append(parts, strings.Repeat("─", x))
		}
	}
	return strings.Join(parts, "─"+joint+"─")
}

// navTitle is the breadcrumb of the level being browsed (connection /
// database / schema), then the name of the level and, on the tables, the
// l / ↵ action.
func (a *App) navTitle() string {
	n := a.nav
	path := []string{a.connName, a.database, a.schema}[:n.level]
	var crumb string
	if len(path) > 0 {
		crumb = accText.Bold(true).Render(strings.Join(path, " / ")) + dimText.Render(" · ")
	}
	var name string
	switch n.level {
	case lvlConn:
		name = i18n.T("modal.connections")
	case lvlDB:
		name = i18n.T("modal.databases")
	case lvlSchema:
		name = i18n.T("modal.schemas")
	default:
		name = fmt.Sprintf(i18n.T("modal.tables.default"), i18n.T("navigator.tables"), tableActionLabel(n.action))
	}
	return crumb + lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81")).Render(name)
}

// navEmptyText is shown in the middle pane when a level lists nothing.
func (a *App) navEmptyText() string {
	n := a.nav
	switch {
	case n.filter != "":
		return i18n.T("navigator.nomatch")
	case n.level == lvlTable && n.failed[a.schema] != "":
		return fmt.Sprintf(i18n.T("navigator.error"), n.failed[a.schema])
	case n.level == lvlTable && a.navInfo(a.schema) == nil:
		return i18n.T("navigator.loading")
	}
	return i18n.T("navigator.empty")
}

// navFooter lists the keys of the level: its actions first, so that they
// survive a narrow box; whole segments only, "…" when some are left out.
func (a *App) navFooter(w int) string {
	n := a.nav
	if n.filtering {
		return truncLine("/"+n.filter+"▌  "+i18n.T("navigator.hint.filter"), w)
	}
	var segs []string
	switch n.level {
	case lvlConn:
		segs = []string{"l " + i18n.T("navigator.connect"), "e " + i18n.T("modal.actions.edit"),
			"n " + i18n.T("modal.actions.new"), "x " + i18n.T("modal.actions.delete")}
	case lvlDB:
		segs = []string{"l " + i18n.T("navigator.open")}
	case lvlSchema:
		segs = []string{"l " + i18n.T("navigator.open"), "m " + i18n.T("tables.action.pin")}
	default:
		segs = []string{"l " + tableActionLabel(n.action), "c " + tableActionLabel("columns"),
			"n " + tableActionLabel("count"), "x " + tableActionLabel("indexes"),
			"y " + i18n.T("tables.action.copy"), "m " + i18n.T("tables.action.pin")}
	}
	segs = append(segs, i18n.T("navigator.hint.move"))
	foot := ""
	if n.filter != "" {
		foot = "/" + n.filter + " · "
	}
	for i, s := range segs {
		if i > 0 {
			s = " · " + s
		}
		if lipgloss.Width(foot+s) > w-2 {
			return truncLine(foot+" …", w)
		}
		foot += s
	}
	return foot
}

// navPreview describes the children of an entry, from what is already known
// (no query, except the lazy load of another schema of the database).
func (a *App) navPreview(level navLevel, name string) string {
	switch level {
	case lvlConn:
		return a.connPreview(name)
	case lvlDB:
		if name != a.database || a.client == nil {
			return i18n.T("navigator.preview.dbhint")
		}
		return listPreview(i18n.T("navigator.preview.schemas"), a.navEntries(lvlSchema))
	case lvlSchema:
		if msg := a.nav.failed[name]; msg != "" {
			return fmt.Sprintf(i18n.T("navigator.error"), msg)
		}
		info := a.navInfo(name)
		if info == nil {
			return i18n.T("navigator.loading")
		}
		return listPreview(i18n.T("navigator.preview.tables"), a.rankedTables(info))
	}
	return tablePreview(a.navInfo(a.schema), name)
}

// listPreview is a count title then one entry per line.
func listPreview(title string, entries []navEntry) string {
	lines := []string{fmt.Sprintf(title, len(entries))}
	for _, e := range entries {
		lines = append(lines, entryText(e))
	}
	return strings.Join(lines, "\n")
}

// connPreview shows the settings of a saved connection and, for the open
// one, its databases. Nothing is dialed.
func (a *App) connPreview(name string) string {
	c, ok := a.cfg.Get(name)
	if !ok {
		return ""
	}
	yesNo := func(b bool) string {
		if b {
			return i18n.T("navigator.yes")
		}
		return i18n.T("navigator.no")
	}
	rows := [][2]string{
		{i18n.T("navigator.conn.server"), fmt.Sprintf("%s:%d", c.Host, defaultPort(c.Port))},
		{i18n.T("navigator.conn.user"), c.User},
		{i18n.T("navigator.conn.database"), orDash(c.Database)},
		{i18n.T("navigator.conn.sslmode"), orDash(c.SSLMode)},
		{i18n.T("navigator.conn.readonly"), yesNo(c.ReadOnly)},
		{i18n.T("navigator.conn.confirm"), yesNo(c.Confirm)},
		{i18n.T("navigator.conn.color"), orDash(c.Color)},
	}
	labW := 0
	for _, r := range rows {
		labW = maxInt(labW, runewidth.StringWidth(r[0]))
	}
	var lines []string
	for _, r := range rows {
		lines = append(lines, padCell(r[0], labW)+"  "+r[1])
	}
	if a.client != nil && name == a.connName {
		lines = append(lines, "", listPreview(i18n.T("navigator.preview.databases"), a.navEntries(lvlDB)))
	}
	return strings.Join(lines, "\n")
}
