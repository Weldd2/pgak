package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/Weldd2/pgak/internal/i18n"
)

// Results is a vim-navigable table of query results.
type Results struct {
	Cols []string
	Rows [][]string
	Err  string // error message shown instead of a table (failed statement)

	curRow, curCol       int
	scrollRow, scrollCol int
	widths               []int

	pendingY bool
	pendingG bool
	count    int // count prefix (0 = none)

	searching                    bool   // typing in the / prompt
	searchInput                  string // text being typed
	searchQuery                  string // committed (or live) query
	searchOrigRow, searchOrigCol int    // cursor position when / was pressed

	width, height int
	focused       bool

	Status string // transient message (yank feedback), read by the app

	// cell editing (i / c): CanEdit, when set, vetoes the edition of a
	// column with a user-facing error; edit holds the committed value
	CanEdit func(col int) error
	// InsertSQL, when set, renders rows as an INSERT statement for the table
	// column col comes from (yi / yI)
	InsertSQL func(col int, rows [][]string) string
	editing   bool
	editBuf   []rune
	editCur   int
	edit      *CellEdit

	// row insertion (o / p): see results_draft.go
	draft      *draftRow
	rowAction  RowAction
	draftStyle lipgloss.Style

	headStyle  lipgloss.Style
	cellStyle  lipgloss.Style
	curStyle   lipgloss.Style
	rowStyle   lipgloss.Style
	dimStyle   lipgloss.Style
	matchStyle lipgloss.Style
	errStyle   lipgloss.Style

	editStyle    lipgloss.Style
	editCurStyle lipgloss.Style
}

func NewResults() *Results {
	return &Results{
		headStyle:  lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("150")),
		curStyle:   lipgloss.NewStyle().Reverse(true).Bold(true),
		rowStyle:   lipgloss.NewStyle().Background(lipgloss.Color("236")),
		dimStyle:   lipgloss.NewStyle().Foreground(lipgloss.Color("240")),
		matchStyle: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("221")),
		errStyle:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("203")),

		draftStyle:   lipgloss.NewStyle().Foreground(lipgloss.Color("114")),
		editStyle:    lipgloss.NewStyle().Background(lipgloss.Color("71")).Foreground(lipgloss.Color("231")),
		editCurStyle: lipgloss.NewStyle().Reverse(true),
	}
}

const (
	maxColWidth = 40
	minColWidth = 3
)

func (r *Results) SetSize(w, h int)  { r.width, r.height = w, h }
func (r *Results) SetFocused(b bool) { r.focused = b }

func (r *Results) SetData(cols []string, rows [][]string) {
	r.Cols = cols
	r.Rows = rows
	r.Err = ""
	r.curRow, r.curCol = 0, 0
	r.scrollRow, r.scrollCol = 0, 0
	r.pendingY, r.pendingG = false, false
	r.searching, r.searchInput, r.searchQuery = false, "", ""
	r.CancelEdit()
	r.draft, r.rowAction = nil, RowNone
	r.widths = make([]int, len(cols))
	for i, c := range cols {
		r.widths[i] = clampInt(runewidth.StringWidth(c), minColWidth, maxColWidth)
	}
	for _, row := range rows {
		for i, v := range row {
			if i >= len(r.widths) {
				continue
			}
			w := runewidth.StringWidth(v)
			if w > r.widths[i] {
				r.widths[i] = clampInt(w, minColWidth, maxColWidth)
			}
		}
	}
}

// SetError makes the view display an error message instead of a table.
func (r *Results) SetError(msg string) {
	r.SetData(nil, nil)
	r.Err = msg
}

func (r *Results) Empty() bool { return len(r.Cols) == 0 }

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// PendingKeys shows pending multi-key state for the status bar.
func (r *Results) PendingKeys() string {
	if r.searching {
		return "/" + r.searchInput + "▌"
	}
	s := ""
	if r.count > 0 {
		s += strconv.Itoa(r.count)
	}
	if r.pendingY {
		s += "y"
	}
	if r.pendingG {
		s += "g"
	}
	return s
}

// takeCount consumes the count prefix (1 when unset).
func (r *Results) takeCount() int {
	n := r.count
	r.count = 0
	if n == 0 {
		return 1
	}
	return n
}

func (r *Results) Update(msg tea.KeyMsg) {
	if r.Empty() {
		return
	}
	key := msg.String()
	r.Status = ""

	if r.searching {
		r.updateSearch(msg)
		return
	}
	if r.editing {
		r.updateEdit(msg)
		return
	}

	if r.pendingY {
		r.pendingY = false
		r.count = 0
		r.yank(key)
		return
	}
	if r.pendingG {
		r.pendingG = false
		if key == "g" {
			if n := r.count; n > 0 {
				r.curRow = clampInt(n-1, 0, len(r.Rows)-1)
			} else {
				r.curRow = 0
			}
		}
		r.count = 0
		r.ensureVisible()
		return
	}

	// count prefix (bare 0 stays "first column")
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' && !(key == "0" && r.count == 0) {
		r.count = r.count*10 + int(key[0]-'0')
		return
	}

	switch key {
	case "g": // keep the count for e.g. 5gg
		r.pendingG = true
		return
	case "y":
		r.pendingY = true
		r.count = 0
		return
	case "/":
		r.searching = true
		r.searchInput = ""
		r.searchOrigRow, r.searchOrigCol = r.curRow, r.curCol
		r.count = 0
		return
	case "i", "enter": // edit the cell
		r.count = 0
		r.startEdit(true)
		return
	case "c": // change the cell (start from an empty value)
		r.count = 0
		r.startEdit(false)
		return
	case "o", "p", "ctrl+s": // new row / duplicate row / insert the draft
		r.count = 0
		switch {
		case key == "ctrl+s":
			if r.draft != nil {
				r.rowAction = RowCommit
			}
		case r.draft != nil:
			r.Status = i18n.T("status.row.draftexists")
		case key == "o":
			r.rowAction = RowNew
		case len(r.Rows) > 0:
			r.rowAction = RowDuplicate
		}
		return
	case "x": // draft row: back to the column default
		r.count = 0
		if r.onDraft() {
			r.resetDraftCell(r.curCol)
		}
		return
	case "n":
		r.jumpMatch(r.takeCount())
	case "N":
		r.jumpMatch(-r.takeCount())
	case "h", "left":
		r.curCol = clampInt(r.curCol-r.takeCount(), 0, len(r.Cols)-1)
	case "l", "right":
		r.curCol = clampInt(r.curCol+r.takeCount(), 0, len(r.Cols)-1)
	case "j", "down":
		r.curRow = clampInt(r.curRow+r.takeCount(), 0, len(r.Rows)-1)
	case "k", "up":
		r.curRow = clampInt(r.curRow-r.takeCount(), 0, len(r.Rows)-1)
	case "0", "^":
		r.curCol = 0
	case "$":
		r.curCol = len(r.Cols) - 1
	case "w":
		r.curCol = clampInt(r.curCol+r.takeCount(), 0, len(r.Cols)-1)
	case "b":
		r.curCol = clampInt(r.curCol-r.takeCount(), 0, len(r.Cols)-1)
	case "G":
		if n := r.count; n > 0 {
			r.curRow = clampInt(n-1, 0, len(r.Rows)-1)
		} else {
			r.curRow = len(r.Rows) - 1
		}
	case "ctrl+d":
		r.curRow = clampInt(r.curRow+r.pageSize()/2, 0, len(r.Rows)-1)
	case "ctrl+u":
		r.curRow = clampInt(r.curRow-r.pageSize()/2, 0, len(r.Rows)-1)
	case "ctrl+f", "pgdown":
		r.curRow = clampInt(r.curRow+r.pageSize(), 0, len(r.Rows)-1)
	case "ctrl+b", "pgup":
		r.curRow = clampInt(r.curRow-r.pageSize(), 0, len(r.Rows)-1)
	case "K": // top of screen
		r.curRow = clampInt(r.scrollRow, 0, len(r.Rows)-1)
	case "J": // bottom of screen
		r.curRow = clampInt(r.scrollRow+r.pageSize()-1, 0, len(r.Rows)-1)
	case "M": // middle of screen
		r.curRow = clampInt(r.scrollRow+r.pageSize()/2, 0, len(r.Rows)-1)
	}
	r.count = 0
	r.ensureVisible()
}

func (r *Results) pageSize() int {
	return maxInt(1, r.height-2)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (r *Results) cell(row, col int) string {
	if row < 0 || row >= len(r.Rows) {
		return ""
	}
	cells := r.Rows[row]
	if col < 0 || col >= len(cells) {
		return ""
	}
	return cells[col]
}

func (r *Results) yank(key string) {
	if len(r.Rows) == 0 {
		return
	}
	var text, what string
	switch key {
	case "y": // ligne
		text = strings.Join(r.Rows[r.curRow], "\t")
		what = i18n.T("yank.row")
	case "Y", "r": // ligne avec noms de colonnes
		text = strings.Join(r.Cols, "\t") + "\n" + strings.Join(r.Rows[r.curRow], "\t")
		what = i18n.T("yank.rowheaders")
	case "c": // cellule
		text = r.cell(r.curRow, r.curCol)
		what = i18n.T("yank.cell")
	case "C": // cellule avec nom de colonne
		text = r.Cols[r.curCol] + ": " + r.cell(r.curRow, r.curCol)
		what = i18n.T("yank.cellcolumn")
	case "o": // colonne entière
		vals := make([]string, 0, len(r.Rows))
		for i := range r.Rows {
			vals = append(vals, r.cell(i, r.curCol))
		}
		text = strings.Join(vals, "\n")
		what = i18n.T("yank.column")
	case "O": // colonne avec en-tête
		vals := []string{r.Cols[r.curCol]}
		for i := range r.Rows {
			vals = append(vals, r.cell(i, r.curCol))
		}
		text = strings.Join(vals, "\n")
		what = i18n.T("yank.columnheader")
	case "a": // tout (TSV avec header)
		var sb strings.Builder
		sb.WriteString(strings.Join(r.Cols, "\t"))
		for _, row := range r.Rows {
			sb.WriteByte('\n')
			sb.WriteString(strings.Join(row, "\t"))
		}
		text = sb.String()
		what = i18n.T("yank.all")
	case "i", "I": // ligne / toutes les lignes en INSERT
		if r.InsertSQL == nil {
			return
		}
		rows := [][]string{r.Rows[r.curRow]}
		what = i18n.T("yank.insert")
		if key == "I" {
			rows = rows[:0]
			for i, row := range r.Rows {
				if r.draft == nil || i != r.draft.row {
					rows = append(rows, row)
				}
			}
			what = i18n.T("yank.insertall")
		}
		if len(rows) == 0 {
			return
		}
		text = r.InsertSQL(r.curCol, rows)
	default:
		return
	}
	if err := clipboard.WriteAll(text); err != nil {
		r.Status = fmt.Sprintf(i18n.T("status.error.clipboard"), err.Error())
		return
	}
	r.Status = fmt.Sprintf(i18n.T("status.copied"), what)
}

// ------------------------------------------------------------------ search

// updateSearch handles keys while the / prompt is open (incremental search).
func (r *Results) updateSearch(msg tea.KeyMsg) {
	switch msg.String() {
	case "enter":
		r.searching = false
		r.searchQuery = r.searchInput
		if r.searchQuery != "" && !r.searchFrom(r.searchOrigRow, r.searchOrigCol, true) {
			r.Status = fmt.Sprintf(i18n.T("status.search.nomatch"), r.searchQuery)
		}
	case "esc":
		r.searching = false
		r.searchInput, r.searchQuery = "", ""
		r.curRow, r.curCol = r.searchOrigRow, r.searchOrigCol
		r.ensureVisible()
	case "backspace":
		if r.searchInput != "" {
			rs := []rune(r.searchInput)
			r.searchInput = string(rs[:len(rs)-1])
		}
		r.searchLive()
	case "ctrl+u":
		r.searchInput = ""
		r.searchLive()
	case " ", "space":
		r.searchInput += " "
		r.searchLive()
	default:
		if msg.Type == tea.KeyRunes {
			r.searchInput += string(msg.Runes)
			r.searchLive()
		}
	}
}

// searchLive updates the live query while typing and jumps to the first match
// from the position where the search started.
func (r *Results) searchLive() {
	r.searchQuery = r.searchInput
	if r.searchQuery == "" {
		r.curRow, r.curCol = r.searchOrigRow, r.searchOrigCol
		r.ensureVisible()
		return
	}
	r.searchFrom(r.searchOrigRow, r.searchOrigCol, true)
}

// matchesSearch reports whether the cell contains the query (case-insensitive).
func (r *Results) matchesSearch(row, col int) bool {
	if r.searchQuery == "" {
		return false
	}
	return strings.Contains(strings.ToLower(r.cell(row, col)), strings.ToLower(r.searchQuery))
}

// searchFrom moves the cursor to the first match scanning row-major from
// (row, col), wrapping around. inclusive includes the starting cell.
func (r *Results) searchFrom(row, col int, inclusive bool) bool {
	total := len(r.Rows) * len(r.Cols)
	if total == 0 || r.searchQuery == "" {
		return false
	}
	start := row*len(r.Cols) + col
	if !inclusive {
		start++
	}
	for i := 0; i < total; i++ {
		idx := ((start+i)%total + total) % total
		rr, cc := idx/len(r.Cols), idx%len(r.Cols)
		if r.matchesSearch(rr, cc) {
			r.curRow, r.curCol = rr, cc
			r.ensureVisible()
			return true
		}
	}
	return false
}

// jumpMatch moves to the n-th next (dir > 0) or previous (dir < 0) match.
func (r *Results) jumpMatch(dir int) {
	if r.searchQuery == "" {
		return
	}
	total := len(r.Rows) * len(r.Cols)
	if total == 0 {
		return
	}
	step := 1
	count := dir
	if dir < 0 {
		step = -1
		count = -dir
	}
	row, col := r.curRow, r.curCol
	for ; count > 0; count-- {
		start := row*len(r.Cols) + col
		found := false
		for i := 1; i <= total; i++ {
			idx := ((start+step*i)%total + total) % total
			rr, cc := idx/len(r.Cols), idx%len(r.Cols)
			if r.matchesSearch(rr, cc) {
				row, col = rr, cc
				found = true
				break
			}
		}
		if !found {
			r.Status = fmt.Sprintf(i18n.T("status.search.nomatch"), r.searchQuery)
			return
		}
	}
	r.curRow, r.curCol = row, col
	r.ensureVisible()
}

func (r *Results) ensureVisible() {
	ps := r.pageSize()
	if r.curRow < r.scrollRow {
		r.scrollRow = r.curRow
	}
	if r.curRow >= r.scrollRow+ps {
		r.scrollRow = r.curRow - ps + 1
	}
	// horizontal: make sure current column is visible
	if r.curCol < r.scrollCol {
		r.scrollCol = r.curCol
	}
	for r.visibleWidth(r.scrollCol, r.curCol) > r.width && r.scrollCol < r.curCol {
		r.scrollCol++
	}
}

// visibleWidth is the rendered width from column a to b inclusive.
func (r *Results) visibleWidth(a, b int) int {
	w := 0
	for i := a; i <= b && i < len(r.widths); i++ {
		w += r.widths[i] + 3 // " | "
	}
	return w
}

func (r *Results) View() string {
	if r.Err != "" {
		return r.errStyle.Render(i18n.T("results.error")) + " " + r.Err
	}
	if r.Empty() {
		return r.dimStyle.Render(i18n.T("results.empty"))
	}
	var sb strings.Builder

	// header
	var hd strings.Builder
	for c := r.scrollCol; c < len(r.Cols); c++ {
		cell := padCell(r.Cols[c], r.widths[c])
		if r.focused && c == r.curCol {
			hd.WriteString(r.headStyle.Underline(true).Render(cell))
		} else {
			hd.WriteString(r.headStyle.Render(cell))
		}
		hd.WriteString(r.dimStyle.Render(" │ "))
		if lipgloss.Width(hd.String()) > r.width {
			break
		}
	}
	sb.WriteString(truncLine(hd.String(), r.width))
	sb.WriteByte('\n')
	sb.WriteString(r.dimStyle.Render(strings.Repeat("─", maxInt(0, r.width))))

	ps := r.pageSize()
	for i := 0; i < ps; i++ {
		idx := r.scrollRow + i
		sb.WriteByte('\n')
		if idx >= len(r.Rows) {
			sb.WriteString(r.dimStyle.Render("~"))
			continue
		}
		var ln strings.Builder
		for c := r.scrollCol; c < len(r.Cols); c++ {
			cell := padCell(r.cell(idx, c), r.widths[c])
			matched := r.matchesSearch(idx, c)
			isDraft := r.draft != nil && idx == r.draft.row
			unset := isDraft && !r.draft.set[c]
			if unset {
				cell = padCell(r.draftPlaceholder(c), r.widths[c])
			}
			switch {
			case r.editing && idx == r.curRow && c == r.curCol:
				ln.WriteString(r.editView(r.widths[c]))
			case isDraft && !(r.focused && idx == r.curRow && c == r.curCol):
				st := r.draftStyle
				if unset {
					st = r.dimStyle
				}
				if r.focused && idx == r.curRow {
					st = st.Background(lipgloss.Color("236"))
				}
				ln.WriteString(st.Render(cell))
			case r.focused && idx == r.curRow && c == r.curCol:
				ln.WriteString(r.curStyle.Render(cell))
			case matched && r.focused && idx == r.curRow:
				ln.WriteString(r.matchStyle.Background(lipgloss.Color("236")).Render(cell))
			case matched:
				ln.WriteString(r.matchStyle.Render(cell))
			case r.focused && idx == r.curRow:
				ln.WriteString(r.rowStyle.Render(cell))
			default:
				ln.WriteString(cell)
			}
			ln.WriteString(r.dimStyle.Render(" │ "))
			if lipgloss.Width(ln.String()) > r.width {
				break
			}
		}
		sb.WriteString(truncLine(ln.String(), r.width))
	}
	return sb.String()
}

func padCell(s string, w int) string {
	s = strings.ReplaceAll(s, "\n", "␤")
	if runewidth.StringWidth(s) > w {
		s = runewidth.Truncate(s, w-1, "…")
	}
	return s + strings.Repeat(" ", maxInt(0, w-runewidth.StringWidth(s)))
}

func truncLine(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "")
}
