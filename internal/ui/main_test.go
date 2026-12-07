package ui

import (
	"os"
	"testing"

	"github.com/Weldd2/pgak/internal/config"
	"github.com/Weldd2/pgak/internal/ui/editor"
)

func TestMain(m *testing.M) {
	config.UseMemoryKeyring() // never touch the real OS keychain in tests
	editor.UseMemoryClipboard()
	// nor the real config / session files (os.UserConfigDir follows these)
	tmp, err := os.MkdirTemp("", "pgak-test")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", tmp)
	os.Setenv("XDG_CONFIG_HOME", tmp)
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}
