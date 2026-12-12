package server

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/odyssey/agenc/internal/config"
	"github.com/odyssey/agenc/internal/terminal"
)

// TestReloadPersistsNewPaneID checks that an in-place reload stores the pane ID
// the backend hands back when it differs from the old one. tmux keeps the pane
// ID across respawn-pane, but another backend may not, and a stale pane ID in
// the DB would orphan the mission from its window.
func TestReloadPersistsNewPaneID(t *testing.T) {
	srv := newIdleTimeoutTestServer(t)
	fake := terminal.NewFake()
	fake.RespawnNewID = "block:new"
	srv.terminal = fake

	mission, err := srv.db.CreateMission("", nil)
	if err != nil {
		t.Fatalf("failed to create mission: %v", err)
	}
	if err := srv.db.SetTmuxPane(mission.ID, "42"); err != nil {
		t.Fatalf("failed to set tmux pane: %v", err)
	}

	// No PID file exists for the mission, so stopWrapper is a no-op and the
	// reload runs end to end against the fake.
	if err := srv.reloadMissionInPlace(mission, "42", ""); err != nil {
		t.Fatalf("reload failed: %v", err)
	}

	reloaded, err := srv.db.GetMission(mission.ID)
	if err != nil || reloaded == nil {
		t.Fatalf("failed to re-read mission: %v", err)
	}
	if reloaded.TmuxPane == nil || *reloaded.TmuxPane != "block:new" {
		t.Fatalf("expected tmux pane %q after reload, got %v", "block:new", reloaded.TmuxPane)
	}
	if fake.Respawned["42"] != 1 {
		t.Errorf("expected pane 42 respawned once, got %d", fake.Respawned["42"])
	}
}

// TestReattachLinkedMissionFocusesWithoutRelinking checks that attaching a
// mission whose window is already linked into the caller's session only
// switches focus to it: linking it again would put a second copy of the
// window into the session.
func TestReattachLinkedMissionFocusesWithoutRelinking(t *testing.T) {
	srv := newIdleTimeoutTestServer(t)
	fake := terminal.NewFake()
	srv.terminal = fake

	mission, err := srv.db.CreateMission("", nil)
	if err != nil {
		t.Fatalf("failed to create mission: %v", err)
	}
	paneID, err := fake.CreatePoolWindow(mission.ShortID, "cmd")
	if err != nil {
		t.Fatalf("failed to create pool window: %v", err)
	}
	if err := fake.ShowWindow(paneID, "cockpit", false); err != nil {
		t.Fatalf("failed to link window: %v", err)
	}
	if err := srv.db.SetTmuxPane(mission.ID, paneID); err != nil {
		t.Fatalf("failed to set tmux pane: %v", err)
	}

	// A live PID (this test process) makes ensureWrapperInPool treat the
	// wrapper as running, so attach does not spawn a fresh pool window.
	if err := os.MkdirAll(config.GetMissionDirpath(srv.agencDirpath, mission.ID), 0o755); err != nil {
		t.Fatalf("failed to create mission dir: %v", err)
	}
	if err := os.WriteFile(config.GetMissionPIDFilepath(srv.agencDirpath, mission.ID), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatalf("failed to write pid file: %v", err)
	}

	fake.Calls = nil
	req := httptest.NewRequest("POST", "/missions/"+mission.ID+"/attach", strings.NewReader(`{"tmux_session":"cockpit"}`))
	req.SetPathValue("id", mission.ID)
	if err := srv.handleAttachMission(httptest.NewRecorder(), req); err != nil {
		t.Fatalf("attach failed: %v", err)
	}

	focused := 0
	for _, call := range fake.Calls {
		switch call {
		case "ShowWindow":
			t.Errorf("re-attach linked the window again; calls: %v", fake.Calls)
		case "FocusWindow":
			focused++
		}
	}
	if focused != 1 {
		t.Errorf("expected one FocusWindow call, got %d; calls: %v", focused, fake.Calls)
	}
}

// TestLinkedPaneIDsDegradesToEmptyOnError checks that a backend failure to
// list linked sessions reads as "nothing attached" rather than blocking the
// caller, matching the degradation the attach guard and idle reaper rely on.
func TestLinkedPaneIDsDegradesToEmptyOnError(t *testing.T) {
	srv := newIdleTimeoutTestServer(t)
	fake := terminal.NewFake()
	fake.Err["LinkedSessions"] = errors.New("no server")
	srv.terminal = fake

	mission, err := srv.db.CreateMission("", nil)
	if err != nil {
		t.Fatalf("failed to create mission: %v", err)
	}
	if err := srv.db.SetTmuxPane(mission.ID, "7"); err != nil {
		t.Fatalf("failed to set tmux pane: %v", err)
	}

	if linked := srv.linkedPaneIDs(); len(linked) != 0 {
		t.Errorf("expected empty linked set on error, got %v", linked)
	}
	if count := srv.countAttachedToNonPool(); count != 0 {
		t.Errorf("expected attached count 0 on error, got %d", count)
	}
}

// findTmuxExecCalls returns the positions of every exec.Command or
// exec.CommandContext call whose command argument is the string literal "tmux".
// exec.CommandContext takes the context first, so its command is argument 1.
func findTmuxExecCalls(fset *token.FileSet, file *ast.File) []string {
	var hits []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "exec" {
			return true
		}
		argIdx := -1
		switch sel.Sel.Name {
		case "Command":
			argIdx = 0
		case "CommandContext":
			argIdx = 1
		}
		if argIdx < 0 || len(call.Args) <= argIdx {
			return true
		}
		lit, ok := call.Args[argIdx].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		if value, err := strconv.Unquote(lit.Value); err == nil && value == "tmux" {
			hits = append(hits, fset.Position(call.Pos()).String())
		}
		return true
	})
	return hits
}

// TestNoTmuxExecInServerPackage guards the seam: every terminal operation the
// server performs goes through s.terminal, so no non-test file in this package
// may run tmux directly.
func TestNoTmuxExecInServerPackage(t *testing.T) {
	// Positive control: the scanner must catch a direct tmux exec, or an empty
	// result below proves nothing.
	controlSrc := "package x\nimport \"os/exec\"\nfunc f() { exec.Command(\"tmux\", \"ls\"); exec.CommandContext(nil, \"tmux\") }\n"
	controlFset := token.NewFileSet()
	controlFile, err := parser.ParseFile(controlFset, "control.go", controlSrc, 0)
	if err != nil {
		t.Fatalf("failed to parse control snippet: %v", err)
	}
	if hits := findTmuxExecCalls(controlFset, controlFile); len(hits) != 2 {
		t.Fatalf("scanner missed the control snippet's tmux execs: got %v", hits)
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("failed to read package dir: %v", err)
	}
	fset := token.NewFileSet()
	scanned := 0
	var violations []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("failed to parse %s: %v", name, err)
		}
		scanned++
		violations = append(violations, findTmuxExecCalls(fset, file)...)
	}
	if scanned == 0 {
		t.Fatal("scanned no source files; the guard is not looking at the package")
	}
	for _, v := range violations {
		t.Errorf("direct tmux exec in internal/server (route it through s.terminal): %s", v)
	}
}
