package editor

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Trigger completions, signature hints and programmatic insertion: the
// hooks a host uses to plug its own vocabulary into the editor (the saved
// queries called with "@name(…)", for instance). The editor only knows the
// mechanics; what the words mean stays in the host.

// Candidate is a proposal of a trigger.
type Candidate struct {
	Label  string // shown in the popup
	Insert string // written in place of the word, sigil included ("" = Label)
	Back   int    // runes the cursor steps back after the insertion
}

// Trigger is a completion family opened by a character: typing Rune (at the
// start of a word) opens the popup, and the runes accepted by Word extend
// the word being completed.
//
// Source returns the candidates for the word typed so far (without the
// sigil), already filtered and ordered: unlike the flat list, the editor
// shows them as they are. buf and off are those of CompletionSource.
type Trigger struct {
	Rune   rune
	Word   func(r rune) bool
	Source func(buf string, off int, word string) []Candidate
}

// AddTrigger registers a completion trigger.
func (e *Editor) AddTrigger(t Trigger) { e.triggers = append(e.triggers, t) }

func (e *Editor) isTrigger(r rune) bool {
	for _, t := range e.triggers {
		if t.Rune == r {
			return true
		}
	}
	return false
}

// triggerAt finds the trigger whose word holds the cursor: col is the
// column of its sigil, word the text typed after it. The sigil must start a
// word: "a@b" is not a trigger.
func (e *Editor) triggerAt() (t Trigger, col int, word string, ok bool) {
	line := e.line()
	end := clampInt(e.col, 0, len(line))
	for _, t := range e.triggers {
		start := end
		for start > 0 && line[start-1] != t.Rune && t.Word != nil && t.Word(line[start-1]) {
			start--
		}
		if start == 0 || line[start-1] != t.Rune {
			continue
		}
		if start >= 2 && classOf(line[start-2]) == 1 {
			continue
		}
		return t, start - 1, string(line[start:end]), true
	}
	return Trigger{}, 0, "", false
}

// acceptCandidate writes a trigger candidate in place of its word.
func (e *Editor) acceptCandidate(c Candidate) {
	text := c.Insert
	if text == "" {
		text = c.Label
	}
	line := e.line()
	col := clampInt(e.col, 0, len(line))
	start := clampInt(e.compStart, 0, col)
	head := append([]rune(nil), line[:start]...)
	tail := append([]rune(nil), line[col:]...)
	e.lines[e.row] = append(append(head, []rune(text)...), tail...)
	e.col = start + len([]rune(text)) - clampInt(c.Back, 0, len([]rune(text)))
	e.closeCompletion()
}

// InsertText writes text at the cursor, as if typed, and leaves the editor
// in insert mode with the cursor back runes before the end of the text.
// From normal mode the text goes after the cursor, like "a".
func (e *Editor) InsertText(text string, back int) {
	if e.mode == Visual || e.mode == VisualLine {
		e.leaveVisual()
	}
	e.resetPending()
	e.searching = false
	if e.mode != Insert {
		e.pushUndo()
		e.mode = Insert
		if len(e.line()) > 0 {
			e.col = clampInt(e.col+1, 0, len(e.line()))
		}
	}
	e.closeCompletion()
	e.insertRunes([]rune(text))
	e.col = maxInt(0, e.col-clampInt(back, 0, len([]rune(text))))
	e.ensureVisible()
}

// Hint is a one-line help shown next to the cursor in insert mode (the
// signature of the call being typed): [From, To) is the rune range of Text
// to emphasize (the current parameter), empty for none.
type Hint struct {
	Text     string
	From, To int
}

// HintSource gives the hint for the cursor position (buf and off as for
// CompletionSource); ok false: no hint. It is called on every render in
// insert mode: it must be cheap.
type HintSource func(buf string, off int) (h Hint, ok bool)

// SetHintSource sets the hint source (nil: no hint).
func (e *Editor) SetHintSource(src HintSource) { e.hintSource = src }

// overlayHint draws the hint over the rendered view, on the line above the
// cursor (below it on the first line), starting at the cursor column.
func (e *Editor) overlayHint(view string) string {
	if e.hintSource == nil {
		return view
	}
	h, ok := e.hintSource(e.Value(), e.Offset())
	if !ok || h.Text == "" {
		return view
	}
	rows := strings.Split(view, "\n")
	bannerOff := 0
	if e.banner != "" {
		bannerOff = 1
	}
	target := e.row - e.scroll + bannerOff - 1
	if target < bannerOff {
		target += 2
	}
	if target < 0 || target >= len(rows) {
		return view
	}

	numW := 4
	avail := maxInt(1, e.width-numW-1)
	rs := []rune(h.Text)
	from, to := clampInt(h.From, 0, len(rs)), clampInt(h.To, 0, len(rs))
	if len(rs)+2 > avail { // too long: keep the emphasized part in sight
		cut := clampInt(from-avail/3, 0, maxInt(0, len(rs)+2-avail))
		rs = rs[cut:]
		from, to = maxInt(0, from-cut), maxInt(0, to-cut)
		if len(rs)+2 > avail {
			rs = append(rs[:maxInt(0, avail-3)], '…')
			from, to = minInt(from, len(rs)), minInt(to, len(rs))
		}
	}
	text := e.hintStyle.Render(" " + string(rs) + " ")
	if from < to {
		text = e.hintStyle.Render(" "+string(rs[:from])) + e.hintHiStyle.Render(string(rs[from:to])) +
			e.hintStyle.Render(string(rs[to:])+" ")
	}

	textW := maxInt(1, e.width-numW-1)
	hstart := 0
	if e.col >= textW {
		hstart = e.col - textW + 1
	}
	px := clampInt(numW+1+e.col-hstart, numW+1, maxInt(numW+1, e.width-len(rs)-2))
	base := ansi.Truncate(rows[target], px, "")
	if pad := px - ansi.StringWidth(base); pad > 0 {
		base += strings.Repeat(" ", pad)
	}
	rows[target] = base + text
	return strings.Join(rows, "\n")
}
