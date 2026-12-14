package i18n

import (
	"regexp"
	"sort"
	"testing"
)

var verbs = regexp.MustCompile(`%[a-z]`)

// Both locales must define the same keys, with the same format verbs in the
// same order: a missing key silently falls back, a wrong verb garbles the
// message.
func TestLocalesMatch(t *testing.T) {
	en, fr := translations["en"], translations["fr"]
	if len(en) == 0 || len(fr) == 0 {
		t.Fatal("locales not loaded")
	}
	var keys []string
	for k := range en {
		keys = append(keys, k)
		if _, ok := fr[k]; !ok {
			t.Errorf("missing in fr: %s", k)
		}
	}
	for k := range fr {
		if _, ok := en[k]; !ok {
			t.Errorf("missing in en: %s", k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		a, b := verbs.FindAllString(en[k], -1), verbs.FindAllString(fr[k], -1)
		if len(a) != len(b) {
			t.Errorf("%s: format verbs differ: en %v, fr %v", k, a, b)
			continue
		}
		for i := range a {
			if a[i] != b[i] {
				t.Errorf("%s: format verbs differ: en %v, fr %v", k, a, b)
				break
			}
		}
	}
}

func TestFallbacks(t *testing.T) {
	defer SetLanguage(CurrentLanguage())
	SetLanguage("fr")
	if T("header.schema") != "Schéma" {
		t.Fatalf("fr: %q", T("header.schema"))
	}
	SetLanguage("xx") // unknown: ignored
	if CurrentLanguage() != "fr" {
		t.Fatal("unknown language accepted")
	}
	if T("no.such.key") != "no.such.key" {
		t.Fatal("an unknown key should come back as is")
	}
}
