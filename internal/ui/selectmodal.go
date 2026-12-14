package ui

import (
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Weldd2/pgak/internal/i18n"
)

// SelectItem is an entry of a searchable select list.
type SelectItem struct {
	Label string // displayed and matched text
	Desc  string // optional dimmed description
	Value any    // arbitrary payload
}

// SelectModal is a fuzzy-searchable list with vim bindings.
//
// It opens in normal mode on the list: j/k (g/G, ctrl+d/ctrl+u) move, h/l
// scroll long lines sideways, enter selects, esc closes. The search bar sits
// above the first item: k from the top reaches it and enter activates it
// ("/" and "i" are shortcuts).
// Search (insert) mode: typing filters, enter picks the highlighted match,
// esc goes back to the (filtered) list.
type SelectModal struct {
	Title string
	items []SelectItem

	query    string
	filtered []int // indexes into items
	cursor   int
	scroll   int
	hscroll  int  // horizontal offset of the list (h/l)
	insert   bool // search bar active: typing filters
	onSearch bool // normal mode, cursor on the search bar instead of the list

	width, height int

	// Extra actions shown in the footer and reported via SelectResult.Action
	// when the matching key is pressed in normal mode (e.g. "e" edit, "n" new).
	Actions map[string]string // key -> label

	titleStyle lipgloss.Style
	curStyle   lipgloss.Style
	dimStyle   lipgloss.Style
	qStyle     lipgloss.Style
}

// SelectResult is emitted when the modal closes.
type SelectResult struct {
	Canceled bool
	Action   string // "" = normal selection, otherwise an action key
	Item     SelectItem
	HasItem  bool
}

func NewSelectModal(title string, items []SelectItem) *SelectModal {
	m := &SelectModal{
		Title:      title,
		items:      items,
		titleStyle: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81")),
		curStyle:   lipgloss.NewStyle().Reverse(true),
		dimStyle:   lipgloss.NewStyle().Foreground(lipgloss.Color("240")),
		qStyle:     lipgloss.NewStyle().Foreground(lipgloss.Color("221")),
	}
	m.filter()
	return m
}

func (m *SelectModal) SetSize(w, h int) { m.width, m.height = w, h }

func (m *SelectModal) InsertMode() bool { return m.insert }

func fuzzyMatch(query, s string) bool {
	query = strings.ToLower(query)
	s = strings.ToLower(s)
	i := 0
	for _, r := range s {
		if i < len(query) && rune(query[i]) == r {
			i++
		}
	}
	return i == len(query)
}

func (m *SelectModal) filter() {
	m.filtered = m.filtered[:0]
	for i, it := range m.items {
		if m.query == "" || fuzzyMatch(m.query, it.Label) || fuzzyMatch(m.query, it.Desc) {
			m.filtered = append(m.filtered, i)
		}
	}
	m.cursor, m.scroll, m.hscroll = 0, 0, 0
	if len(m.filtered) == 0 && !m.insert {
		m.onSearch = true // nothing to browse: only the search bar is left
	}
}

func (m *SelectModal) current() (SelectItem, bool) {
	if len(m.filtered) == 0 {
		return SelectItem{}, false
	}
	return m.items[m.filtered[m.cursor]], true
}

// Update handles a key; returns a non-nil result when the modal should close.
func (m *SelectModal) Update(msg tea.KeyMsg) *SelectResult {
	key := msg.String()

	// keys valid in both modes
	switch key {
	case "ctrl+c":
		return &SelectResult{Canceled: true}
	case "down", "ctrl+n", "ctrl+j":
		m.down()
		return nil
	case "up", "ctrl+p", "ctrl+k":
		m.up()
		return nil
	}

	if m.insert {
		switch key {
		case "enter": // pick the highlighted match
			if it, ok := m.current(); ok {
				return &SelectResult{Item: it, HasItem: true}
			}
		case "esc": // back to the list, the filter stays
			m.insert = false
			m.onSearch = len(m.filtered) == 0
		case "backspace":
			if len(m.query) > 0 {
				rs := []rune(m.query)
				m.query = string(rs[:len(rs)-1])
				m.filter()
			}
		default:
			if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
				if msg.Type == tea.KeySpace {
					m.query += " "
				} else {
					m.query += string(msg.Runes)
				}
				m.filter()
			}
		}
		return nil
	}

	// normal mode
	switch key {
	case "enter":
		if m.onSearch {
			m.insert = true
			return nil
		}
		if it, ok := m.current(); ok {
			return &SelectResult{Item: it, HasItem: true}
		}
	case "esc", "q":
		return &SelectResult{Canceled: true}
	case "j":
		m.down()
	case "k":
		m.up()
	case "ctrl+d":
		m.onSearch = len(m.filtered) == 0
		m.move(maxInt(1, m.listHeight()/2))
	case "ctrl+u":
		m.move(-maxInt(1, m.listHeight()/2))
	case "g":
		m.cursor = 0
		m.onSearch = len(m.filtered) == 0
		m.ensureVisible()
	case "G":
		m.cursor = maxInt(0, len(m.filtered)-1)
		m.onSearch = len(m.filtered) == 0
		m.ensureVisible()
	case "l", "right":
		m.hscroll = clampInt(m.hscroll+hscrollStep, 0, m.maxHScroll())
	case "h", "left":
		m.hscroll = clampInt(m.hscroll-hscrollStep, 0, m.maxHScroll())
	case "0":
		m.hscroll = 0
	case "$":
		m.hscroll = m.maxHScroll()
	case "i", "/", "a":
		m.insert, m.onSearch = true, true
	default:
		if m.Actions != nil {
			if _, ok := m.Actions[key]; ok {
				it, has := m.current()
				return &SelectResult{Action: key, Item: it, HasItem: has}
			}
		}
	}
	return nil
}

const hscrollStep = 4

// down moves one item down; from the search bar it enters the list.
func (m *SelectModal) down() {
	if m.onSearch && !m.insert {
		if len(m.filtered) > 0 {
			m.onSearch = false
			m.cursor = 0
			m.ensureVisible()
		}
		return
	}
	m.move(1)
}

// up moves one item up; from the first item it reaches the search bar.
func (m *SelectModal) up() {
	if !m.insert && (m.onSearch || m.cursor == 0) {
		m.onSearch = true
		return
	}
	m.move(-1)
}

func (m *SelectModal) move(d int) {
	m.cursor = clampInt(m.cursor+d, 0, maxInt(0, len(m.filtered)-1))
	m.ensureVisible()
}

// lineOf is the plain text of an item, split in label and description.
func lineOf(it SelectItem, skip int) (label, desc string) {
	lab, dsc := []rune(it.Label), []rune(it.Desc)
	if skip <= len(lab) {
		return string(lab[skip:]), it.Desc
	}
	skip -= len(lab) + 2 // the two spaces between label and description
	return "", string(dsc[clampInt(skip, 0, len(dsc)):])
}

// maxHScroll is how far the list can scroll sideways: until the end of the
// longest visible line shows.
func (m *SelectModal) maxHScroll() int {
	longest := 0
	for _, i := range m.filtered {
		n := len([]rune(m.items[i].Label))
		if d := len([]rune(m.items[i].Desc)); d > 0 {
			n += 2 + d
		}
		longest = maxInt(longest, n)
	}
	return maxInt(0, longest-(m.width-2))
}

func (m *SelectModal) listHeight() int {
	return maxInt(1, m.height-4) // title + search + sep + footer
}

func (m *SelectModal) ensureVisible() {
	lh := m.listHeight()
	if m.cursor < m.scroll {
		m.scroll = m.cursor
	}
	if m.cursor >= m.scroll+lh {
		m.scroll = m.cursor - lh + 1
	}
}

func (m *SelectModal) View() string {
	var sb strings.Builder
	sb.WriteString(m.titleStyle.Render(m.Title))
	sb.WriteByte('\n')

	// search bar
	switch {
	case m.insert:
		sb.WriteString(m.qStyle.Render("/ ") + m.query + m.curStyle.Render(" ") + " " + m.qStyle.Render(i18n.T("modal.search")))
	case m.onSearch:
		q := m.query
		if q == "" {
			q = m.dimStyle.Render(i18n.T("modal.search.placeholder"))
		}
		sb.WriteString(m.curStyle.Render("▸ ") + q)
	case m.query == "":
		sb.WriteString(m.dimStyle.Render("/ " + i18n.T("modal.search.placeholder")))
	default:
		sb.WriteString(m.dimStyle.Render("/ ") + m.query)
	}
	sb.WriteByte('\n')
	sb.WriteString(m.dimStyle.Render(strings.Repeat("─", maxInt(0, m.width))))

	lh := m.listHeight()
	for i := 0; i < lh; i++ {
		sb.WriteByte('\n')
		sb.WriteString(m.listLine(m.scroll+i, m.width))
	}

	sb.WriteByte('\n')
	var foot string
	switch {
	case m.insert:
		foot = i18n.T("modal.hint.insert")
	case m.onSearch:
		foot = i18n.T("modal.hint.searchbar")
	default:
		foot = i18n.T("modal.hint.list")
	}
	if m.Actions != nil && !m.insert {
		keys := make([]string, 0, len(m.Actions))
		for k := range m.Actions {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		// whole actions only: the ones that do not fit give way to "…"
		for _, k := range keys {
			seg := " · " + k + " " + m.Actions[k]
			if lipgloss.Width(foot+seg) > m.width {
				foot += " …"
				break
			}
			foot += seg
		}
	}
	sb.WriteString(m.dimStyle.Render(truncLine(foot, m.width)))
	return sb.String()
}

// listLine renders the list row of the idx-th filtered item in w cells
// (cursor marker included); empty past the end of the list.
func (m *SelectModal) listLine(idx, w int) string {
	if idx >= len(m.filtered) {
		return ""
	}
	label, desc := lineOf(m.items[m.filtered[idx]], m.hscroll)
	line := label
	if desc != "" {
		if label != "" || m.hscroll == 0 {
			line += "  "
		}
		line += m.dimStyle.Render(desc)
	}
	line = truncLine(line, w-2)
	if idx == m.cursor && !(m.onSearch && !m.insert) {
		return m.curStyle.Render("▸ ") + line
	}
	return "  " + line
}
