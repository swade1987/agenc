package rex

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type nopLogger struct{}

func (nopLogger) Printf(string, ...any) {}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// fakeRex records every argv and answers from a map keyed by the argv joined
// with spaces; an unknown argv is an error.
type fakeRex struct {
	calls   [][]string
	answers map[string][]byte
}

func (f *fakeRex) run(args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	out, ok := f.answers[strings.Join(args, " ")]
	if !ok {
		return nil, errors.New("unexpected rex call: " + strings.Join(args, " "))
	}
	return out, nil
}

func newTestBackend(f *fakeRex) *Backend {
	b := NewBackend("pool", nopLogger{})
	b.run = f.run
	return b
}

const (
	fixtureSessionID = "session:01a26bf5-480b-7d84-a48f-9fe73b6de66d"
	fixtureBlockID   = "block:01a26bf5-480b-7e44-aada-b7da56da3f2d"
	fixtureWindowID  = "window:01a26bf5-481f-79d3-ab0f-829d14728455"
)

func TestCreatePoolWindowArgs(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		"--autostart=false ls --json": []byte(`{"sessions":[{"session_id":"session:p","label":"pool"}]}`),
		"--autostart=false window new -s pool mission-1 --focus=false --json -- sh -c echo hi; sleep 1": fixture(t, "window-new.json"),
	}}
	id, err := newTestBackend(f).CreatePoolWindow("mission-1", "echo hi; sleep 1")
	if err != nil {
		t.Fatal(err)
	}
	if id != "block:01a26bf5-6c09-7363-9ffd-6c61d6baf44e" {
		t.Errorf("got block id %q", id)
	}
	want := []string{"--autostart=false", "window", "new", "-s", "pool", "mission-1", "--focus=false", "--json", "--", "sh", "-c", "echo hi; sleep 1"}
	if len(f.calls) != 2 || !reflect.DeepEqual(f.calls[1], want) {
		t.Errorf("argv = %v, want %v", f.calls, want)
	}
}

// Two sessions: the pool (label "pool") and "work". Each holds the fixture's
// window-ls shape, with different block IDs.
func twoSessionFake(t *testing.T) *fakeRex {
	ls := []byte(`{"sessions":[{"session_id":"session:p","label":"pool"},{"session_id":"session:w","label":"work"},{"session_id":"session:nolabel"}]}`)
	win := func(block string) []byte {
		return []byte(`{"windows":[{"window_id":"window:x","layers":[{"blocks":[{"block_id":"` + block + `"}]}]}]}`)
	}
	return &fakeRex{answers: map[string][]byte{
		"--autostart=false ls --json":                           ls,
		"--autostart=false window ls -s session:p --json":       win("block:pool1"),
		"--autostart=false window ls -s session:w --json":       win("block:work1"),
		"--autostart=false window ls -s session:nolabel --json": win("block:anon1"),
		"--autostart=false block call -b block:pool1 process":   fixture(t, "block-process.json"),
		"--autostart=false block call -b block:work1 process":   fixture(t, "block-process.json"),
		"--autostart=false block call -b block:anon1 process":   fixture(t, "block-process.json"),
	}}
}

func TestLinkedSessionsFromFixtures(t *testing.T) {
	got, err := newTestBackend(twoSessionFake(t)).LinkedSessions()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"block:work1": {"work"}, "block:anon1": {"session:nolabel"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if _, ok := got["block:pool1"]; ok {
		t.Error("pool block must be absent")
	}
}

func TestListMissionPanesPIDs(t *testing.T) {
	f := twoSessionFake(t)
	panes, err := newTestBackend(f).ListMissionPanes(false)
	if err != nil || len(panes) != 3 {
		t.Fatalf("panes=%v err=%v", panes, err)
	}
	for _, c := range f.calls {
		if c[len(c)-1] == "process" {
			t.Errorf("withPIDs=false must not call process: %v", c)
		}
	}
	panes, err = newTestBackend(f).ListMissionPanes(true)
	if err != nil || len(panes) != 3 || panes[0].PID != 55921 {
		t.Fatalf("panes=%v err=%v", panes, err)
	}
}

func TestSessionOfPaneAndPaneInSession(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		"--autostart=false block inspect block:work1 --json": []byte(`{"session_id":"session:w","block":{"window_id":"window:x"}}`),
		"--autostart=false ls --json":                        []byte(`{"sessions":[{"session_id":"session:w","label":"work"},{"session_id":"session:n"}]}`),
		"--autostart=false block inspect block:anon1 --json": []byte(`{"session_id":"session:n","block":{"window_id":"window:y"}}`),
	}}
	b := newTestBackend(f)
	if s, err := b.SessionOfPane("block:work1"); err != nil || s != "work" {
		t.Errorf("got %q, %v", s, err)
	}
	if s, err := b.SessionOfPane("block:anon1"); err != nil || s != "session:n" {
		t.Errorf("got %q, %v", s, err)
	}
	if !b.PaneInSession("block:work1", "work") || !b.PaneInSession("block:work1", "session:w") || b.PaneInSession("block:work1", "other") {
		t.Error("PaneInSession mismatch")
	}
}

func TestDestroyWindowAndEnsure(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		"--autostart=false block inspect " + fixtureBlockID + " --json":                 []byte(`{"session_id":"` + fixtureSessionID + `","block":{"window_id":"` + fixtureWindowID + `"}}`),
		"--autostart=false window close -s " + fixtureSessionID + " " + fixtureWindowID: nil,
		"--autostart=false ls --json":                                                   fixture(t, "ls.json"),
		"--autostart=false new pool":                                                    nil,
	}}
	b := newTestBackend(f)
	if err := b.DestroyWindow(fixtureBlockID); err != nil {
		t.Fatal(err)
	}
	if err := b.EnsureSession("agenc-fixture-1527820558"); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if c[1] == "new" {
			t.Fatalf("EnsureSession created an existing session: %v", c)
		}
	}
	if err := b.EnsurePool(); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if !reflect.DeepEqual(last, []string{"--autostart=false", "new", "pool"}) {
		t.Errorf("EnsurePool last call = %v", last)
	}
}

func TestQueriesDegradeWhenRexFails(t *testing.T) {
	b := NewBackend("pool", nopLogger{})
	b.run = func(args ...string) ([]byte, error) { return nil, errors.New("boom") }
	if b.PaneExists("block:x") {
		t.Error("PaneExists should be false")
	}
	if b.PaneInSession("block:x", "s") {
		t.Error("PaneInSession should be false")
	}
	if m, _ := b.LinkedSessions(); len(m) != 0 {
		t.Errorf("LinkedSessions = %v", m)
	}
	if p, _ := b.ListMissionPanes(true); len(p) != 0 {
		t.Errorf("ListMissionPanes = %v", p)
	}
	if err := b.RequireRunning(); err == nil || !strings.Contains(strings.ToLower(err.Error()), "rex") {
		t.Errorf("RequireRunning err = %v", err)
	}
	if b.Name() != "rex" {
		t.Error("Name")
	}
}

func TestCreatePoolWindowEnsuresPoolFirst(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		"--autostart=false ls --json": []byte(`{"sessions":[{"session_id":"session:w","label":"work"}]}`),
		"--autostart=false new pool":  nil,
		"--autostart=false window new -s pool m --focus=false --json -- sh -c true": fixture(t, "window-new.json"),
	}}
	if _, err := newTestBackend(f).CreatePoolWindow("m", "true"); err != nil {
		t.Fatal(err)
	}
	var seq []string
	for _, c := range f.calls {
		seq = append(seq, c[1])
	}
	if !reflect.DeepEqual(seq, []string{"ls", "new", "window"}) {
		t.Errorf("call order = %v, want [ls new window]", seq)
	}
}
