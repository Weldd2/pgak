package editor

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Insert-mode autocompletion: a small popup fed by candidate words supplied
// by the host (SQL keywords, table and column names), optionally refined by
// a host source that knows the context of the cursor. It opens automatically
// while typing (>= compAutoMinChars, or on a space where the source accepts
// an empty prefix) or manually with ctrl+n.
const (
	compMaxVisible   = 6
	compAutoMinChars = 2
)

// SetCompletions sets the candidate words proposed in insert mode.
// Duplicates (case-insensitive) are removed, order is preserved.
func (e *Editor) SetCompletions(words []string) {
	seen := make(map[string]bool, len(words))
	out := make([]string, 0, len(words))
	for _, w := range words {
		k := strings.ToLower(w)
		if w == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, w)
	}
	e.completions = out
}

// CompletionSource gives contextual candidates for the cursor position:
// buf is the whole buffer (Value) and off the rune offset of the cursor in
// it (Offset). ok false means "no opinion": the flat list applies. With ok,
// cands replace the flat list, in their order; allowEmpty lets the popup
// open before anything is typed (on a space, or with ctrl+n).
type CompletionSource func(buf string, off int) (cands []string, allowEmpty bool, ok bool)

// SetCompletionSource sets the contextual candidate source (nil: flat list
// only). It is called on keystrokes in insert mode: it must be cheap.
func (e *Editor) SetCompletionSource(src CompletionSource) { e.compSource = src }

// SetTableColumns sets the columns of each table, proposed after
// "table." or "alias." (the alias is looked up in the buffer).
func (e *Editor) SetTableColumns(cols map[string][]string) {
	e.tableCols = make(map[string][]string, len(cols))
	for t, c := range cols {
		e.tableCols[strings.ToLower(t)] = c
	}
}

// qualifierColumns returns the columns of the table (or table alias) the
// identifier ending at col start is qualified with: "users.|" or, with
// "FROM users u" somewhere in the buffer, "u.|". ok is false when there is
// no qualifier or when it is unknown.
func (e *Editor) qualifierColumns(start int) (cols []string, ok bool) {
	line := e.line()
	if start < 1 || start > len(line) || line[start-1] != '.' {
		return nil, false
	}
	q := start - 1
	for q > 0 && classOf(line[q-1]) == 1 {
		q--
	}
	name := strings.ToLower(string(line[q : start-1]))
	if name == "" {
		return nil, false
	}
	if c, found := e.tableCols[name]; found {
		return c, true
	}
	// alias: "<table> [AS] <name>" anywhere in the buffer
	var words []string
	for _, l := range e.lines {
		w := -1
		for i := 0; i <= len(l); i++ {
			if i < len(l) && classOf(l[i]) == 1 {
				if w < 0 {
					w = i
				}
				continue
			}
			if w >= 0 {
				words = append(words, strings.ToLower(string(l[w:i])))
				w = -1
			}
		}
	}
	for i, w := range words {
		c, found := e.tableCols[w]
		if !found {
			continue
		}
		j := i + 1
		if j < len(words) && words[j] == "as" {
			j++
		}
		if j < len(words) && words[j] == name {
			return c, true
		}
	}
	return nil, false
}

// CompletionActive reports whether the completion popup is open.
func (e *Editor) CompletionActive() bool { return e.compActive }

// compPrefix returns the start column and text of what is being completed
// on the current line: the word of an open trigger popup (sigil included),
// else the identifier right before the cursor.
func (e *Editor) compPrefix() (int, string) {
	line := e.line()
	col := clampInt(e.col, 0, len(line))
	if e.compCands != nil && e.compStart <= col {
		return e.compStart, string(line[e.compStart:col])
	}
	start := col
	for start > 0 && classOf(line[start-1]) == 1 {
		start--
	}
	return start, string(line[start:col])
}

// compFilter returns the candidates matching the current prefix
// (case-insensitive, prefix of at least minChars chars) and whether the popup
// must open without a preselected item.
//
// Candidates come, in order of priority, from:
//   - the columns of the table after "table." / "alias.", right away;
//   - the completion source, when one is set and answers ok: its candidates,
//     in its order, right away (minChars 0) when it allows an empty prefix.
//     The source is expected to append the flat list itself when keywords
//     should still complete (nothing else is added when its candidates
//     leave nothing);
//   - the flat list (SetCompletions).
//
// A candidate starting with a double quote ("Order Items") also matches on
// the name inside the quotes.
func (e *Editor) compFilter(minChars int) (items []string, noSel bool) {
	e.compCands = nil
	// in the word of a trigger ("@na|"): its own candidates, right away
	if t, col, word, ok := e.triggerAt(); ok {
		cands := t.Source(e.Value(), e.Offset(), word)
		if len(cands) == 0 {
			return nil, false
		}
		for _, c := range cands {
			items = append(items, c.Label)
		}
		e.compCands, e.compStart = cands, col
		return items, false
	}
	start, prefix := e.compPrefix()
	candidates := e.completions
	fromSource := false
	// after "table." / "alias.": only the columns of that table, right away
	if cols, ok := e.qualifierColumns(start); ok {
		candidates, minChars = cols, 0
	} else if e.compSource != nil {
		if cands, allowEmpty, ok := e.compSource(e.Value(), e.Offset()); ok {
			candidates, fromSource = cands, true
			if allowEmpty {
				minChars = 0
			}
		}
	}
	if len([]rune(prefix)) < minChars {
		return nil, false
	}
	lp := strings.ToLower(prefix)
	var seen map[string]bool
	if fromSource {
		seen = map[string]bool{} // the source may repeat a name of the flat list
	}
	for _, c := range candidates {
		lc := strings.ToLower(c)
		name := lc
		if len(name) > 1 && name[0] == '"' {
			name = strings.TrimSuffix(name[1:], `"`)
		}
		if lc == lp || name == lp {
			continue // already fully typed
		}
		if !strings.HasPrefix(lc, lp) && !strings.HasPrefix(name, lp) {
			continue
		}
		if seen != nil {
			if seen[lc] {
				continue
			}
			seen[lc] = true
		}
		items = append(items, c)
	}
	// nothing typed yet: the user has to pick (tab, ctrl+n, …), so that
	// enter after "FROM " still breaks the line
	return items, fromSource && prefix == ""
}

func (e *Editor) openCompletion(minChars int) {
	items, noSel := e.compFilter(minChars)
	if len(items) == 0 {
		e.closeCompletion()
		return
	}
	e.compItems = items
	e.compSel = 0
	if noSel {
		e.compSel = -1
	}
	e.compActive = true
}

// refreshCompletion re-filters after the buffer changed (closes the popup
// when nothing matches anymore). Where the source allows an empty prefix,
// backspacing back to it keeps the popup open, with nothing selected.
func (e *Editor) refreshCompletion() {
	if !e.compActive {
		return
	}
	e.openCompletion(1)
}

func (e *Editor) closeCompletion() {
	e.compActive = false
	e.compItems = nil
	e.compCands = nil
	e.compSel = 0
}

// acceptCompletion replaces the typed prefix with the selected candidate
// (the first one when nothing is selected). Uppercase candidates (SQL
// keywords) follow the case of the prefix. Candidates holding spaces or dots
// ("o.user_id = u.id") are inserted as they are, in place of the prefix.
func (e *Editor) acceptCompletion() {
	sel := maxInt(e.compSel, 0)
	if !e.compActive || sel >= len(e.compItems) {
		e.closeCompletion()
		return
	}
	if e.compCands != nil { // a trigger candidate replaces its whole word
		e.acceptCandidate(e.compCands[sel])
		return
	}
	cand := e.compItems[sel]
	start, prefix := e.compPrefix()
	if cand == strings.ToUpper(cand) && prefix != "" && prefix == strings.ToLower(prefix) {
		cand = strings.ToLower(cand)
	}
	line := e.line()
	if strings.HasPrefix(cand, `"`) && start > 0 && line[start-1] == '"' {
		start-- // the opening quote was typed: replace it too
	}
	head := append([]rune(nil), line[:start]...)
	tail := append([]rune(nil), line[clampInt(e.col, 0, len(line)):]...)
	e.lines[e.row] = append(append(head, []rune(cand)...), tail...)
	e.col = start + len([]rune(cand))
	e.closeCompletion()
}

// handleCompletionKey processes keys while the popup is open; it returns
// true if the key was consumed. With nothing selected (opened with an empty
// prefix), enter closes the popup and is not consumed (it breaks the line);
// tab accepts the first item, ctrl+n / down select it, ctrl+p / up the last.
func (e *Editor) handleCompletionKey(key string) bool {
	n := len(e.compItems)
	switch key {
	case "ctrl+n", "down":
		e.compSel = (e.compSel + 1) % n
	case "ctrl+p", "up":
		if e.compSel < 0 {
			e.compSel = n - 1
		} else {
			e.compSel = (e.compSel - 1 + n) % n
		}
	case "enter":
		if e.compSel < 0 {
			e.closeCompletion()
			return false
		}
		e.acceptCompletion()
	case "tab":
		e.acceptCompletion()
	case "esc":
		e.closeCompletion()
	default:
		return false
	}
	return true
}

// overlayCompletion draws the popup over the rendered editor view, anchored
// under (or above) the word being completed.
func (e *Editor) overlayCompletion(view string) string {
	rows := strings.Split(view, "\n")
	bannerOff := 0
	if e.banner != "" {
		bannerOff = 1
	}
	cursorScreen := e.row - e.scroll + bannerOff

	visible := minInt(len(e.compItems), compMaxVisible)
	placeAbove := false
	below := len(rows) - cursorScreen - 1
	if below < visible {
		above := cursorScreen - bannerOff
		if above >= below {
			placeAbove = true
			visible = minInt(visible, above)
		} else {
			visible = below
		}
	}
	if visible <= 0 {
		return view
	}

	// keep the selection visible in the window
	scroll := 0
	if e.compSel >= visible {
		scroll = e.compSel - visible + 1
	}

	// popup width and anchor column
	w := 0
	for _, it := range e.compItems {
		if l := len([]rune(it)); l > w {
			w = l
		}
	}
	numW := 4
	pw := clampInt(w+2, 4, maxInt(4, e.width-numW-2))

	start, _ := e.compPrefix()
	textW := maxInt(1, e.width-numW-1)
	hstart := 0
	if e.col >= textW {
		hstart = e.col - textW + 1
	}
	px := numW + 1 + start - hstart
	px = clampInt(px, numW+1, maxInt(numW+1, e.width-pw))

	for i := 0; i < visible; i++ {
		idx := scroll + i
		if idx >= len(e.compItems) {
			break
		}
		it := []rune(e.compItems[idx])
		if len(it) > pw-2 {
			it = append(it[:maxInt(0, pw-3)], '…')
		}
		item := " " + string(it) + strings.Repeat(" ", maxInt(0, pw-2-len(it))) + " "
		st := e.popupStyle
		if idx == e.compSel {
			st = e.popupSelStyle
		}
		target := cursorScreen + 1 + i
		if placeAbove {
			target = cursorScreen - visible + i
		}
		if target < 0 || target >= len(rows) {
			continue
		}
		base := ansi.Truncate(rows[target], px, "")
		if pad := px - ansi.StringWidth(base); pad > 0 {
			base += strings.Repeat(" ", pad)
		}
		rows[target] = base + st.Render(item)
	}
	return strings.Join(rows, "\n")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
