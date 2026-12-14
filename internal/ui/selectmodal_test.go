package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func fruitItems() []SelectItem {
	return []SelectItem{
		{Label: "apple", Value: "apple"},
		{Label: "banana", Value: "banana"},
		{Label: "cherry", Value: "cherry"},
		{Label: "grape", Value: "grape"},
	}
}

func TestSelectModalFooterActions(t *testing.T) {
	m := NewSelectModal("t", fruitItems())
	m.Actions = map[string]string{"c": "colonnes", "m": "épingler", "n": "compter", "x": "index", "y": "copier le nom"}
	m.SetSize(120, 10)
	lines := strings.Split(m.View(), "\n")
	foot := lines[len(lines)-1]
	if !strings.HasSuffix(foot, "· y copier le nom") {
		t.Fatalf("wide footer %q", foot)
	}

	m.SetSize(70, 10)
	lines = strings.Split(m.View(), "\n")
	foot = lines[len(lines)-1]
	if !strings.HasSuffix(foot, " …") || strings.Contains(foot, "copier") || lipgloss.Width(foot) > 70 {
		t.Fatalf("narrow footer %q", foot)
	}
	if !strings.Contains(foot, "· c colonnes") {
		t.Fatalf("the first actions should stay: %q", foot)
	}
}
