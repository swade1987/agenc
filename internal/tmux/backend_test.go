package tmux

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/odyssey/agenc/internal/terminal"
)

func TestParsePaneSessions(t *testing.T) {
	out := "agenc-pool %1\nagenc %1\nwork %1\nagenc-pool %2\nbadline\n"
	got := parsePaneSessions(out, "agenc-pool")
	want := map[string][]string{"1": {"agenc", "work"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParsePaneSessionsEmpty(t *testing.T) {
	got := parsePaneSessions("", "agenc-pool")
	if got == nil || len(got) != 0 {
		t.Fatalf("want empty non-nil map, got %#v", got)
	}
}

func TestParsePanePIDs(t *testing.T) {
	got := parsePanePIDs("%3 123\n%4 x\n")
	want := []terminal.PaneInfo{{PaneID: "3", PID: 123}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFindWindowIndex(t *testing.T) {
	out := "%7 2\n%8 5\n"
	if got := findWindowIndex(out, "8"); got != "5" {
		t.Fatalf("got %q, want 5", got)
	}
	if got := findWindowIndex(out, "9"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

type testLogger struct{}

func (testLogger) Printf(string, ...any) {}

func TestRespawnPaneRestoresRemainOnExitWhenStopFails(t *testing.T) {
	b := NewBackend("agenc-pool", testLogger{})
	var calls []string
	fake := func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if len(args) > 0 && args[0] == "display-message" {
			if args[len(args)-1] == "#{pane_id}" {
				return []byte("%5\n"), nil
			}
			return []byte("@2\n"), nil
		}
		return nil, nil
	}
	b.run = fake
	b.runCombined = fake

	stopErr := errors.New("stop failed")
	_, err := b.RespawnPane("5", "cmd", func() error { return stopErr })
	if !errors.Is(err, stopErr) {
		t.Fatalf("want stop error, got %v", err)
	}
	var restored bool
	for _, c := range calls {
		if strings.HasPrefix(c, "respawn-pane") {
			t.Fatalf("respawn-pane must not run after a failed stop: %v", calls)
		}
		if c == "set-option -w -t @2 remain-on-exit off" {
			restored = true
		}
	}
	if !restored {
		t.Fatalf("remain-on-exit off not restored: %v", calls)
	}
}

func TestSessionOfPaneAsksTmuxForTheSessionName(t *testing.T) {
	b := NewBackend("agenc-pool", testLogger{})
	var calls []string
	b.run = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return []byte("agenc\n"), nil
	}
	got, err := b.SessionOfPane("42")
	if err != nil || got != "agenc" {
		t.Fatalf("SessionOfPane = %q, %v; want agenc", got, err)
	}
	want := []string{"display-message -p -t %42 #{session_name}"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("tmux calls = %v, want %v", calls, want)
	}
}

func TestTmuxTitleCarriesStatusIsFalse(t *testing.T) {
	if NewBackend("pool", nil).TitleCarriesStatus() {
		t.Fatal("tmux titles do not carry status; the status bar does")
	}
}

// TestLinkedSessionsTellsNoServerFromAFailedQuery runs the real tmux client
// against an isolated socket directory, so it pins the wording tmux uses for
// each state. No tmux server is started or touched.
func TestLinkedSessionsTellsNoServerFromAFailedQuery(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	// makeSocket leaves a socket file at path that nobody listens on.
	makeSocket := func(t *testing.T, path string) {
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			t.Fatalf("failed to create a socket: %v", err)
		}
		listener.SetUnlinkOnClose(false)
		if err := listener.Close(); err != nil {
			t.Fatalf("failed to close the socket: %v", err)
		}
	}
	tests := []struct {
		name         string
		setUp        func(t *testing.T, socketFilepath string)
		wantNoServer bool
	}{
		{"no socket", func(*testing.T, string) {}, true},
		{"socket nobody listens on", makeSocket, true},
		{"socket that may not be opened", func(t *testing.T, path string) {
			if os.Getuid() == 0 {
				t.Skip("root may open any socket")
			}
			makeSocket(t, path)
			if err := os.Chmod(path, 0); err != nil {
				t.Fatalf("failed to chmod the socket: %v", err)
			}
		}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Short, because a unix socket path is limited to about 104 bytes.
			dirpath, err := os.MkdirTemp("/tmp", "agenc-tmuxlinks-")
			if err != nil {
				t.Fatalf("failed to create a socket directory: %v", err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dirpath) })
			t.Setenv("TMUX", "")
			t.Setenv("TMUX_TMPDIR", dirpath)
			socketDirpath := filepath.Join(dirpath, tmuxSocketSubdirname())
			if err := os.Mkdir(socketDirpath, 0o700); err != nil {
				t.Fatalf("failed to create the socket directory: %v", err)
			}
			test.setUp(t, filepath.Join(socketDirpath, "default"))

			links, err := NewBackend("agenc-pool", testLogger{}).LinkedSessions()
			if err == nil {
				t.Fatal("expected an error")
			}
			if len(links) != 0 {
				t.Errorf("expected no links, got %v", links)
			}
			if got := errors.Is(err, terminal.ErrNoServer); got != test.wantNoServer {
				t.Errorf("errors.Is(err, ErrNoServer) = %v, want %v: %v", got, test.wantNoServer, err)
			}
		})
	}
}

// stubTmux puts a tmux on PATH that prints stdout and stderr and exits with
// exitCode, for the answers of a live server, which no test here may start.
func stubTmux(t *testing.T, stdout, stderr string, exitCode int) {
	t.Helper()
	dirpath := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s' \"$STUB_STDOUT\"\nprintf '%%s' \"$STUB_STDERR\" >&2\nexit %d\n", exitCode)
	if err := os.WriteFile(filepath.Join(dirpath, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatalf("failed to write the tmux stub: %v", err)
	}
	t.Setenv("PATH", dirpath)
	t.Setenv("STUB_STDOUT", stdout)
	t.Setenv("STUB_STDERR", stderr)
}

// TestLinkedSessionsOnAServerWithNoSessions checks that a running server with
// no sessions reads as "nothing linked", although tmux fails the query.
// scripts/e2e-palette-test.sh runs the same case on a real server.
func TestLinkedSessionsOnAServerWithNoSessions(t *testing.T) {
	stubTmux(t, "", "no current target\n", 1)
	links, err := NewBackend("agenc-pool", testLogger{}).LinkedSessions()
	if err != nil || links == nil || len(links) != 0 {
		t.Fatalf("got %v, %v; want an empty map and no error", links, err)
	}
}

// TestSessionPaneIDs uses the wording tmux 3.8a printed for each state.
func TestSessionPaneIDs(t *testing.T) {
	tests := []struct {
		name           string
		stdout, stderr string
		exitCode       int
		want           map[string]bool // nil means an error is expected
	}{
		{"panes", "%3\n%14\n", "", 0, map[string]bool{"3": true, "14": true}},
		{"no such session", "", "can't find session: work\n", 1, map[string]bool{}},
		{"server with no sessions", "", "no current target\n", 1, map[string]bool{}},
		{"no server", "", "no server running on /tmp/tmux-501/default\n", 1, map[string]bool{}},
		{"socket that may not be opened", "", "error connecting to /tmp/tmux-501/default (Permission denied)\n", 1, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stubTmux(t, test.stdout, test.stderr, test.exitCode)
			got, err := SessionPaneIDs("work")
			if (err != nil) != (test.want == nil) || !reflect.DeepEqual(got, test.want) {
				t.Errorf("got %v, %v; want %v", got, err, test.want)
			}
		})
	}
}

func TestLinkedSessionsReportsAFailureWithoutStderr(t *testing.T) {
	b := NewBackend("agenc-pool", testLogger{})
	queryErr := errors.New("fork failed")
	b.run = func(...string) ([]byte, error) { return nil, queryErr }
	if _, err := b.LinkedSessions(); !errors.Is(err, queryErr) || errors.Is(err, terminal.ErrNoServer) {
		t.Fatalf("want the query's own error and not ErrNoServer, got %v", err)
	}
}

// tmuxWithOneSession answers like a tmux 3.8a server whose only session is
// sessionName, with panes %5 and %6 in window 1, and records the commands that
// change something. The rules for a target that names no session were measured
// on a real server: "=name:" fails, "=name" falls back to another session, and
// "name:" matches the start of a session's name.
func tmuxWithOneSession(sessionName string, changes *[]string) func(args ...string) ([]byte, error) {
	return func(args ...string) ([]byte, error) {
		target := args[slices.Index(args, "-t")+1]
		name, _, isSessionTarget := strings.Cut(target, ":")
		exactName, isExact := strings.CutPrefix(name, "=")
		if isSessionTarget && exactName != sessionName && (isExact || !strings.HasPrefix(sessionName, name)) {
			return nil, fmt.Errorf("can't find session: %s", exactName)
		}
		if args[0] != "list-panes" {
			*changes = append(*changes, strings.Join(args, " "))
			return nil, nil
		}
		format := args[len(args)-1]
		line := strings.NewReplacer("#{window_id}", "@2", "#{window_index}", "1", "#{pane_pid}", "123").Replace(format) + "\n"
		return []byte(strings.ReplaceAll(line, "#{pane_id}", "%5") + strings.ReplaceAll(line, "#{pane_id}", "%6")), nil
	}
}

// TestSessionLookupsNameTheExactSession runs each lookup when its session
// exists, and when it is missing but another session's name starts the same way.
// The missing session must never be answered, or changed, through the other one.
func TestSessionLookupsNameTheExactSession(t *testing.T) {
	const session = "work"
	tests := []struct {
		name string
		// lookup reports whether the backend says it found the session.
		lookup func(b *Backend) bool
		// silent marks a best-effort call that reports nothing, so only what it
		// changes can show a wrong answer.
		silent bool
		// wantChanges is what the lookup changes when the session exists.
		wantChanges []string
	}{
		{"PaneInSession", func(b *Backend) bool { return b.PaneInSession("5", session) }, false, nil},
		{"ListMissionPanes", func(b *Backend) bool {
			panes, err := b.ListMissionPanes(true)
			return err == nil && len(panes) == 2
		}, false, nil},
		{"HideWindow", func(b *Backend) bool { return b.HideWindow("5", session) == nil }, false,
			[]string{"unlink-window -t =work:1"}},
		{"FocusWindow", func(b *Backend) bool { b.FocusWindow("5", session); return false }, true,
			[]string{"select-window -t =work:1"}},
		{"KillOtherPanesInWindow", func(b *Backend) bool { b.KillOtherPanesInWindow("5"); return false }, true,
			[]string{"kill-pane -t %6"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var changes []string
			b := NewBackend(session, testLogger{}) // the pool lookups ask about this session too
			b.run = tmuxWithOneSession(session, &changes)
			b.runCombined = b.run
			if found := test.lookup(b); found == test.silent || !slices.Equal(changes, test.wantChanges) {
				t.Errorf("session exists: found %v, changed %v, want %v", found, changes, test.wantChanges)
			}

			changes = nil
			b.run = tmuxWithOneSession("workshop", &changes)
			b.runCombined = b.run
			if found := test.lookup(b); found || len(changes) != 0 {
				t.Errorf("session missing: another session answered (found %v, changed %v)", found, changes)
			}
		})
	}
}
