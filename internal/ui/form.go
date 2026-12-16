package ui

import (
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/i18n"
)

// ConnForm is a classic form to create/edit a connection.
// Normal mode: j/k move between fields, i/enter edits a field, ctrl+s submits,
// esc closes. Insert mode: type, esc back to normal.
//
// Submitting does not save: the app first tests the connection (Testing is
// set meanwhile) and only saves when it opens. A failed test comes back in
// Err and the form stays open to fix the values.
type ConnForm struct {
	OldName string // empty = new connection
	old     config.Connection
	fields  []formField
	cursor  int
	insert  bool

	width, height int

	titleStyle lipgloss.Style
	labStyle   lipgloss.Style
	curStyle   lipgloss.Style
	dimStyle   lipgloss.Style
	errStyle   lipgloss.Style

	Err     string
	Testing bool // a connection test is running: only esc (cancel) is handled
}

type formField struct {
	label       string
	value       string
	placeholder string // dim example shown when empty
	desc        string // help text shown when the field is selected
	secret      bool   // value is masked on screen
}

// typeKey applies a key typed in the field: text is appended, backspace
// removes the last character.
func (f *formField) typeKey(msg tea.KeyMsg) {
	switch {
	case msg.String() == "backspace":
		if rs := []rune(f.value); len(rs) > 0 {
			f.value = string(rs[:len(rs)-1])
		}
	case msg.Type == tea.KeySpace:
		f.value += " "
	case msg.Type == tea.KeyRunes:
		f.value += string(msg.Runes)
	}
}

const passwordField = 4

// FormResult is emitted when the form is canceled or submitted (ctrl+s).
type FormResult struct {
	Canceled bool
	OldName  string
	Conn     config.Connection
	Password string // stored in the OS keychain, never in the config file
}

func NewConnForm(old *config.Connection) *ConnForm {
	f := &ConnForm{
		titleStyle: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81")),
		labStyle:   lipgloss.NewStyle().Foreground(lipgloss.Color("150")).Width(23),
		curStyle:   lipgloss.NewStyle().Reverse(true),
		dimStyle:   lipgloss.NewStyle().Foreground(lipgloss.Color("240")),
		errStyle:   lipgloss.NewStyle().Foreground(lipgloss.Color("203")),
	}
	c := config.Connection{Port: 5432, SSLMode: "prefer"}
	if old != nil {
		c = *old
		f.OldName = old.Name
		f.old = *old
	}
	f.fields = []formField{
		{label: i18n.T("form.field.name"), value: c.Name, placeholder: i18n.T("form.placeholder.name"),
			desc: i18n.T("form.desc.name")},
		{label: i18n.T("form.field.host"), value: c.Host, placeholder: i18n.T("form.placeholder.host"),
			desc: i18n.T("form.desc.host")},
		{label: i18n.T("form.field.port"), value: strconv.Itoa(defaultPort(c.Port)), placeholder: i18n.T("form.placeholder.port"),
			desc: i18n.T("form.desc.port")},
		{label: i18n.T("form.field.user"), value: c.User, placeholder: i18n.T("form.placeholder.user"),
			desc: i18n.T("form.desc.user")},
		{label: i18n.T("form.field.password"), value: config.StoredPassword(f.OldName),
			placeholder: i18n.T("form.placeholder.password"),
			desc:        i18n.T("form.desc.password"), secret: true},
		{label: i18n.T("form.field.database"), value: c.Database, placeholder: i18n.T("form.placeholder.database"),
			desc: i18n.T("form.desc.database")},
		{label: i18n.T("form.field.sslmode"), value: defaultStr(c.SSLMode, "prefer"), placeholder: i18n.T("form.placeholder.sslmode"),
			desc: i18n.T("form.desc.sslmode")},
		{label: i18n.T("form.field.color"), value: c.Color, placeholder: i18n.T("form.placeholder.color"),
			desc: i18n.T("form.desc.color")},
		{label: i18n.T("form.field.readonly"), value: yesNo(c.ReadOnly), placeholder: i18n.T("form.placeholder.yesno"),
			desc: i18n.T("form.desc.readonly")},
		{label: i18n.T("form.field.confirm"), value: yesNo(c.Confirm), placeholder: i18n.T("form.placeholder.yesno"),
			desc: i18n.T("form.desc.confirm")},
	}
	return f
}

// yesNo renders a boolean field ("" = no, so the placeholder shows).
func yesNo(b bool) string {
	if b {
		return i18n.T("form.yes")
	}
	return ""
}

// parseYesNo reads a boolean field: empty means no.
func parseYesNo(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "no", "non", "n", "false", "0":
		return false, true
	case "yes", "oui", "y", "o", "true", "1":
		return true, true
	}
	return false, false
}

func defaultPort(p int) int {
	if p == 0 {
		return 5432
	}
	return p
}

func defaultStr(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (f *ConnForm) SetSize(w, h int) { f.width, f.height = w, h }

func (f *ConnForm) InsertMode() bool { return f.insert }

func (f *ConnForm) connection() (config.Connection, string) {
	port, err := strconv.Atoi(strings.TrimSpace(f.fields[2].value))
	if err != nil || port <= 0 {
		return config.Connection{}, i18n.T("form.error.invalidport")
	}
	c := config.Connection{
		Name:        strings.TrimSpace(f.fields[0].value),
		Host:        strings.TrimSpace(f.fields[1].value),
		Port:        port,
		User:        strings.TrimSpace(f.fields[3].value),
		PasswordEnv: f.old.PasswordEnv, // legacy fallback, only editable in the JSON
		Database:    strings.TrimSpace(f.fields[5].value),
		SSLMode:     strings.TrimSpace(f.fields[6].value),
		Color:       strings.ToLower(strings.TrimSpace(f.fields[7].value)),
	}
	if _, ok := connColors[c.Color]; c.Color != "" && !ok {
		return c, fmt.Sprintf(i18n.T("form.error.color"), connColorNames)
	}
	var ok1, ok2 bool
	c.ReadOnly, ok1 = parseYesNo(f.fields[8].value)
	c.Confirm, ok2 = parseYesNo(f.fields[9].value)
	if !ok1 || !ok2 {
		return c, i18n.T("form.error.yesno")
	}
	if c.Name == "" {
		return c, i18n.T("form.error.namerequired")
	}
	if c.Host == "" {
		return c, i18n.T("form.error.hostrequired")
	}
	if c.User == "" {
		return c, i18n.T("form.error.userrequired")
	}
	return c, ""
}

// Update handles a key; returns a non-nil result when the form is canceled
// or submitted.
func (f *ConnForm) Update(msg tea.KeyMsg) *FormResult {
	key := msg.String()
	if f.Testing {
		if key == "esc" { // give up on the running test, back to editing
			f.Testing = false
		}
		return nil
	}
	f.Err = ""

	if key == "ctrl+s" {
		c, errMsg := f.connection()
		if errMsg != "" {
			f.Err = errMsg
			return nil
		}
		return &FormResult{OldName: f.OldName, Conn: c, Password: f.fields[passwordField].value}
	}

	if f.insert {
		fld := &f.fields[f.cursor]
		switch key {
		case "esc":
			f.insert = false
		case "enter", "tab", "down":
			f.insert = false
			f.cursor = (f.cursor + 1) % len(f.fields)
			f.insert = true
		case "shift+tab", "up":
			f.cursor = (f.cursor - 1 + len(f.fields)) % len(f.fields)
		default:
			fld.typeKey(msg)
		}
		return nil
	}

	switch key {
	case "esc", "q":
		return &FormResult{Canceled: true}
	case "j", "down", "tab":
		f.cursor = (f.cursor + 1) % len(f.fields)
	case "k", "up", "shift+tab":
		f.cursor = (f.cursor - 1 + len(f.fields)) % len(f.fields)
	case "g":
		f.cursor = 0
	case "G":
		f.cursor = len(f.fields) - 1
	case "i", "a", "enter":
		f.insert = true
	case "d":
		f.fields[f.cursor].value = ""
	}
	return nil
}

func (f *ConnForm) View() string {
	var sb strings.Builder
	title := i18n.T("form.title.new")
	if f.OldName != "" {
		title = fmt.Sprintf(i18n.T("form.title.edit"), f.OldName)
	}
	sb.WriteString(f.titleStyle.Render(title))
	sb.WriteString("\n\n")

	for i, fld := range f.fields {
		marker := "  "
		shown := fld.value
		if fld.secret {
			shown = strings.Repeat("•", len([]rune(fld.value)))
		}
		val := shown
		if val == "" && !(i == f.cursor && f.insert) {
			val = f.dimStyle.Render(fld.placeholder)
		}
		if i == f.cursor {
			marker = f.curStyle.Render("▸") + " "
			if f.insert {
				val = shown + f.curStyle.Render(" ")
			} else if shown != "" {
				val = f.curStyle.Render(shown)
			}
		}
		sb.WriteString(marker + f.labStyle.Render(fld.label) + " " + val)
		sb.WriteByte('\n')
	}

	// description of the selected field
	sb.WriteByte('\n')
	sb.WriteString(f.dimStyle.Render("ℹ " + f.fields[f.cursor].desc))
	sb.WriteByte('\n')

	sb.WriteByte('\n')
	if f.Err != "" {
		sb.WriteString(f.errStyle.Width(maxInt(20, f.width)).Render("✗ " + f.Err))
		sb.WriteByte('\n')
	}
	hint := i18n.T("form.hint.normal")
	switch {
	case f.Testing:
		hint = i18n.T("form.hint.testing")
	case f.insert:
		hint = i18n.T("form.hint.insert")
	}
	sb.WriteString(f.dimStyle.Render(hint))
	return sb.String()
}
