package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsFirstRun(t *testing.T) {
	agencDirpath := filepath.Join(t.TempDir(), "agenc")
	check := func(when string, want bool) {
		t.Helper()
		got, err := IsFirstRun(agencDirpath)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: IsFirstRun = %v, want %v", when, got, want)
		}
	}

	check("no agenc directory", true)
	// What a command that fails before setup leaves behind.
	if err := EnsureDirStructure(agencDirpath); err != nil {
		t.Fatal(err)
	}
	check("agenc directory without config/", true)
	if err := os.Mkdir(GetConfigDirpath(agencDirpath), 0755); err != nil {
		t.Fatal(err)
	}
	check("config/ exists", false)
}
