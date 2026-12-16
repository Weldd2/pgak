package macro

import (
	"errors"
	"strings"
	"testing"
)

func testResolver(ms ...Macro) Resolver {
	return func(name string) (Macro, bool) {
		for _, m := range ms {
			if m.Name == name {
				return m, true
			}
		}
		return Macro{}, false
	}
}

var flags = Macro{
	Name:   "user-flags",
	Params: []Param{{Name: "user_id"}, {Name: "center_id"}, {Name: "lim", Default: "10", HasDefault: true}},
	Body:   "SELECT * FROM flags WHERE user_id = :user_id AND center_id IN (:center_id) LIMIT :lim;",
}

func TestExpand(t *testing.T) {
	r := testResolver(flags,
		Macro{Name: "n", Body: "42"},
		Macro{Name: "wrap", Params: []Param{{Name: "q"}}, Body: "SELECT count(*) FROM (:q) s"},
		Macro{Name: "loop", Body: "SELECT @loop"},
		Macro{Name: "cast", Params: []Param{{Name: "v"}}, Body: "SELECT :v::int, ':v', 'a:v 12:30', a[1:v] -- :v\n, :other /* :v */"},
		Macro{Name: "do", Params: []Param{{Name: "s"}, {Name: "o"}},
			Body: "DO $$\nDECLARE v text := ':s';\nBEGIN\n  EXECUTE format('ALTER TABLE %I OWNER TO %I', v, :o::text);\nEND;\n$$"},
	)
	cases := []struct{ in, want string }{
		{"@user-flags(42, 23)", "SELECT * FROM flags WHERE user_id = 42 AND center_id IN (23) LIMIT 10"},
		{"@user-flags(42, (1, 2), 5);", "SELECT * FROM flags WHERE user_id = 42 AND center_id IN ((1, 2)) LIMIT 5;"},
		{"@user-flags(center_id => 7, user_id => 'a,b')", "SELECT * FROM flags WHERE user_id = 'a,b' AND center_id IN (7) LIMIT 10"},
		{"@user-flags(1, lim => 3, center_id => 2)", "SELECT * FROM flags WHERE user_id = 1 AND center_id IN (2) LIMIT 3"},
		{"select @n, @n-1, @n()", "select 42, 42-1, 42"},
		{"@wrap(@user-flags(1, @n))", "SELECT count(*) FROM (SELECT * FROM flags WHERE user_id = 1 AND center_id IN (42) LIMIT 10) s"},
		// not calls: operators, quoted text, comments, unknown names
		{"select a @> b, c <@ d, e @@ f, @ -5, '@n', \"@n\" -- @n\n/* @n */", "select a @> b, c <@ d, e @@ f, @ -5, '@n', \"@n\" -- @n\n/* @n */"},
		{"select @unknown(1), x@n", "select @unknown(1), x@n"},
		{"@cast(7)", "SELECT 7::int, '7', 'a:v 12:30', a[1:v] -- :v\n, :other /* :v */"},
		// the body of a DO block is a dollar-quoted string: still substituted
		{"@do(msp13, 'rw')", "DO $$\nDECLARE v text := 'msp13';\nBEGIN\n  EXECUTE format('ALTER TABLE %I OWNER TO %I', v, 'rw'::text);\nEND;\n$$"},
	}
	for _, c := range cases {
		got, err := Expand(c.in, r)
		if err != nil || got != c.want {
			t.Errorf("Expand(%q)\n got  %q (%v)\n want %q", c.in, got, err, c.want)
		}
	}
}

func TestExpandErrors(t *testing.T) {
	r := testResolver(flags, Macro{Name: "loop", Body: "SELECT @loop"},
		Macro{Name: "a", Body: "@b"}, Macro{Name: "b", Body: "@a"})
	cases := []struct {
		in   string
		kind ErrKind
	}{
		{"@user-flags(1)", ErrMissingArg},
		{"@user-flags", ErrMissingArg},
		{"@user-flags(1, 2, 3, 4)", ErrTooManyArgs},
		{"@user-flags(1, nope => 2)", ErrUnknownArg},
		{"@user-flags(1, 2, user_id => 3)", ErrDupArg},
		{"@user-flags(user_id => 1, 2)", ErrPositional},
		{"@user-flags(1, , 3)", ErrEmptyArg},
		{"@user-flags(1, 2", ErrUnclosed},
		{"@loop", ErrCycle},
		{"@a", ErrCycle},
	}
	for _, c := range cases {
		_, err := Expand(c.in, r)
		var me *Error
		if !errors.As(err, &me) || me.Kind != c.kind {
			t.Errorf("Expand(%q): %v, want kind %d", c.in, err, c.kind)
		}
	}
}

func TestInferParams(t *testing.T) {
	got := InferParams("SELECT :b, :a::text, x::int, '12:30 x:no', arr[1:n], :b -- :c")
	var names []string
	for _, p := range got {
		names = append(names, p.String())
	}
	if strings.Join(names, ",") != "b,a" {
		t.Fatalf("got %v", names)
	}
	// quoted text counts: the body of a DO block, a value passed as a string
	names = nil
	for _, p := range InferParams("DO $$ BEGIN PERFORM ':role', :owner; END $$") {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "role,owner" {
		t.Fatalf("got %v", names)
	}
}

func TestParseParams(t *testing.T) {
	ps, err := ParseParams([]string{"user_id", " lim = 10 ", ""})
	if err != nil || len(ps) != 2 || ps[1].Name != "lim" || ps[1].Default != "10" || !ps[1].HasDefault {
		t.Fatalf("%+v %v", ps, err)
	}
	for _, bad := range [][]string{{"1x"}, {"a b"}, {"a", "a"}} {
		if _, err := ParseParams(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestValidName(t *testing.T) {
	for _, ok := range []string{"a", "user-flags", "_x1", "été"} {
		if !ValidName(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "1a", "-a", "a-", "a b", "a.b"} {
		if ValidName(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSignature(t *testing.T) {
	sig, from, to := flags.SignatureSpan(1)
	if sig != "@user-flags(user_id, center_id, lim=10)" || string([]rune(sig)[from:to]) != "center_id" {
		t.Fatalf("%q [%d,%d)", sig, from, to)
	}
	if s := (Macro{Name: "n"}).Signature(); s != "@n" {
		t.Fatalf("%q", s)
	}
}

// cursorCall asks CallAt with the cursor at the "|" of sql.
func cursorCall(sql string) (string, int, bool) {
	off := len([]rune(sql[:strings.Index(sql, "|")]))
	c, arg, ok := CallAt(strings.Replace(sql, "|", "", 1), off, nil)
	return c.Name, arg, ok
}

func TestCallAt(t *testing.T) {
	cases := []struct {
		sql  string
		name string
		arg  int
		ok   bool
	}{
		{"select @f(|", "f", 0, true},
		{"select @f(1, |", "f", 1, true},
		{"select @f(1, 2|, 3)", "f", 1, true},
		{"select @f(1, (2, |3), 4)", "f", 1, true},
		{"select @f(1, @g(2, |), 4)", "g", 1, true},
		{"select @f(1, @g(2), |4)", "f", 2, true},
		{"select @f(1)|", "", 0, false},
		{"select @f|(1)", "", 0, false},
		{"select '@f(|'", "", 0, false},
	}
	for _, c := range cases {
		name, arg, ok := cursorCall(c.sql)
		if name != c.name || arg != c.arg || ok != c.ok {
			t.Errorf("%q: %q %d %v", c.sql, name, arg, ok)
		}
	}
}
