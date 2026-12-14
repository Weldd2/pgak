package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/i18n"
)

// ------------------------------------------------------------------- sort

// sortBy sorts the rows on a column (s ascending, S descending). Values that
// are all numbers compare as numbers, the rest as text; NULLs go last.
func (r *Results) sortBy(col int, desc bool) {
	if r.draft != nil {
		r.Status = i18n.T("status.row.draftexists")
		return
	}
	if len(r.Rows) == 0 || col < 0 || col >= len(r.Cols) {
		return
	}
	nums := make(map[string]float64, len(r.Rows))
	numeric := true
	for i := range r.Rows {
		v := r.cell(i, col)
		if v == db.NullLiteral {
			continue
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			numeric = false
			break
		}
		nums[v] = f
	}
	sort.SliceStable(r.Rows, func(i, j int) bool {
		a, b := r.cell(i, col), r.cell(j, col)
		an, bn := a == db.NullLiteral, b == db.NullLiteral
		if an || bn {
			return !an && bn // NULLs last, whatever the direction
		}
		if numeric {
			if desc {
				return nums[a] > nums[b]
			}
			return nums[a] < nums[b]
		}
		if desc {
			return a > b
		}
		return a < b
	})
	r.sortCol, r.sortDesc, r.sorted = col, desc, true
	r.curRow, r.scrollRow = 0, 0
	r.Status = fmt.Sprintf(i18n.T("status.sorted"), r.Cols[col])
}

// headerLabel is the column title, with the sort direction when sorted on it.
func (r *Results) headerLabel(c int) string {
	if r.sorted && c == r.sortCol {
		if r.sortDesc {
			return r.Cols[c] + " ▼"
		}
		return r.Cols[c] + " ▲"
	}
	return r.Cols[c]
}

// ----------------------------------------------------------------- detail

// Detail reports whether the record view (v) is open.
func (r *Results) Detail() bool { return r.detail }

// updateDetail handles keys in the record view: one row shown vertically,
// every value in full.
func (r *Results) updateDetail(key string) {
	half := maxInt(1, (r.height-1)/2)
	switch key {
	case "esc", "q", "v", "enter":
		r.detail = false
		r.ensureVisible()
		return
	case "j", "down":
		r.detailScroll++
	case "k", "up":
		r.detailScroll--
	case "ctrl+d":
		r.detailScroll += half
	case "ctrl+u":
		r.detailScroll -= half
	case "g":
		r.detailScroll = 0
	case "G":
		r.detailScroll = len(r.detailLines())
	case "l", "right", "n":
		if r.curRow < len(r.Rows)-1 {
			r.curRow++
			r.detailScroll = 0
		}
	case "h", "left", "p":
		if r.curRow > 0 {
			r.curRow--
			r.detailScroll = 0
		}
	}
	r.detailScroll = clampInt(r.detailScroll, 0, maxInt(0, len(r.detailLines())-(r.height-1)))
}

// prettyValue expands JSON objects / arrays over several lines.
func prettyValue(v string) string {
	t := strings.TrimSpace(v)
	if len(t) < 2 || (t[0] != '{' && t[0] != '[') {
		return v
	}
	var buf bytes.Buffer
	if json.Indent(&buf, []byte(t), "", "  ") != nil {
		return v
	}
	return buf.String()
}

// wrapWidth cuts s into chunks of at most w cells.
func wrapWidth(s string, w int) []string {
	if w < 1 {
		w = 1
	}
	var out []string
	for runewidth.StringWidth(s) > w {
		head := runewidth.Truncate(s, w, "")
		if head == "" { // a single rune wider than w
			head = string([]rune(s)[:1])
		}
		out = append(out, head)
		s = s[len(head):]
	}
	return append(out, s)
}

// detailLines renders the current row as "column │ value" lines, values
// wrapped to the width.
func (r *Results) detailLines() []string {
	labelW := minColWidth
	for _, c := range r.Cols {
		if w := runewidth.StringWidth(c); w > labelW {
			labelW = w
		}
	}
	labelW = clampInt(labelW, minColWidth, maxInt(minColWidth, r.width/3))
	valW := maxInt(8, r.width-labelW-3)
	sep := r.dimStyle.Render(" │ ")
	var lines []string
	for c, name := range r.Cols {
		val := strings.ReplaceAll(prettyValue(r.cell(r.curRow, c)), "\t", "    ")
		first := true
		for _, raw := range strings.Split(val, "\n") {
			for _, chunk := range wrapWidth(raw, valW) {
				label := strings.Repeat(" ", labelW)
				if first {
					label = r.headStyle.Render(padCell(name, labelW))
					first = false
				}
				if c == r.curCol {
					chunk = r.matchStyle.Render(chunk)
				}
				lines = append(lines, label+sep+chunk)
			}
		}
	}
	return lines
}

func (r *Results) detailView() string {
	lines := r.detailLines()
	var sb strings.Builder
	sb.WriteString(r.dimStyle.Render(truncLine(
		fmt.Sprintf(i18n.T("results.detail.title"), r.curRow+1, len(r.Rows)), r.width)))
	for i := 0; i < r.height-1; i++ {
		sb.WriteByte('\n')
		if idx := r.detailScroll + i; idx < len(lines) {
			sb.WriteString(lines[idx])
		}
	}
	return sb.String()
}

// ----------------------------------------------------------------- export

// TakeExport returns the export format asked by the last key ("csv",
// "json" or "").
func (r *Results) TakeExport() string {
	f := r.exportFmt
	r.exportFmt = ""
	return f
}

// DataRows returns the rows without the draft row.
func (r *Results) DataRows() [][]string {
	if r.draft == nil {
		return r.Rows
	}
	out := make([][]string, 0, len(r.Rows)-1)
	for i, row := range r.Rows {
		if i != r.draft.row {
			out = append(out, row)
		}
	}
	return out
}

// RemoveRows drops every row holding the given values in the key columns
// (after a DELETE) and returns how many were removed.
func (r *Results) RemoveRows(keyCols []int, keyVals []string) int {
	out := r.Rows[:0]
	n := 0
	for i, row := range r.Rows {
		if r.rowHasKey(i, keyCols, keyVals) {
			n++
			continue
		}
		out = append(out, row)
	}
	r.Rows = out
	r.curRow = clampInt(r.curRow, 0, maxInt(0, len(r.Rows)-1))
	r.ensureVisible()
	return n
}

// TakeNav returns the foreign key navigation asked by the last key: 'd' (gd,
// go to the referenced row), 'r' (gr, go to the referencing rows) or 0.
func (r *Results) TakeNav() byte {
	n := r.nav
	r.nav = 0
	return n
}
