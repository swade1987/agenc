package rex

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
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

const (
	inspectW1  = "--autostart=false block inspect block:w1 --json"
	inspectP1  = "--autostart=false block inspect block:p1 --json"
	lsPoolWork = "--autostart=false ls --json"
)

func inspectJSON(session, window string) []byte {
	return []byte(`{"session_id":"` + session + `","block":{"window_id":"` + window + `"}}`)
}

var poolWorkSessions = []byte(`{"sessions":[{"session_id":"session:p","label":"pool"},{"session_id":"session:w","label":"work"}]}`)

func TestHideWindowNotInSessionIsNoop(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		inspectP1:  inspectJSON("session:p", "window:x"),
		lsPoolWork: poolWorkSessions,
	}}
	if err := newTestBackend(f).HideWindow("block:p1", "work"); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if c[1] == "window" || c[1] == "new" {
			t.Errorf("hide of a pane not in the session must not mutate: %v", c)
		}
	}
}

func TestHideWindowMovesToPoolAfterEnsure(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		inspectW1:  inspectJSON("session:w", "window:x"),
		lsPoolWork: poolWorkSessions,
		"--autostart=false window move window:x -s session:w --to pool": nil,
	}}
	if err := newTestBackend(f).HideWindow("block:w1", "work"); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	want := []string{"--autostart=false", "window", "move", "window:x", "-s", "session:w", "--to", "pool"}
	if !reflect.DeepEqual(last, want) {
		t.Errorf("last argv = %v, want %v", last, want)
	}
}

func TestShowWindowMovesWithFocusFlag(t *testing.T) {
	for _, focus := range []bool{true, false} {
		f := &fakeRex{answers: map[string][]byte{
			inspectP1:  inspectJSON("session:p", "window:x"),
			lsPoolWork: poolWorkSessions,
			"--autostart=false window move window:x -s session:p --to work --focus": nil,
			"--autostart=false window move window:x -s session:p --to work":         nil,
		}}
		if err := newTestBackend(f).ShowWindow("block:p1", "work", focus); err != nil {
			t.Fatal(err)
		}
		last := f.calls[len(f.calls)-1]
		want := []string{"--autostart=false", "window", "move", "window:x", "-s", "session:p", "--to", "work"}
		if focus {
			want = append(want, "--focus")
		}
		if !reflect.DeepEqual(last, want) {
			t.Errorf("focus=%v argv = %v, want %v", focus, last, want)
		}
	}
}

func TestShowWindowAlreadyThereOnlyFocuses(t *testing.T) {
	for _, focus := range []bool{true, false} {
		f := &fakeRex{answers: map[string][]byte{
			inspectW1:  inspectJSON("session:w", "window:x"),
			lsPoolWork: poolWorkSessions,
			"--autostart=false window focus -s work window:x": nil,
		}}
		if err := newTestBackend(f).ShowWindow("block:w1", "work", focus); err != nil {
			t.Fatal(err)
		}
		var moved, focused bool
		for _, c := range f.calls {
			if len(c) > 2 && c[1] == "window" && c[2] == "move" {
				moved = true
			}
			if len(c) > 2 && c[1] == "window" && c[2] == "focus" {
				focused = true
			}
		}
		if moved || focused != focus {
			t.Errorf("focus=%v moved=%v focused=%v", focus, moved, focused)
		}
	}
}

func TestFocusWindowArgs(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		inspectW1: inspectJSON("session:w", "window:x"),
		"--autostart=false window focus -s work window:x": nil,
	}}
	newTestBackend(f).FocusWindow("block:w1", "work")
	last := f.calls[len(f.calls)-1]
	want := []string{"--autostart=false", "window", "focus", "-s", "work", "window:x"}
	if !reflect.DeepEqual(last, want) {
		t.Errorf("argv = %v, want %v", last, want)
	}
}

func windowsJSON(blocks ...string) []byte {
	var bs []string
	for _, b := range blocks {
		bs = append(bs, `{"block_id":"`+b+`"}`)
	}
	return []byte(`{"windows":[{"window_id":"window:other","layers":[{"blocks":[{"block_id":"block:zzz"}]}]},{"window_id":"window:x","layers":[{"blocks":[` + strings.Join(bs, ",") + `]}]}]}`)
}

const lsWindowsW = "--autostart=false window ls -s session:w --json"

func TestSetTitleDeclinesWithTwoBlocks(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		inspectW1:  inspectJSON("session:w", "window:x"),
		lsWindowsW: windowsJSON("block:w1", "block:side"),
	}}
	applied, err := newTestBackend(f).SetTitle("block:w1", "t")
	if applied || err != nil {
		t.Fatalf("applied=%v err=%v, want false, nil", applied, err)
	}
	for _, c := range f.calls {
		if len(c) > 2 && c[2] == "rename" {
			t.Errorf("must not rename: %v", c)
		}
	}
}

func TestSetTitleRenamesSoleBlockWindow(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		inspectW1:  inspectJSON("session:w", "window:x"),
		lsWindowsW: windowsJSON("block:w1"),
		"--autostart=false window rename -s session:w window:x my title": nil,
	}}
	applied, err := newTestBackend(f).SetTitle("block:w1", "my title")
	if !applied || err != nil {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
}

func TestKillOtherPanesInWindow(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		inspectW1:                                inspectJSON("session:w", "window:x"),
		lsWindowsW:                               windowsJSON("block:w1", "block:s1", "block:s2"),
		"--autostart=false block close block:s1": nil,
		"--autostart=false block close block:s2": nil,
	}}
	newTestBackend(f).KillOtherPanesInWindow("block:w1")
	var closed []string
	for _, c := range f.calls {
		if len(c) > 2 && c[1] == "block" && c[2] == "close" {
			closed = append(closed, c[3])
		}
	}
	if !reflect.DeepEqual(closed, []string{"block:s1", "block:s2"}) {
		t.Errorf("closed = %v", closed)
	}
}

func TestSendKeysBatchesNamedKeysAndSendsLiteralAlone(t *testing.T) {
	f := &fakeRex{answers: map[string][]byte{
		"--autostart=false send-key -b block:w1 ctrl+c ctrl+d": nil,
		"--autostart=false send -b block:w1 -- ls -la":         nil,
		"--autostart=false send-key -b block:w1 enter":         nil,
	}}
	if err := newTestBackend(f).SendKeys("block:w1", []string{"C-c", "C-d", "ls -la", "Enter"}); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 3 {
		t.Fatalf("calls = %v", f.calls)
	}
	if f.calls[0][1] != "send-key" || f.calls[1][1] != "send" || f.calls[2][1] != "send-key" {
		t.Errorf("order = %v", f.calls)
	}
}

const (
	respawnOld     = "block:old"
	respawnNew     = "block:new"
	respawnSession = "session:p"
)

// respawnFake answers the rex calls RespawnPane makes and logs each call, plus
// beforeRespawn, into one ordered event list.
type respawnFake struct {
	events      []string
	calls       [][]string
	oldGone     bool   // the old block no longer inspects after beforeRespawn
	missing     bool   // the old block never inspects
	processJSON string // answer to `block call process`
	newBlockReq map[string]any
	moveReq     map[string]any
}

func (f *respawnFake) run(args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	joined := strings.Join(args[1:], " ")
	switch {
	case joined == "block inspect "+respawnOld+" --json":
		f.events = append(f.events, "inspect-old")
		if f.missing || (f.oldGone && contains(f.events, "before")) {
			return nil, errors.New("block not found")
		}
		return inspectJSON(respawnSession, "window:x"), nil
	case joined == "block call -b "+respawnOld+" process":
		f.events = append(f.events, "process-old")
		return []byte(f.processJSON), nil
	case len(args) == 5 && args[1] == "api" && args[2] == "call" && args[3] == "session.new_block":
		f.events = append(f.events, "new_block")
		if err := json.Unmarshal([]byte(args[4]), &f.newBlockReq); err != nil {
			return nil, err
		}
		return []byte(`{"block_id":"` + respawnNew + `","revision":3}`), nil
	case len(args) == 5 && args[1] == "api" && args[2] == "call" && args[3] == "session.move_block":
		f.events = append(f.events, "move_block")
		if err := json.Unmarshal([]byte(args[4]), &f.moveReq); err != nil {
			return nil, err
		}
		return []byte(`{"created_split_id":"split:a","revision":4}`), nil
	case joined == "block close "+respawnNew:
		f.events = append(f.events, "close-new")
		return nil, nil
	case joined == "block close "+respawnOld:
		f.events = append(f.events, "close-old")
		return nil, nil
	}
	return nil, errors.New("unexpected rex call: " + strings.Join(args, " "))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func respawnBackend(f *respawnFake) *Backend {
	b := NewBackend("pool", nopLogger{})
	b.run = f.run
	return b
}

func TestRespawnCreatesReplacementBeforeStopping(t *testing.T) {
	f := &respawnFake{oldGone: true, processJSON: `{"child":{"pid":4242}}`}
	newID, err := respawnBackend(f).RespawnPane(respawnOld, "echo hi", func() error {
		f.events = append(f.events, "before")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if newID != respawnNew {
		t.Errorf("new ID = %q, want %q", newID, respawnNew)
	}
	want := []string{"inspect-old", "process-old", "new_block", "move_block", "before", "inspect-old"}
	if !reflect.DeepEqual(f.events, want) {
		t.Errorf("events = %v, want %v", f.events, want)
	}
	for _, c := range f.calls {
		if c[0] != "--autostart=false" {
			t.Errorf("call without --autostart=false: %v", c)
		}
	}

	if f.newBlockReq["session_id"] != respawnSession || f.newBlockReq["flavor"] != "com.superlogical.terminal.shell" {
		t.Errorf("new_block request = %v", f.newBlockReq)
	}
	opts, _ := f.newBlockReq["options"].(map[string]any)
	if opts["shell"] != "none" || opts["login"] != false {
		t.Errorf("options shell=%v login=%v, want none and false", opts["shell"], opts["login"])
	}
	wantCmd := []any{"sh", "-c", "while kill -0 4242 2>/dev/null; do sleep 0.1; done; exec sh -c 'echo hi'"}
	if !reflect.DeepEqual(opts["command"], wantCmd) {
		t.Errorf("options.command = %#v, want %#v", opts["command"], wantCmd)
	}
	wantMove := map[string]any{"session_id": respawnSession, "block_id": respawnNew, "anchor_block_id": respawnOld}
	if !reflect.DeepEqual(f.moveReq, wantMove) {
		t.Errorf("move_block request = %v, want %v", f.moveReq, wantMove)
	}
}

func TestRespawnStopFailureClosesReplacement(t *testing.T) {
	f := &respawnFake{processJSON: `{"child":{"pid":4242}}`}
	stopErr := errors.New("failed to stop wrapper: boom")
	_, err := respawnBackend(f).RespawnPane(respawnOld, "echo hi", func() error {
		f.events = append(f.events, "before")
		return stopErr
	})
	if err != stopErr {
		t.Fatalf("err = %v, want the beforeRespawn error unwrapped", err)
	}
	want := []string{"inspect-old", "process-old", "new_block", "move_block", "before", "close-new"}
	if !reflect.DeepEqual(f.events, want) {
		t.Errorf("events = %v, want %v", f.events, want)
	}
}

func TestRespawnClosesOldBlockWhenStillPresent(t *testing.T) {
	f := &respawnFake{processJSON: `{"child":{"pid":4242}}`}
	if _, err := respawnBackend(f).RespawnPane(respawnOld, "echo hi", func() error {
		f.events = append(f.events, "before")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.events) == 0 || f.events[len(f.events)-1] != "close-old" {
		t.Errorf("events = %v, want close-old last", f.events)
	}
}

func TestRespawnMissingPaneFails(t *testing.T) {
	f := &respawnFake{missing: true}
	_, err := respawnBackend(f).RespawnPane(respawnOld, "echo hi", func() error {
		t.Error("beforeRespawn must not run for a missing pane")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("err = %v, want a 'no longer exists' error", err)
	}
	if contains(f.events, "new_block") {
		t.Errorf("no replacement may be created for a missing pane: %v", f.events)
	}
}

func TestRespawnWithoutChildPIDSkipsWait(t *testing.T) {
	f := &respawnFake{oldGone: true, processJSON: `{"last_exit":{"code":0},"child":null}`}
	if _, err := respawnBackend(f).RespawnPane(respawnOld, "echo hi", nil); err != nil {
		t.Fatal(err)
	}
	opts, _ := f.newBlockReq["options"].(map[string]any)
	wantCmd := []any{"sh", "-c", "exec sh -c 'echo hi'"}
	if !reflect.DeepEqual(opts["command"], wantCmd) {
		t.Errorf("options.command = %#v, want %#v", opts["command"], wantCmd)
	}
}

// The replacement script must run command exactly as `sh -c command` would,
// including quotes and export prefixes.
func TestRespawnScriptPreservesCommand(t *testing.T) {
	command := `export X='it'"'"'s'; printf '%s|%s' "$X" "a b"`
	want, err := exec.Command("sh", "-c", command).Output()
	if err != nil {
		t.Fatal(err)
	}
	got, err := exec.Command("sh", "-c", respawnScript(0, command)).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("script output = %q, want %q", got, want)
	}
}
