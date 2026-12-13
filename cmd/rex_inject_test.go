package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odyssey/agenc/internal/config"
)

// TestRexInjectAndUninjectCallRexWithAutostartOff runs both commands against a
// fake rex that is the only thing on PATH, so no real Rex server can be
// reached, and checks every call carries --autostart=false.
func TestRexInjectAndUninjectCallRexWithAutostartOff(t *testing.T) {
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(tmp, "rex.log")
	initPath := filepath.Join(tmp, "rexcfg", "init.lua")
	script := `#!/bin/sh
echo "$*" >> '` + logPath + `'
case "$2" in
  config) echo '{"diagnostics": []}' ;;
  keymap) echo '{"config": {"path": "` + initPath + `"}, "bindings": [{"source": "agenc.lua:130"}]}' ;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "rex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv(config.TestEnvVar, "")
	t.Setenv("AGENC_DIRPATH", filepath.Join(tmp, "agenc"))
	t.Setenv("REX_CONFIG", initPath)

	var out bytes.Buffer
	rexInjectCmd.SetOut(&out)
	rexUninjectCmd.SetOut(&out)
	t.Cleanup(func() {
		rexInjectCmd.SetOut(nil)
		rexUninjectCmd.SetOut(nil)
	})
	if err := runRexInject(rexInjectCmd, nil); err != nil {
		t.Fatal(err)
	}
	if err := runRexUninject(rexUninjectCmd, nil); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{
		"--autostart=false config check " + initPath + " --json",
		"--autostart=false config reload --json",
		"--autostart=false keymap --json",
		"--autostart=false config reload --json",
		"--autostart=false keymap --json",
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("rex calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
	if _, err := os.Stat(initPath); !os.IsNotExist(err) {
		t.Errorf("init.lua inject created still exists after uninject (err %v)", err)
	}
	if !strings.Contains(out.String(), "Rex reports 1 bindings from agenc.lua") {
		t.Errorf("output:\n%s", out.String())
	}
}
