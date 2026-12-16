package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/Weldd2/pgak/internal/db"
	"github.com/Weldd2/pgak/internal/i18n"
	"github.com/Weldd2/pgak/internal/ui/editor"
)

var (
	colBlue   = lipgloss.Color("68")
	colRed    = lipgloss.Color("131")
	colGreen  = lipgloss.Color("71")
	colDim    = lipgloss.Color("240")
	colText   = lipgloss.Color("252")
	colAccent = lipgloss.Color("221")

	dimBorder = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colDim)

	statusOK  = lipgloss.NewStyle().Foreground(lipgloss.Color("114"))
	statusBad = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	dimText   = lipgloss.NewStyle().Foreground(colDim)
	accText   = lipgloss.NewStyle().Foreground(colAccent)
	// selected header item (connection / database / schema)
	headerSelStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("235")).Background(colAccent)

	modeStyleNormal = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("68")).Foreground(lipgloss.Color("231")).Padding(0, 1)
	modeStyleInsert = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("71")).Foreground(lipgloss.Color("231")).Padding(0, 1)
	modeStyleVisual = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("176")).Foreground(lipgloss.Color("231")).Padding(0, 1)
	txStyle         = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("208")).Foreground(lipgloss.Color("235")).Padding(0, 1)
	txFailedStyle   = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("160")).Foreground(lipgloss.Color("231")).Padding(0, 1)
	roStyle         = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("235")).Background(lipgloss.Color("250")).Padding(0, 1)
	modeStyleWindow = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("221")).Foreground(lipgloss.Color("235")).Padding(0, 1)
)

func zoneColor(z Zone) lipgloss.Color {
	switch z {
	case ZoneHeader:
		return colBlue
	case ZoneEditor:
		return colRed
	default:
		return colGreen
	}
}

// heights (total, border included) of each zone
func (a *App) zoneHeights() (int, int, int) {
	usable := a.height - 1 // status bar
	if usable < 12 {
		usable = 12
	}
	headerH := 3
	rest := usable - headerH
	var edH int
	switch {
	case a.focused && a.zone == ZoneEditor:
		edH = rest * 2 / 3
	case a.focused && a.zone == ZoneResults:
		edH = rest / 3
	default:
		edH = rest / 2
	}
	edH = clampInt(edH, 4, rest-4)
	resH := rest - edH
	return headerH, edH, resH
}

// borderStyleFor returns border + title styles depending on selection/focus.
func (a *App) borderStyleFor(z Zone) (lipgloss.Style, lipgloss.Style) {
	if a.zone == z && !a.sideFocus {
		c := colAccent // selected in window-selection mode
		if a.focused || z == ZoneHeader {
			c = zoneColor(z) // focused (the header is active as soon as selected)
		}
		return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(c),
			lipgloss.NewStyle().Foreground(c).Bold(true)
	}
	return dimBorder, dimText
}

func (a *App) layout() {
	if a.width == 0 || a.height == 0 {
		return
	}
	_, edH, resH := a.zoneHeights()
	innerW := maxInt(10, a.mainWidth()-4)
	a.ed.SetSize(innerW, edH-2)
	resInner := resH - 2
	if a.showTabBar() {
		resInner-- // one line for the tab bar
	}
	a.res.SetSize(innerW, maxInt(1, resInner))
	a.ed.SetFocused(a.focused && a.zone == ZoneEditor && !a.sideFocus)
	a.res.SetFocused(a.focused && a.zone == ZoneResults && !a.sideFocus)
	if a.modal != nil {
		a.modal.SetSize(a.modalWidth(), a.modalHeight())
	}
	if a.form != nil {
		a.form.SetSize(a.modalWidth(), a.modalHeight())
	}
	if a.qform != nil {
		a.qform.SetSize(a.qformWidth(), a.qformHeight())
	}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// connColors are the values accepted by the "color" field of a connection.
var connColors = map[string]lipgloss.Color{
	"red":    lipgloss.Color("160"),
	"orange": lipgloss.Color("208"),
	"yellow": lipgloss.Color("220"),
	"green":  lipgloss.Color("71"),
	"blue":   lipgloss.Color("68"),
	"purple": lipgloss.Color("134"),
}

// connColorNames lists connColors for messages, in a stable order.
const connColorNames = "red, orange, yellow, green, blue, purple"

func (a *App) headerView(totalH int) string {
	w := maxInt(10, a.mainWidth()-4)
	active := a.zone == ZoneHeader && !a.sideFocus // no focus step: selected = active

	border, _ := a.borderStyleFor(ZoneHeader)
	conn, _ := a.cfg.Get(a.connName)
	tint, tinted := connColors[strings.ToLower(conn.Color)]
	if tinted && a.client != nil {
		// the environment color wins over the selection colors: it must stay
		// visible whatever the focused window
		border = border.BorderForeground(tint)
	}

	labels := []string{i18n.T("header.connection"), i18n.T("header.database"), i18n.T("header.schema")}
	values := []string{orDash(a.connName), orDash(a.database), orDash(a.schema)}

	segs := make([]string, 3)
	for i := range labels {
		if active && i == a.headerSel {
			segs[i] = headerSelStyle.Render(labels[i] + ": " + values[i])
			continue
		}
		val := accText.Render(values[i])
		if i == 0 && tinted && a.client != nil {
			val = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(tint).Render(" " + values[i] + " ")
		}
		segs[i] = dimText.Render(labels[i]+": ") + val
	}
	if a.client != nil && conn.ReadOnly {
		segs[0] += " " + roStyle.Render(i18n.T("header.readonly"))
	}
	line := truncLine(strings.Join(segs, dimText.Render("  │  ")), w)
	return border.Width(w + 2).Render(" " + line)
}

func (a *App) zoneBox(z Zone, title, content string, totalH int) string {
	w := maxInt(10, a.mainWidth()-4)
	style, titleStyle := a.borderStyleFor(z)
	// title embedded on first line
	box := style.Width(w + 2).Height(totalH - 2).Render(content)
	// overlay the title into the top border
	lines := strings.Split(box, "\n")
	if len(lines) > 0 {
		t := " " + title + " "
		lines[0] = overlayTitle(lines[0], titleStyle.Render(t), 3)
	}
	return strings.Join(lines, "\n")
}

// overlayTitle inserts the rendered title into a border line at col offset.
func overlayTitle(borderLine, title string, offset int) string {
	// borderLine contains ANSI codes; simplest reliable approach: rebuild.
	w := lipgloss.Width(borderLine)
	tw := lipgloss.Width(title)
	if tw+offset+1 >= w {
		return borderLine
	}
	// Strip and rebuild the top border without styling loss is complex;
	// instead, re-render a plain top border and inject the title.
	left := strings.Repeat("─", offset)
	right := strings.Repeat("─", maxInt(0, w-offset-tw-2))
	return dimTopBorder("╭"+left) + title + dimTopBorder(right+"╮")
}

func dimTopBorder(s string) string {
	return lipgloss.NewStyle().Foreground(colDim).Render(s)
}

func (a *App) View() string {
	if a.width == 0 {
		return i18n.T("status.loading")
	}
	headerH, edH, resH := a.zoneHeights()

	header := a.headerView(headerH)

	edTitle := i18n.T("editor.title")
	editorBox := a.zoneBox(ZoneEditor, edTitle, a.ed.View(), edH)

	resTitle := i18n.T("results.title")
	if a.resInfo != "" {
		resTitle += " · " + a.resInfo
	}
	resContent := a.res.View()
	if a.showTabBar() {
		resContent = a.tabBar(maxInt(10, a.mainWidth()-4)) + "\n" + resContent
	}
	resultsBox := a.zoneBox(ZoneResults, resTitle, resContent, resH)

	zones := lipgloss.JoinVertical(lipgloss.Left, header, editorBox, resultsBox)
	switch {
	case a.side != nil && a.sideWidth() >= a.width: // too narrow for both
		zones = a.sideView(headerH + edH + resH)
	case a.side != nil:
		zones = lipgloss.JoinHorizontal(lipgloss.Top, zones, a.sideView(headerH+edH+resH))
	}
	main := zones + "\n" + a.statusBar()

	// quit confirmation overlay (q)
	if a.confirmQuit {
		content := lipgloss.JoinVertical(lipgloss.Center,
			lipgloss.NewStyle().Bold(true).Foreground(colAccent).Render(i18n.T("confirm.quit.title")),
			"",
			dimText.Render(i18n.T("confirm.quit.hint")),
		)
		box := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colAccent).
			Padding(0, 2).
			Render(content)
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, box)
	}

	// destructive statement confirmation
	if a.confirmSQL != "" {
		lines := []string{
			lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("203")).
				Render(fmt.Sprintf(i18n.T("confirm.danger.title"), a.connName)),
			"",
		}
		for _, w := range a.confirmWhy {
			lines = append(lines, truncLine(w, maxInt(20, a.width-12)))
		}
		lines = append(lines, "", dimText.Render(i18n.T("confirm.danger.hint")))
		box := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("203")).
			Padding(0, 2).
			Render(strings.Join(lines, "\n"))
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, box)
	}

	// row delete confirmation (dd)
	if a.confirmDel != nil {
		d := a.confirmDel
		content := lipgloss.JoinVertical(lipgloss.Left,
			lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("203")).
				Render(fmt.Sprintf(i18n.T("confirm.delete.title"), d.target.Table, a.connName)),
			"",
			truncLine(d.where(), maxInt(20, a.width-12)),
			"",
			dimText.Render(i18n.T("confirm.danger.hint")),
		)
		box := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("203")).
			Padding(0, 2).
			Render(content)
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, box)
	}

	// help overlay (?)
	if a.showHelp != helpNone {
		content := resultsHelp()
		if a.showHelp == helpWindow {
			content = windowHelp()
		}
		box := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colGreen).
			Padding(0, 2).
			Render(content)
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, box)
	}

	// modal overlay
	if a.form != nil || a.qform != nil || a.modal != nil {
		var inner string
		width := a.modalWidth()
		switch {
		case a.form != nil:
			inner = a.form.View()
		case a.qform != nil:
			inner, width = a.qform.View(), a.qformWidth()
		default:
			inner = a.modal.View()
		}
		box := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colAccent).
			Padding(0, 1).
			Width(width + 2).
			Render(inner)
		return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, box)
	}

	// navigator (space): the status bar stays visible below it, for the
	// connection progress and errors
	if a.nav != nil {
		box := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colAccent).
			Padding(0, 1).
			Render(a.navView())
		return lipgloss.Place(a.width, a.height-1, lipgloss.Center, lipgloss.Center, box) + "\n" + a.statusBar()
	}
	return main
}

// resultsHelp is the plain-text cheat sheet shown with "?" in the results zone.
func resultsHelp() string {
	title := lipgloss.NewStyle().Bold(true).Foreground(colGreen)
	section := lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	lines := []string{
		title.Render(i18n.T("results.help.title")),
		"",
		section.Render(i18n.T("results.help.navigation")),
		i18n.T("results.help.nav.move"),
		i18n.T("results.help.nav.first"),
		i18n.T("results.help.nav.word"),
		i18n.T("results.help.nav.line"),
		i18n.T("results.help.nav.halfpage"),
		i18n.T("results.help.nav.screen"),
		i18n.T("results.help.nav.count"),
		i18n.T("results.help.nav.tabs"),
		"",
		section.Render(i18n.T("results.help.copy")),
		i18n.T("results.help.copy.cell"),
		i18n.T("results.help.copy.cellcol"),
		i18n.T("results.help.copy.row"),
		i18n.T("results.help.copy.rowhead"),
		i18n.T("results.help.copy.column"),
		i18n.T("results.help.copy.columnhead"),
		i18n.T("results.help.copy.all"),
		i18n.T("results.help.copy.insert"),
		"",
		section.Render(i18n.T("results.help.search")),
		i18n.T("results.help.search.start"),
		i18n.T("results.help.search.next"),
		"",
		section.Render(i18n.T("results.help.edit")),
		i18n.T("results.help.edit.start"),
		i18n.T("results.help.edit.keys"),
		i18n.T("results.help.edit.null"),
		i18n.T("results.help.edit.require"),
		"",
		section.Render(i18n.T("results.help.row")),
		i18n.T("results.help.row.start"),
		i18n.T("results.help.row.edit"),
		i18n.T("results.help.row.commit"),
		i18n.T("results.help.row.pk"),
		i18n.T("results.help.row.delete"),
		"",
		section.Render(i18n.T("results.help.view")),
		i18n.T("results.help.view.sort"),
		i18n.T("results.help.view.detail"),
		i18n.T("results.help.view.export"),
		"",
		section.Render(i18n.T("results.help.fk")),
		i18n.T("results.help.fk.def"),
		i18n.T("results.help.fk.ref"),
		i18n.T("results.help.fk.require"),
		"",
		section.Render(i18n.T("results.help.misc")),
		i18n.T("results.help.misc.esc"),
		i18n.T("results.help.misc.navigator"),
		"",
		dimText.Render(i18n.T("results.help.close")),
	}
	return strings.Join(lines, "\n")
}

// windowHelp is the cheat sheet shown with "?" in window-selection mode.
func windowHelp() string {
	title := lipgloss.NewStyle().Bold(true).Foreground(colGreen)
	section := lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	lines := []string{
		title.Render(i18n.T("window.help.title")),
		"",
		section.Render(i18n.T("window.help.navigation")),
		i18n.T("window.help.nav.move"),
		i18n.T("window.help.nav.focus"),
		i18n.T("window.help.nav.header"),
		i18n.T("window.help.nav.cycle"),
		"",
		section.Render(i18n.T("window.help.global")),
		i18n.T("window.help.global.exec"),
		i18n.T("window.help.global.history"),
		i18n.T("window.help.global.navigator"),
		i18n.T("window.help.global.actions"),
		i18n.T("window.help.global.queries"),
		i18n.T("window.help.global.config"),
		i18n.T("window.help.global.quit"),
		"",
		dimText.Render(i18n.T("results.help.close")),
	}
	return strings.Join(lines, "\n")
}

func (a *App) statusBar() string {
	inModal := a.form != nil || a.qform != nil || a.modal != nil || a.nav != nil
	inSide := !inModal && a.side != nil && a.sideFocus
	var mode string
	var modeStyle lipgloss.Style
	switch {
	case a.form != nil && a.form.InsertMode(),
		a.form == nil && a.qform != nil && a.qform.InsertMode(),
		inSide && a.side.filtering,
		a.form == nil && a.modal != nil && a.modal.InsertMode(),
		a.form == nil && a.modal == nil && a.nav != nil && a.nav.filtering:
		mode = i18n.T("mode.insert")
		modeStyle = modeStyleInsert
	case inModal, inSide:
		mode = i18n.T("mode.normal")
		modeStyle = modeStyleNormal
	case !a.focused || a.zone == ZoneHeader:
		mode = i18n.T("mode.window")
		modeStyle = modeStyleWindow
	case a.zone == ZoneEditor && a.ed.Mode() == editor.Insert,
		a.zone == ZoneResults && a.res.Editing():
		mode = i18n.T("mode.insert")
		modeStyle = modeStyleInsert
	case a.zone == ZoneEditor && a.ed.Mode() == editor.Replace:
		mode = i18n.T("mode.replace")
		modeStyle = modeStyleInsert
	case a.zone == ZoneEditor && a.ed.Mode() == editor.Visual:
		mode = i18n.T("mode.visual")
		modeStyle = modeStyleVisual
	case a.zone == ZoneEditor && a.ed.Mode() == editor.VisualLine:
		mode = i18n.T("mode.vline")
		modeStyle = modeStyleVisual
	default:
		mode = i18n.T("mode.normal")
		modeStyle = modeStyleNormal
	}
	left := modeStyle.Render(mode)
	// open transaction: nothing is committed until COMMIT / ROLLBACK
	switch a.txStatus {
	case db.TxActive:
		left += txStyle.Render(i18n.T("statusbar.tx"))
	case db.TxFailed:
		left += txFailedStyle.Render(i18n.T("statusbar.tx.failed"))
	}

	pending := ""
	if a.focused && !inModal && !inSide {
		if a.zone == ZoneEditor {
			pending = a.ed.PendingKeys()
		} else if a.zone == ZoneResults {
			pending = a.res.PendingKeys()
		}
	}
	if pending != "" {
		left += " " + accText.Render(pending)
	}

	msg := a.status
	st := statusOK
	if a.statusErr {
		st = statusBad
	}
	if a.busy {
		msg = "⏳ " + msg
	}

	hints := i18n.T("statusbar.hints.default")
	switch {
	case inModal:
		hints = i18n.T("statusbar.hints.modal")
	case inSide:
		hints = i18n.T("statusbar.hints.queries")
	case a.zone == ZoneHeader:
		hints = i18n.T("statusbar.hints.header")
	case !a.focused:
		hints = i18n.T("statusbar.hints.window")
	case a.zone == ZoneResults && a.res.Editing():
		hints = i18n.T("statusbar.hints.celledit")
	case a.zone == ZoneResults && a.res.Detail():
		hints = i18n.T("statusbar.hints.detail")
	case a.zone == ZoneResults && a.res.HasDraft():
		hints = i18n.T("statusbar.hints.draft")
	case a.zone == ZoneResults:
		hints = i18n.T("statusbar.hints.results") + hints
	}

	space := a.width - lipgloss.Width(left) - lipgloss.Width(msg) - len(hints) - 4
	if space < 1 {
		hints = ""
		space = maxInt(1, a.width-lipgloss.Width(left)-lipgloss.Width(msg)-2)
	}
	// a long message (e.g. a connection error) is cut rather than wrapped
	return truncLine(left+" "+st.Render(msg)+strings.Repeat(" ", space)+dimText.Render(hints), a.width)
}
