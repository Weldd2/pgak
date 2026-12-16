package ui

import (
	"fmt"
	"log"
	"strings"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/i18n"
	"github.com/Weldd2/pgak/internal/macro"
	"github.com/Weldd2/pgak/internal/ui/editor"
)

// Macros of the editor: "@name(args)" is replaced by the SQL of a macro
// before a script runs (see package macro). The saved queries of the config
// file are the macros known today; resolveMacro is the single place where
// another family (built-ins, per-project files, …) would be plugged in —
// expansion, completion and signature hints all go through it and
// macroNames.

// queryMacro is a saved query as a macro. Parameters that are not declared
// are the :name placeholders of the SQL.
func queryMacro(q config.SavedQuery) (macro.Macro, error) {
	m := macro.Macro{Name: q.Name, Doc: q.Description, Body: string(q.SQL)}
	params, err := macro.ParseParams(q.Params)
	if len(params) == 0 {
		params = macro.InferParams(m.Body)
	}
	m.Params = params
	return m, err
}

// resolveMacro finds the macro called name on the current connection.
func (a *App) resolveMacro(name string) (macro.Macro, bool) {
	i := a.cfg.ResolveQuery(name, a.connName)
	if i < 0 {
		return macro.Macro{}, false
	}
	m, err := queryMacro(a.cfg.Queries[i])
	if err != nil { // hand-edited config: reported by checkQueries
		log.Printf("saved query %s: %v", name, err)
	}
	return m, true
}

func (a *App) knownMacro(name string) bool {
	_, ok := a.resolveMacro(name)
	return ok
}

// macroList returns the macros available on the current connection, in the
// order of the config file.
func (a *App) macroList() []macro.Macro {
	var out []macro.Macro
	seen := map[string]bool{}
	for _, q := range a.cfg.Queries {
		if seen[q.Name] {
			continue
		}
		if m, ok := a.resolveMacro(q.Name); ok {
			seen[q.Name] = true
			out = append(out, m)
		}
	}
	return out
}

// expandMacros replaces the macro calls of a script by their SQL.
func (a *App) expandMacros(sql string) (string, error) {
	return macro.Expand(sql, a.resolveMacro)
}

// macroErrText words a failed macro call.
func macroErrText(err error) string {
	me, ok := err.(*macro.Error)
	if !ok {
		return err.Error()
	}
	name := string(macro.Sigil) + me.Macro
	switch me.Kind {
	case macro.ErrTooManyArgs:
		return fmt.Sprintf(i18n.T("macro.error.toomany"), name, me.Got, me.Want)
	case macro.ErrMissingArg:
		return fmt.Sprintf(i18n.T("macro.error.missing"), name, me.Param)
	case macro.ErrUnknownArg:
		return fmt.Sprintf(i18n.T("macro.error.unknown"), name, me.Param)
	case macro.ErrDupArg:
		return fmt.Sprintf(i18n.T("macro.error.dup"), name, me.Param)
	case macro.ErrEmptyArg:
		return fmt.Sprintf(i18n.T("macro.error.empty"), name, me.Got)
	case macro.ErrPositional:
		return fmt.Sprintf(i18n.T("macro.error.positional"), name)
	case macro.ErrUnclosed:
		return fmt.Sprintf(i18n.T("macro.error.unclosed"), name)
	case macro.ErrCycle:
		return fmt.Sprintf(i18n.T("macro.error.cycle"), name)
	case macro.ErrDupParam:
		return fmt.Sprintf(i18n.T("macro.error.dupparam"), me.Param)
	}
	return fmt.Sprintf(i18n.T("macro.error.badparam"), me.Param)
}

// checkQueries reports the first saved query of the config file that cannot
// be used as written (invalid name or parameters). The form refuses them;
// this is for a file edited by hand.
func (a *App) checkQueries() {
	for _, q := range a.cfg.Queries {
		if !macro.ValidName(q.Name) {
			a.setErr(fmt.Sprintf(i18n.T("queries.error.config"), q.Name, i18n.T("queries.error.name")))
			return
		}
		if _, err := queryMacro(q); err != nil {
			a.setErr(fmt.Sprintf(i18n.T("queries.error.config"), q.Name, macroErrText(err)))
			return
		}
	}
}

// installMacros plugs the macros into an editor: "@" completes their names
// and a hint shows the signature of the call being typed.
func (a *App) installMacros(ed *editor.Editor) {
	ed.AddTrigger(editor.Trigger{Rune: macro.Sigil, Word: macro.IsNameRune, Source: a.macroCandidates})
	ed.SetHintSource(a.macroHint)
}

// macroCandidates lists the macros matching the word typed after "@": the
// names starting with it first, then those containing it. The popup shows
// the signature; accepting writes the call, the cursor between its
// parentheses when it takes arguments.
func (a *App) macroCandidates(buf string, off int, word string) []editor.Candidate {
	if !macro.StartsCall(buf, off-len([]rune(word))-1) {
		return nil
	}
	lw := strings.ToLower(word)
	var first, rest []editor.Candidate
	for _, m := range a.macroList() {
		c := macroCandidate(m)
		switch name := strings.ToLower(m.Name); {
		case strings.HasPrefix(name, lw):
			first = append(first, c)
		case strings.Contains(name, lw):
			rest = append(rest, c)
		}
	}
	return append(first, rest...)
}

func macroCandidate(m macro.Macro) editor.Candidate {
	text, back := macroCallText(m)
	return editor.Candidate{Label: m.Signature(), Insert: text, Back: back}
}

// macroCallText is the call to write for a macro, and how far back from its
// end the cursor goes: "@name()" with the cursor inside the parentheses,
// "@name" when it takes no argument.
func macroCallText(m macro.Macro) (text string, back int) {
	text = string(macro.Sigil) + m.Name
	if len(m.Params) == 0 {
		return text, 0
	}
	return text + "()", 1
}

// macroHint is the signature of the call whose arguments hold the cursor,
// the parameter being typed emphasized.
func (a *App) macroHint(buf string, off int) (editor.Hint, bool) {
	if !strings.ContainsRune(buf, macro.Sigil) {
		return editor.Hint{}, false
	}
	c, arg, ok := macro.CallAt(buf, off, a.knownMacro)
	if !ok {
		return editor.Hint{}, false
	}
	m, _ := a.resolveMacro(c.Name)
	if arg < len(c.Args) && c.Args[arg].Name != "" {
		arg = m.ParamIndex(c.Args[arg].Name)
	}
	sig, from, to := m.SignatureSpan(arg)
	return editor.Hint{Text: sig, From: from, To: to}, true
}
