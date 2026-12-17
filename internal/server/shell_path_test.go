package server

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odyssey/agenc/internal/config"
)

func TestWaitForShellPATH_NilChannelReturns(t *testing.T) {
	s := &Server{}
	done := make(chan struct{})
	go func() {
		s.waitForShellPATH()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("waitForShellPATH blocked on a nil channel")
	}
}

func TestWaitForShellPATH_BlocksUntilClosed(t *testing.T) {
	s := &Server{shellPATHReady: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		s.waitForShellPATH()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("waitForShellPATH returned before the channel was closed")
	case <-time.After(100 * time.Millisecond):
	}
	close(s.shellPATHReady)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("waitForShellPATH did not return after the channel was closed")
	}
}

// newShellPathTestServer returns a Server over a temp agenc dir whose
// config.yml holds configYAML, and the buffer its logger writes to.
func newShellPathTestServer(t *testing.T, configYAML string) (*Server, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := config.GetConfigFilepath(dir)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(configYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	return &Server{
		agencDirpath: dir,
		logger:       log.New(&buf, "", 0),
		cronSyncer:   newCronSyncerWithManager(dir, newMockManager()),
	}, &buf
}

func waitReady(t *testing.T, s *Server, within time.Duration) {
	t.Helper()
	select {
	case <-s.shellPATHReady:
	case <-time.After(within):
		t.Fatalf("shell PATH resolution did not finish within %v", within)
	}
}

func TestStartShellPATHResolution_OffClosesImmediately(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	s, _ := newShellPathTestServer(t, "shellPathMode: off\n")
	s.startShellPATHResolution(context.Background())
	waitReady(t, s, 100*time.Millisecond)
	if got := os.Getenv("PATH"); got != "/usr/bin:/bin" {
		t.Errorf("PATH changed with mode off: %q", got)
	}
	if got := s.cronSyncer.plistPATHValue(); got != "" {
		t.Errorf("plist PATH set with mode off: %q", got)
	}
}

func TestStartShellPATHResolution_InvalidModeTreatedAsOff(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	s, buf := newShellPathTestServer(t, "shellPathMode: bogus\n")
	s.startShellPATHResolution(context.Background())
	waitReady(t, s, 100*time.Millisecond)
	if got := os.Getenv("PATH"); got != "/usr/bin:/bin" {
		t.Errorf("PATH changed with an invalid mode: %q", got)
	}
	if !strings.Contains(buf.String(), "Shell PATH:") {
		t.Errorf("expected the invalid mode to be logged, got %q", buf.String())
	}
}

func TestStartShellPATHResolution_AdoptsStandInShell(t *testing.T) {
	shellDir := t.TempDir()
	shell := filepath.Join(shellDir, "standin-shell")
	body := "#!/bin/sh\n/bin/echo noise\n/bin/echo __AGENC_PATH_BEGIN__\n/bin/echo /e2e/bin:/usr/bin\n/bin/echo __AGENC_PATH_END__\n"
	if err := os.WriteFile(shell, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	t.Setenv("PATH", "/usr/bin:/bin")

	s, buf := newShellPathTestServer(t, "shellPathMode: login\n")
	s.startShellPATHResolution(context.Background())
	waitReady(t, s, 15*time.Second)

	if got, want := os.Getenv("PATH"), "/e2e/bin:/usr/bin:/bin"; got != want {
		t.Errorf("PATH = %q, want %q", got, want)
	}
	if got, want := s.cronSyncer.plistPATHValue(), "/e2e/bin:/usr/bin"; got != want {
		t.Errorf("plist PATH = %q, want %q", got, want)
	}
	logged := buf.String()
	for _, want := range []string{"mode=login", "shell=" + shell, "PATH=/e2e/bin:/usr/bin:/bin", "shellPathMode: off"} {
		if !strings.Contains(logged, want) {
			t.Errorf("log %q lacks %q", logged, want)
		}
	}
	if strings.Contains(logged, "noise") || strings.Contains(logged, "\x1b") {
		t.Errorf("log carries shell output or ANSI: %q", logged)
	}
}

func TestStartShellPATHResolution_FailureKeepsInheritedPATH(t *testing.T) {
	shellDir := t.TempDir()
	shell := filepath.Join(shellDir, "failing-shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	t.Setenv("PATH", "/usr/bin:/bin")

	s, buf := newShellPathTestServer(t, "shellPathMode: login\n")
	s.startShellPATHResolution(context.Background())
	waitReady(t, s, 15*time.Second)

	if got := os.Getenv("PATH"); got != "/usr/bin:/bin" {
		t.Errorf("PATH changed after a failed resolution: %q", got)
	}
	if got := s.cronSyncer.plistPATHValue(); got != "" {
		t.Errorf("plist PATH set after a failed resolution: %q", got)
	}
	if !strings.Contains(buf.String(), "keeping inherited PATH") {
		t.Errorf("expected failure log, got %q", buf.String())
	}
}
