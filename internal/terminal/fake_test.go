package terminal

import (
	"errors"
	"reflect"
	"testing"
)

var _ Backend = (*Fake)(nil)

func TestFakeShowHideRoundTrip(t *testing.T) {
	f := NewFake()
	id, err := f.CreatePoolWindow("abc", "cmd")
	if err != nil {
		t.Fatalf("CreatePoolWindow: %v", err)
	}
	if err := f.ShowWindow(id, "agenc", true); err != nil {
		t.Fatalf("ShowWindow: %v", err)
	}
	got, err := f.LinkedSessions()
	if err != nil {
		t.Fatalf("LinkedSessions: %v", err)
	}
	if want := []string{"agenc"}; !reflect.DeepEqual(got[id], want) {
		t.Fatalf("LinkedSessions()[%q] = %v, want %v", id, got[id], want)
	}
	if !f.PaneInSession(id, "agenc") {
		t.Errorf("PaneInSession(%q, agenc) = false, want true", id)
	}

	if err := f.HideWindow(id, "agenc"); err != nil {
		t.Fatalf("HideWindow: %v", err)
	}
	got, _ = f.LinkedSessions()
	if _, ok := got[id]; ok {
		t.Fatalf("LinkedSessions still has %q after HideWindow: %v", id, got)
	}
	if f.PaneInSession(id, "agenc") {
		t.Errorf("PaneInSession after HideWindow = true, want false")
	}
}

func TestFakeLinkedSessionsExcludesPool(t *testing.T) {
	f := NewFake()
	id, _ := f.CreatePoolWindow("abc", "cmd")
	got, _ := f.LinkedSessions()
	if _, ok := got[id]; ok {
		t.Fatalf("pool-only pane %q present in LinkedSessions: %v", id, got)
	}
	panes, _ := f.ListPoolPanes()
	if len(panes) != 1 || panes[0].PaneID != id {
		t.Fatalf("ListPoolPanes = %v, want one pane %q", panes, id)
	}
}

func TestFakeDestroyWindowRemovesPaneEverywhere(t *testing.T) {
	f := NewFake()
	id, _ := f.CreatePoolWindow("abc", "cmd")
	_ = f.ShowWindow(id, "agenc", false)
	if err := f.DestroyWindow(id); err != nil {
		t.Fatalf("DestroyWindow: %v", err)
	}
	if panes, _ := f.ListPoolPanes(); len(panes) != 0 {
		t.Errorf("ListPoolPanes after destroy = %v, want empty", panes)
	}
	if got, _ := f.LinkedSessions(); len(got) != 0 {
		t.Errorf("LinkedSessions after destroy = %v, want empty", got)
	}
}

func TestFakeRespawnPane(t *testing.T) {
	f := NewFake()
	id, _ := f.CreatePoolWindow("abc", "cmd")

	// Empty RespawnNewID returns the input pane ID; the hook runs first.
	hooked := false
	got, err := f.RespawnPane(id, "new", func() error { hooked = true; return nil })
	if err != nil || got != id || !hooked {
		t.Fatalf("RespawnPane = (%q, %v) hooked=%v, want (%q, nil) hooked", got, err, hooked, id)
	}

	f.RespawnNewID = "99"
	if got, _ := f.RespawnPane(id, "new", nil); got != "99" {
		t.Errorf("RespawnPane with RespawnNewID = %q, want 99", got)
	}

	// A failing hook aborts before respawning.
	boom := errors.New("boom")
	if _, err := f.RespawnPane(id, "new", func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("RespawnPane hook error = %v, want boom", err)
	}
	if f.Respawned[id] != 2 {
		t.Errorf("Respawned[%q] = %d, want 2 (failed hook must not respawn)", id, f.Respawned[id])
	}
}

func TestFakeErrInjectionAndCalls(t *testing.T) {
	f := NewFake()
	boom := errors.New("boom")
	f.Err = map[string]error{"EnsurePool": boom}
	if err := f.EnsurePool(); !errors.Is(err, boom) {
		t.Fatalf("EnsurePool = %v, want boom", err)
	}
	if want := []string{"EnsurePool"}; !reflect.DeepEqual(f.Calls, want) {
		t.Errorf("Calls = %v, want %v", f.Calls, want)
	}
}

func TestFakeSetTitle(t *testing.T) {
	f := NewFake()
	id, _ := f.CreatePoolWindow("abc", "cmd")
	applied, err := f.SetTitle(id, "t")
	if err != nil || !applied {
		t.Fatalf("SetTitle = (%v, %v), want (true, nil)", applied, err)
	}
	if f.Titles[id] != "t" {
		t.Errorf("Titles[%q] = %q, want t", id, f.Titles[id])
	}
	f.NotSolePane[id] = true
	if applied, _ := f.SetTitle(id, "u"); applied || f.Titles[id] != "t" {
		t.Errorf("SetTitle on a non-sole pane applied=%v title=%q, want false and unchanged", applied, f.Titles[id])
	}
}
