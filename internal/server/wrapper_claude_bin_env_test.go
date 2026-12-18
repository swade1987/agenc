package server

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The server is authoritative for AGENC_CLAUDE_BIN: a pool window takes its
// environment from the terminal backend, not from the daemon, so the resume
// command carries the server's value, or clears an inherited one. Each case
// runs with and without the namespaced-install prefix.
func TestBuildWrapperResumeCmd_CarriesServerClaudeBin(t *testing.T) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("cannot determine home dir: %v", err)
	}
	const tricky = "/opt/my tools/it's/claude"
	for _, dirpath := range []string{"/tmp/agenc-test", homeDir + "/.agenc"} {
		t.Run("set "+dirpath, func(t *testing.T) {
			t.Setenv("AGENC_CLAUDE_BIN", tricky)
			s := &Server{agencDirpath: dirpath}
			cmd, err := s.buildWrapperResumeCmd("mission-id-123", "", false)
			if err != nil {
				t.Fatal(err)
			}
			want := `export AGENC_CLAUDE_BIN='/opt/my tools/it'\''s/claude'; `
			if !strings.HasPrefix(cmd, want) {
				t.Errorf("command %q does not start with %q", cmd, want)
			}
			// A shell must read the value back exactly.
			out, err := exec.Command("/bin/sh", "-c", strings.TrimSuffix(want, " ")+` printf %s "$AGENC_CLAUDE_BIN"`).Output()
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != tricky {
				t.Errorf("shell read back %q, want %q", out, tricky)
			}
		})
		t.Run("unset "+dirpath, func(t *testing.T) {
			t.Setenv("AGENC_CLAUDE_BIN", "")
			s := &Server{agencDirpath: dirpath}
			cmd, err := s.buildWrapperResumeCmd("mission-id-123", "", false)
			if err != nil {
				t.Fatal(err)
			}
			// Cleared by an empty export rather than unset, which fish lacks;
			// claudebin and the protected-variable re-application both treat
			// an empty value as unset.
			const clear = "export AGENC_CLAUDE_BIN=; "
			if !strings.HasPrefix(cmd, clear) {
				t.Errorf("command %q does not start by clearing AGENC_CLAUDE_BIN with %q", cmd, clear)
			}
			// An inherited value must read back empty in the shell.
			sh := exec.Command("/bin/sh", "-c", strings.TrimSuffix(clear, " ")+` printf %s "$AGENC_CLAUDE_BIN"`)
			sh.Env = append(os.Environ(), "AGENC_CLAUDE_BIN=/inherited/claude")
			out, err := sh.Output()
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != 0 {
				t.Errorf("shell read back %q after clearing, want empty", out)
			}
		})
	}
}
