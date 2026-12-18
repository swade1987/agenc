package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/odyssey/agenc/internal/claudebin"
	"github.com/odyssey/agenc/internal/config"
	"github.com/odyssey/agenc/internal/database"
	"github.com/odyssey/agenc/internal/terminal"
)

// TestMain makes every test in this package independent of whether claude is
// installed on the machine running it: the spawn paths resolve claude before
// they create a window, and CI has no claude. Tests of that preflight put the
// real resolver back with useRealClaudeResolver.
func TestMain(m *testing.M) {
	resolveClaudeBinary = func(string) (claudebin.Result, error) {
		return claudebin.Result{Path: "/stand-in/claude", Source: claudebin.SourceConfig}, nil
	}
	os.Exit(m.Run())
}

// useRealClaudeResolver restores claudebin.Resolve for one test. It only ever
// stats paths; it never runs the binary it finds.
func useRealClaudeResolver(t *testing.T) {
	t.Helper()
	stub := resolveClaudeBinary
	resolveClaudeBinary = claudebin.Resolve
	t.Cleanup(func() { resolveClaudeBinary = stub })
}

// preflightTestServer is a server on a Fake terminal whose config names a
// claude that does not exist. An override never falls through to PATH or the
// fallbacks, so resolution fails the same way on every machine.
func preflightTestServer(t *testing.T, configuredClaude string) (*Server, *terminal.Fake) {
	t.Helper()
	useRealClaudeResolver(t)
	t.Setenv(claudebin.EnvVar, "")
	srv := newIdleTimeoutTestServer(t)
	fake := terminal.NewFake()
	srv.terminal = fake
	srv.cachedConfig.Store(&config.AgencConfig{ClaudeBinary: configuredClaude})
	return srv, fake
}

func calledMethod(fake *terminal.Fake, method string) bool {
	for _, c := range fake.Calls {
		if c == method {
			return true
		}
	}
	return false
}

func TestCreateMissionFailsWith500WhenClaudeDoesNotResolve(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"interactive", `{"tmux_session":"cockpit"}`},
		{"headless cron", `{"headless":true,"source":"cron","source_id":"c1"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, fake := preflightTestServer(t, "/nonexistent/claude")
			req := httptest.NewRequest("POST", "/missions", strings.NewReader(tc.body))
			err := srv.handleCreateMission(httptest.NewRecorder(), req)

			var he *httpError
			if !errors.As(err, &he) || he.status != http.StatusInternalServerError {
				t.Fatalf("expected a 500, got %v", err)
			}
			if !strings.Contains(he.message, `claudeBinary in config.yml is "/nonexistent/claude"`) {
				t.Errorf("500 does not carry the resolver's message: %q", he.message)
			}
			if calledMethod(fake, "CreatePoolWindow") {
				t.Errorf("a pool window was created; calls: %v", fake.Calls)
			}
			missions, err := srv.db.ListMissions(database.ListMissionsParams{IncludeArchived: true})
			if err != nil || len(missions) != 0 {
				t.Errorf("expected no mission row, got %d (err %v)", len(missions), err)
			}
		})
	}
}

// The preflight uses the server's environment as well as its config, because
// the wrapper is handed the server's AGENC_CLAUDE_BIN.
func TestCreateMissionPreflightHonoursServerClaudeBinEnv(t *testing.T) {
	srv, fake := preflightTestServer(t, "")
	t.Setenv(claudebin.EnvVar, "/nonexistent/env-claude")
	req := httptest.NewRequest("POST", "/missions", strings.NewReader(`{"headless":true}`))
	err := srv.handleCreateMission(httptest.NewRecorder(), req)

	var he *httpError
	if !errors.As(err, &he) || he.status != http.StatusInternalServerError {
		t.Fatalf("expected a 500, got %v", err)
	}
	if !strings.Contains(he.message, `AGENC_CLAUDE_BIN environment variable is "/nonexistent/env-claude"`) {
		t.Errorf("500 does not carry the resolver's message: %q", he.message)
	}
	if calledMethod(fake, "CreatePoolWindow") {
		t.Errorf("a pool window was created; calls: %v", fake.Calls)
	}
}

func TestAttachLazyStartFailsWhenClaudeDoesNotResolve(t *testing.T) {
	srv, fake := preflightTestServer(t, "/nonexistent/claude")
	m, err := srv.db.CreateMission("", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = srv.ensureWrapperInPool(m)
	if err == nil || !strings.Contains(err.Error(), `claudeBinary in config.yml is "/nonexistent/claude"`) {
		t.Fatalf("expected the resolver's error, got %v", err)
	}
	if calledMethod(fake, "CreatePoolWindow") {
		t.Errorf("a pool window was created; calls: %v", fake.Calls)
	}
}

func TestReloadFailsWithoutRespawnWhenClaudeDoesNotResolve(t *testing.T) {
	srv, fake := preflightTestServer(t, "/nonexistent/claude")
	m, err := srv.db.CreateMission("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.db.SetTmuxPane(m.ID, "42"); err != nil {
		t.Fatal(err)
	}
	err = srv.reloadMissionInPlace(m, "42", "")
	if err == nil || !strings.Contains(err.Error(), `claudeBinary in config.yml is "/nonexistent/claude"`) {
		t.Fatalf("expected the resolver's error, got %v", err)
	}
	if fake.Respawned["42"] != 0 || calledMethod(fake, "RespawnPane") {
		t.Errorf("pane respawned despite the failed preflight; calls: %v", fake.Calls)
	}
}

// A headless or cron spawn tells the wrapper it is unattended, so a startup
// failure is logged and the window closes rather than waiting for Enter.
func TestSpawnWrapperMarksUnattendedMissions(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  CreateMissionRequest
		want bool
	}{
		{"interactive", CreateMissionRequest{}, false},
		{"headless", CreateMissionRequest{Headless: true}, true},
		{"cron", CreateMissionRequest{Source: "cron", SourceID: "c1"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newIdleTimeoutTestServer(t)
			fake := terminal.NewFake()
			srv.terminal = fake
			m, err := srv.db.CreateMission("", nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := srv.spawnWrapper(m, tc.req); err != nil {
				t.Fatal(err)
			}
			got := strings.Contains(fake.Commands[*m.TmuxPane], " --unattended")
			if got != tc.want {
				t.Errorf("--unattended in %q = %v, want %v", fake.Commands[*m.TmuxPane], got, tc.want)
			}
		})
	}
}
