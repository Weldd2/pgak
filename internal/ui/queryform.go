package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/i18n"
	"github.com/Weldd2/pgak/internal/macro"
	"github.com/Weldd2/pgak/internal/ui/editor"
)

// QueryForm creates or edits a saved query: four one-line fields (name,
// description, parameters, connections) and its SQL, edited in an embedded
// vim editor.
//
// Normal mode: j/k move between the fields, i/↵ edits the one selected,
// ctrl+s saves, esc closes. On the SQL, i/↵ gives the keys to the editor;
// esc in its normal mode comes back to the fields.
type QueryForm struct {
	Index  int // index of the edited query in the config, -1 for a new one
	fields []formField
	sql    *editor.Editor
	cursor int  // field index; len(fields) = the SQL
	insert bool // typing in a one-line field
	inSQL  bool // keys go to the SQL editor

	width, height int

	titleStyle lipgloss.Style
	labStyle   lipgloss.Style
	curStyle   lipgloss.Style
	dimStyle   lipgloss.Style
	errStyle   lipgloss.Style

	Err string
}

// fields of the query form
const (
	qfName = iota
	qfDesc
	qfParams
	qfConns
	qfSQL // not a formField: the embedded editor
)

// QueryFormResult is emitted when the form is canceled or submitted.
type QueryFormResult struct {
	Canceled bool
	Index    int
	Query    config.SavedQuery
}

// NewQueryForm opens the form on a query (index -1: a new one, q holding
// its initial values). conns are the saved connection names, shown as help.
func NewQueryForm(index int, q config.SavedQuery, conns []string) *QueryForm {
	f := &QueryForm{
		Index:      index,
		sql:        editor.New(),
		titleStyle: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81")),
		labStyle:   lipgloss.NewStyle().Foreground(lipgloss.Color("150")).Width(14),
		curStyle:   lipgloss.NewStyle().Reverse(true),
		dimStyle:   lipgloss.NewStyle().Foreground(lipgloss.Color("240")),
		errStyle:   lipgloss.NewStyle().Foreground(lipgloss.Color("203")),
	}
	f.fields = []formField{
		{label: i18n.T("queryform.field.name"), value: q.Name,
			placeholder: i18n.T("queryform.placeholder.name"), desc: i18n.T("queryform.desc.name")},
		{label: i18n.T("queryform.field.description"), value: q.Description,
			placeholder: i18n.T("queryform.placeholder.description"), desc: i18n.T("queryform.desc.description")},
		{label: i18n.T("queryform.field.params"), value: strings.Join(q.Params, ", "),
			placeholder: i18n.T("queryform.placeholder.params"), desc: i18n.T("queryform.desc.params")},
		{label: i18n.T("queryform.field.connections"), value: strings.Join(q.Connections, ", "),
			placeholder: i18n.T("queryform.placeholder.connections"),
			desc:        fmt.Sprintf(i18n.T("queryform.desc.connections"), strings.Join(conns, ", "))},
	}
	f.sql.SetValue(string(q.SQL))
	return f
}

// Editor is the embedded SQL editor, for the host to plug its completion.
func (f *QueryForm) Editor() *editor.Editor { return f.sql }

func (f *QueryForm) SetSize(w, h int) {
	f.width, f.height = w, h
	f.sql.SetSize(maxInt(20, w), f.sqlHeight())
}

// sqlHeight is what is left for the SQL editor: the title, the fields, the
// SQL label, the description, the error and the hint take the rest.
func (f *QueryForm) sqlHeight() int { return maxInt(3, f.height-len(f.fields)-7) }

// InsertMode reports whether typed keys are text (status bar).
func (f *QueryForm) InsertMode() bool {
	return f.insert || (f.inSQL && f.sql.Typing())
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// query reads the form; the message is not empty when a value is invalid.
func (f *QueryForm) query() (config.SavedQuery, string) {
	q := config.SavedQuery{
		Name:        strings.TrimPrefix(strings.TrimSpace(f.fields[qfName].value), string(macro.Sigil)),
		Description: strings.TrimSpace(f.fields[qfDesc].value),
		Params:      splitList(f.fields[qfParams].value),
		Connections: splitList(f.fields[qfConns].value),
		SQL:         config.SQLText(strings.TrimSpace(f.sql.Value())),
	}
	if !macro.ValidName(q.Name) {
		return q, i18n.T("queries.error.name")
	}
	if _, err := macro.ParseParams(q.Params); err != nil {
		return q, macroErrText(err)
	}
	if q.SQL == "" {
		return q, i18n.T("queries.error.sql")
	}
	return q, ""
}

// Update handles a key; returns a non-nil result when the form is canceled
// or submitted.
func (f *QueryForm) Update(msg tea.KeyMsg) *QueryFormResult {
	key := msg.String()
	f.Err = ""
	n := len(f.fields) + 1 // the SQL comes last

	if key == "ctrl+s" {
		q, errMsg := f.query()
		if errMsg != "" {
			f.Err = errMsg
			return nil
		}
		return &QueryFormResult{Index: f.Index, Query: q}
	}

	if f.inSQL {
		if key == "esc" && f.sql.Mode() == editor.Normal && f.sql.PendingKeys() == "" {
			f.inSQL = false
			f.sql.SetFocused(false)
			return nil
		}
		f.sql.Update(msg)
		return nil
	}

	if f.insert {
		switch key {
		case "esc":
			f.insert = false
		case "enter", "tab", "down":
			f.cursor++
			f.insert = f.cursor < len(f.fields) // past the last field: on the SQL
		case "shift+tab", "up":
			f.cursor = maxInt(0, f.cursor-1)
		default:
			f.fields[f.cursor].typeKey(msg)
		}
		return nil
	}

	switch key {
	case "esc", "q":
		return &QueryFormResult{Canceled: true}
	case "j", "down", "tab":
		f.cursor = (f.cursor + 1) % n
	case "k", "up", "shift+tab":
		f.cursor = (f.cursor - 1 + n) % n
	case "g":
		f.cursor = 0
	case "G":
		f.cursor = n - 1
	case "i", "a", "enter":
		if f.cursor < len(f.fields) {
			f.insert = true
			break
		}
		f.inSQL = true
		f.sql.SetFocused(true)
		if key != "enter" { // i / a: straight to typing, like in the main editor
			f.sql.Update(msg)
		}
	case "d":
		if f.cursor < len(f.fields) {
			f.fields[f.cursor].value = ""
		}
	}
	return nil
}

func (f *QueryForm) View() string {
	var sb strings.Builder
	title := i18n.T("queryform.title.new")
	if f.Index >= 0 {
		title = fmt.Sprintf(i18n.T("queryform.title.edit"), f.fields[qfName].value)
	}
	sb.WriteString(f.titleStyle.Render(title))
	sb.WriteString("\n\n")

	marker := func(i int) string {
		if i == f.cursor {
			return f.curStyle.Render("▸") + " "
		}
		return "  "
	}
	for i, fld := range f.fields {
		val := fld.value
		if val == "" && !(i == f.cursor && f.insert) {
			val = f.dimStyle.Render(fld.placeholder)
		}
		if i == f.cursor {
			if f.insert {
				val = fld.value + f.curStyle.Render(" ")
			} else if fld.value != "" {
				val = f.curStyle.Render(fld.value)
			}
		}
		sb.WriteString(truncLine(marker(i)+f.labStyle.Render(fld.label)+" "+val, maxInt(20, f.width)))
		sb.WriteByte('\n')
	}

	sb.WriteString(marker(qfSQL) + f.labStyle.Render("SQL"))
	if m, err := queryMacro(config.SavedQuery{Name: "…", Params: splitList(f.fields[qfParams].value),
		SQL: config.SQLText(f.sql.Value())}); err == nil && len(m.Params) > 0 {
		sig := m.Signature()
		sb.WriteString(" " + f.dimStyle.Render(sig[strings.Index(sig, "("):]))
	}
	sb.WriteByte('\n')
	sb.WriteString(f.sql.View())
	sb.WriteByte('\n')

	desc := i18n.T("queryform.desc.sql")
	if f.cursor < len(f.fields) {
		desc = f.fields[f.cursor].desc
	}
	sb.WriteByte('\n')
	sb.WriteString(f.dimStyle.Render(truncLine("ℹ "+desc, maxInt(20, f.width))))
	sb.WriteByte('\n')
	if f.Err != "" {
		sb.WriteString(f.errStyle.Render(truncLine("✗ "+f.Err, maxInt(20, f.width))))
	}
	sb.WriteByte('\n')
	hint := i18n.T("queryform.hint.normal")
	switch {
	case f.inSQL:
		hint = i18n.T("queryform.hint.sql")
	case f.insert:
		hint = i18n.T("queryform.hint.insert")
	}
	sb.WriteString(f.dimStyle.Render(truncLine(hint, maxInt(20, f.width))))
	return sb.String()
}
