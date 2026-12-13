package cmd

import (
	"bytes"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/odyssey/agenc/internal/config"
)

type rexPaletteHarness struct {
	runner     *fakeRexRunner
	dispatched [][3]string
	waited     int
	stderr     bytes.Buffer
	p          rexPalette
}

func newRexPaletteHarness(t *testing.T) *rexPaletteHarness {
	t.Helper()
	h := &rexPaletteHarness{runner: &fakeRexRunner{}}
	h.p = rexPalette{
		agencDirpath:   "",
		agencPath:      "/opt/agenc/bin/agenc",
		environ:        []string{"PATH=/caller/bin", "REX_BLOCK=block:layer"},
		runner:         h.runner,
		resolveMission: func(block string) string { return "" },
		unread:         func() int { return 0 },
		dispatch: func(name, block, session string) error {
			h.dispatched = append(h.dispatched, [3]string{name, block, session})
			return nil
		},
		waitForEnter: func() { h.waited++ },
		stderr:       &h.stderr,
	}
	return h
}

func TestRexPaletteEntriesMatchesPaletteItems(t *testing.T) {
	rexTestDirpath(t, "")
	for _, mission := range []string{"", rexTestMissionUUID} {
		out, err := renderRexPaletteItems(mission, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids := itemIDs(decodePaletteItems(t, out))
		entries, err := rexPaletteEntries(mission)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			names = append(names, e.Name)
		}
		if len(names) == 0 || !slices.Equal(ids, names) {
			t.Errorf("mission %q: items %v != entries %v", mission, ids, names)
		}
	}
}

func TestRexPaletteOpenLayerUsesCallerFlags(t *testing.T) {
	h := newRexPaletteHarness(t)
	if err := h.p.open("block:abc", "session:xyz"); err != nil {
		t.Fatal(err)
	}
	if len(h.runner.calls) != 1 || h.runner.calls[0] != "layer:block:abc" {
		t.Fatalf("calls = %v, want one layer over block:abc", h.runner.calls)
	}
	want := []string{"/opt/agenc/bin/agenc", "rex", "palette", "--block", "block:abc", "--session", "session:xyz", "--in-layer"}
	if !slices.Equal(h.runner.argvs[0], want) {
		t.Errorf("argv = %v, want %v", h.runner.argvs[0], want)
	}
	if h.runner.envs[0]["PATH"] != "/caller/bin" {
		t.Errorf("env PATH = %q, want the caller's", h.runner.envs[0]["PATH"])
	}
}

func TestRexPaletteOpenWithoutBlockNeedsTab(t *testing.T) {
	h := newRexPaletteHarness(t)
	err := h.p.open("", "session:xyz")
	if err == nil || err.Error() != errRexNeedsTab("palette").Error() {
		t.Errorf("err = %v, want %v", err, errRexNeedsTab("palette"))
	}
	if len(h.runner.calls) != 0 {
		t.Errorf("opened a layer without a block: %v", h.runner.calls)
	}
}

func TestRexPaletteInLayerDispatchesCallerBlock(t *testing.T) {
	rexTestDirpath(t, "")
	t.Setenv("REX_BLOCK", "block:layer")
	h := newRexPaletteHarness(t)
	h.p.pick = func(entries []config.ResolvedPaletteCommand, unread int) (string, error) {
		return "showNotifications", nil
	}
	if err := h.p.inLayer("block:abc", "session:xyz"); err != nil {
		t.Fatal(err)
	}
	want := [][3]string{{"showNotifications", "block:abc", "session:xyz"}}
	if len(h.dispatched) != 1 || h.dispatched[0] != want[0] {
		t.Errorf("dispatched = %v, want %v", h.dispatched, want)
	}
	if h.waited != 0 {
		t.Errorf("waited for Enter after a clean dispatch")
	}
}

func TestRexPaletteInLayerCancelIsSilent(t *testing.T) {
	rexTestDirpath(t, "")
	h := newRexPaletteHarness(t)
	h.p.pick = func(entries []config.ResolvedPaletteCommand, unread int) (string, error) {
		return "", errRexPaletteCancelled
	}
	if err := h.p.inLayer("block:abc", "session:xyz"); err != nil {
		t.Errorf("cancel returned %v", err)
	}
	if len(h.dispatched) != 0 || h.waited != 0 || h.stderr.Len() != 0 {
		t.Errorf("cancel was not silent: %v waited=%d stderr=%q", h.dispatched, h.waited, h.stderr.String())
	}
}

func TestRexPaletteInLayerShowsErrorsAndWaits(t *testing.T) {
	rexTestDirpath(t, "")
	wantMsg := map[string]string{"fzf missing": "fzf is not on the PATH", "dispatch fails": "split refused"}
	for name, setup := range map[string]func(h *rexPaletteHarness){
		"fzf missing": func(h *rexPaletteHarness) {
			h.p.pick = func([]config.ResolvedPaletteCommand, int) (string, error) {
				return "", errors.New("fzf is not on the PATH")
			}
		},
		"dispatch fails": func(h *rexPaletteHarness) {
			h.p.pick = func([]config.ResolvedPaletteCommand, int) (string, error) { return "x", nil }
			h.p.dispatch = func(string, string, string) error { return errors.New("split refused") }
		},
	} {
		h := newRexPaletteHarness(t)
		setup(h)
		if err := h.p.inLayer("block:abc", "session:xyz"); err == nil {
			t.Errorf("%s: want an error so the layer exits 1", name)
		}
		if h.waited != 1 {
			t.Errorf("%s: waited %d times, want 1", name, h.waited)
		}
		lines := strings.Split(strings.TrimSuffix(h.stderr.String(), "\n"), "\n")
		if len(lines) != 2 || lines[0] != wantMsg[name] || lines[1] != "Press Enter to close." {
			t.Errorf("%s: stderr = %q, want %q then the Enter prompt", name, h.stderr.String(), wantMsg[name])
		}
		if strings.Contains(h.stderr.String(), ".go:") || strings.Contains(h.stderr.String(), "goroutine") {
			t.Errorf("%s: stderr has stack-frame text: %q", name, h.stderr.String())
		}
	}
}

func TestRexPaletteLineShowsRexKeys(t *testing.T) {
	cases := []struct {
		binding, want string
	}{
		{"-n C-p", "(ctrl+p)"},
		{"-T agenc x", ""},
		{"x", ""},
	}
	for _, c := range cases {
		entry := config.ResolvedPaletteCommand{Name: "n", Title: "Side Shell", Description: "d", TmuxKeybinding: c.binding}
		line := formatRexPaletteEntryLineForPicker(entry)
		plain := plainRexDisplayTitle(entry)
		if strings.Contains(line, "prefix") || strings.Contains(plain, "prefix") || strings.Contains(line, "C-p") {
			t.Errorf("%q: tmux notation leaked: %q / %q", c.binding, line, plain)
		}
		if c.want != "" && (!strings.Contains(line, c.want) || !strings.HasSuffix(plain, c.want)) {
			t.Errorf("%q: line %q / plain %q lack %q", c.binding, line, plain, c.want)
		}
		if c.want == "" && plain != "Side Shell" {
			t.Errorf("%q: plain title = %q, want bare title", c.binding, plain)
		}
		// fzf strips ANSI, so the selected text must start with the plain title.
		if !strings.HasPrefix(stripAnsiForTest(line), plain) {
			t.Errorf("%q: plain title %q is not a prefix of the stripped line %q", c.binding, plain, stripAnsiForTest(line))
		}
	}
}

func stripAnsiForTest(s string) string {
	return regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(s, "")
}
