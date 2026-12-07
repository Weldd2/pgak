package editor

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	UseMemoryClipboard() // never read or overwrite the real clipboard in tests
	os.Exit(m.Run())
}
