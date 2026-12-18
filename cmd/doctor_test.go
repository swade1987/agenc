package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odyssey/agenc/internal/config"
	"github.com/odyssey/agenc/internal/server"
)

// TestCheckNoClaudeModificationsOverlay_Absent verifies that the check passes
// cleanly when the retired claude-modifications directory does not exist.
func TestCheckNoClaudeModificationsOverlay_Absent(t *testing.T) {
	agencDirpath := t.TempDir()
	t.Setenv("AGENC_DIRPATH", agencDirpath)

	result := checkNoClaudeModificationsOverlay()
	if !result.passed {
		t.Errorf("expected check to pass when overlay directory absent, got: %s", result.message)
	}
}

// TestCheckNoClaudeModificationsOverlay_Present verifies that the check warns
// when the retired claude-modifications directory exists in the config dir.
func TestCheckNoClaudeModificationsOverlay_Present(t *testing.T) {
	agencDirpath := t.TempDir()
	t.Setenv("AGENC_DIRPATH", agencDirpath)

	// Create the retired overlay directory
	overlayDirpath := filepath.Join(config.GetConfigDirpath(agencDirpath), claudeModificationsDirname)
	if err := os.MkdirAll(overlayDirpath, 0755); err != nil {
		t.Fatalf("failed to create overlay directory: %v", err)
	}

	result := checkNoClaudeModificationsOverlay()
	if result.passed {
		t.Error("expected check to fail when overlay directory exists, but it passed")
	}
	if result.message == "" {
		t.Error("expected a non-empty warning message, got empty string")
	}
}

func healthyDoctorResponse(serverVersion string) *server.DoctorResponse {
	return &server.DoctorResponse{
		ServerVersion: serverVersion,
		ShellPathMode: "interactive",
		PathSource:    "shell: adopted from /bin/zsh (interactive mode)",
		Path:          "/opt/homebrew/bin:/usr/bin:/bin",
		Claude: server.DoctorClaude{
			Path:    "/opt/homebrew/bin/claude",
			Source:  "PATH",
			Version: "2.1.0 (Claude Code)",
		},
		Checks: []server.DoctorCheck{
			{Name: "claude resolves", OK: true, Detail: "/opt/homebrew/bin/claude (from PATH)"},
			{Name: "claude --version", OK: true, Detail: "2.1.0 (Claude Code)"},
		},
	}
}

func TestRenderDoctorReportPrintsEverySectionWithoutANSI(t *testing.T) {
	var buf bytes.Buffer
	failed := renderDoctorReport(&buf, "1.2.3", healthyDoctorResponse("1.2.3"), nil, doctorLocalView{})
	out := buf.String()
	if failed {
		t.Errorf("a healthy report failed:\n%s", out)
	}
	for _, want := range []string{
		"AgenC CLI", "1.2.3",
		"AgenC server", "shellPathMode: interactive", "PATH source: shell: adopted from /bin/zsh",
		"PATH\n  /opt/homebrew/bin\n  /usr/bin\n  /bin\n",
		"claude", "/opt/homebrew/bin/claude", "source: PATH", "2.1.0 (Claude Code)",
		"OK  claude resolves", "OK  claude --version", "OK  server version matches CLI",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("report carries an ANSI escape: %q", out)
	}
}

func TestRenderDoctorReportFlagsAVersionMismatch(t *testing.T) {
	var buf bytes.Buffer
	failed := renderDoctorReport(&buf, "1.2.3", healthyDoctorResponse("1.0.0"), nil, doctorLocalView{})
	out := buf.String()
	if !failed {
		t.Errorf("a version mismatch did not fail:\n%s", out)
	}
	if !strings.Contains(out, "--  server version matches CLI") || !strings.Contains(out, "1.0.0") {
		t.Errorf("mismatch not flagged:\n%s", out)
	}
}

func TestRenderDoctorReportFailsOnAFailedCheck(t *testing.T) {
	resp := healthyDoctorResponse("1.2.3")
	resp.Claude = server.DoctorClaude{Error: "claudeBinary in config.yml is \"/nonexistent\": no such file\nfix it"}
	resp.Checks = []server.DoctorCheck{{Name: "claude resolves", OK: false, Detail: "claudeBinary in config.yml is \"/nonexistent\": no such file"}}
	var buf bytes.Buffer
	failed := renderDoctorReport(&buf, "1.2.3", resp, nil, doctorLocalView{})
	out := buf.String()
	if !failed {
		t.Errorf("a failed check did not fail the report:\n%s", out)
	}
	if !strings.Contains(out, `--  claude resolves: claudeBinary in config.yml is "/nonexistent"`) {
		t.Errorf("failed check not shown:\n%s", out)
	}
	if !strings.Contains(out, "fix it") {
		t.Errorf("the full claude error is not shown:\n%s", out)
	}
}

func TestRenderDoctorReportWithTheServerDown(t *testing.T) {
	local := doctorLocalView{
		Path:   "/shell/bin:/usr/bin",
		Claude: server.DoctorClaude{Path: "/shell/bin/claude", Source: "PATH"},
	}
	var buf bytes.Buffer
	failed := renderDoctorReport(&buf, "1.2.3", nil, errors.New("the AgenC server is not running"), local)
	out := buf.String()
	if !failed {
		t.Errorf("an unreachable server did not fail:\n%s", out)
	}
	for _, want := range []string{"not reachable", "the AgenC server is not running", "PATH (this shell)\n  /shell/bin\n  /usr/bin\n", "path: /shell/bin/claude", "--  server reachable"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("report carries an ANSI escape: %q", out)
	}
}

func TestRunDoctorReturnsAnErrorWhenTheServerIsDown(t *testing.T) {
	agencDirpath := t.TempDir()
	t.Setenv("AGENC_DIRPATH", agencDirpath)
	if err := runDoctor(doctorCmd, nil); err == nil {
		t.Error("runDoctor returned nil with no server running")
	}
}
