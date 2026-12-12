package wrapper

import "testing"

// TestWrapperPaneIDPrefersTmuxThenRexBlock checks the pane ID the wrapper
// reports in its heartbeat: tmux's pane with its "%" stripped, else the Rex
// block exactly as $REX_BLOCK holds it, else empty (headless).
func TestWrapperPaneIDPrefersTmuxThenRexBlock(t *testing.T) {
	tests := []struct {
		name     string
		tmuxPane string
		rexBlock string
		want     string
	}{
		{name: "neither set", want: ""},
		{name: "tmux only", tmuxPane: "%42", want: "42"},
		{name: "rex only", rexBlock: "block:6f1c-uuid", want: "block:6f1c-uuid"},
		{name: "both set prefers tmux", tmuxPane: "%7", rexBlock: "block:abc", want: "7"},
		{name: "tmux without percent", tmuxPane: "9", want: "9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TMUX_PANE", tt.tmuxPane)
			t.Setenv("REX_BLOCK", tt.rexBlock)
			if got := paneIDFromEnv(); got != tt.want {
				t.Errorf("paneIDFromEnv() = %q, want %q", got, tt.want)
			}
		})
	}
}
