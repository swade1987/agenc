package claudeconfig

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// hookOutputLimit is the most characters Claude Code loads from a hook's stdout
// (https://code.claude.com/docs/en/hooks, "JSON output"). Anything longer is
// saved to a file and the session sees only the first 2,000 characters.
const hookOutputLimit = 10000

// TestPrimeContentFitsHookOutputLimit guards the whole briefing: over the limit,
// a mission silently starts without most of its operating context.
func TestPrimeContentFitsHookOutputLimit(t *testing.T) {
	if got := utf8.RuneCountInString(GetPrimeContent()); got > hookOutputLimit {
		t.Errorf("prime content is %d characters, over the %d Claude Code loads from a hook; shorten the preamble, postamble or generated command list", got, hookOutputLimit)
	}
}

func TestGetPrimeContent(t *testing.T) {
	t.Run("returns non-empty content", func(t *testing.T) {
		content := GetPrimeContent()
		if content == "" {
			t.Fatal("GetPrimeContent returned empty string")
		}
	})

	t.Run("does not contain YAML frontmatter", func(t *testing.T) {
		content := GetPrimeContent()
		if strings.HasPrefix(content, "---") {
			t.Error("content starts with YAML frontmatter delimiter")
		}
	})

	t.Run("contains expected operating context and CLI reference sections", func(t *testing.T) {
		content := GetPrimeContent()
		expectedPhrases := []string{
			// Operating-context preamble (prime_preamble.md)
			"AgenC Operating Context",
			"Mission Filesystem Semantics",
			"Self-Reload Requires `--async`",
			"Cross-Repo Writes Need a New Mission",
			"Briefing a Spawned Mission",
			// Regression guard: the corrected ephemerality framing must survive.
			// Older versions said "only pushed work survives" which was factually wrong
			// and misled agents into mandatory push-everything behavior.
			"does this need to leave the mission",
			// Regression guard: the per-surface config-pickup framing must survive.
			// Older versions made one blanket claim — edits "take effect on the
			// mission's next Claude spawn or reload" — which is wrong for skills,
			// settings and hooks, all of which Claude Code picks up live. Agents
			// built rules on top of the wrong claim and offered pointless reloads.
			"are watched on disk",
			// The honest "we did not establish this" marker, likewise.
			"**undetermined**",
			// The symlink caveat. ~/.claude/ is symlinked into a dotfiles repo on
			// the machine this ships to, so the bullet above over-promises without
			// it. Edits through the skills *directory* symlink were observed
			// arriving live; a symlink met inside a watched tree was not followed,
			// and the settings.json case is still open.
			"Symlinked config",
			// Auto-generated CLI command groups
			"agenc mission",
			"agenc repo",
			"agenc config",
			"agenc cron",
			"agenc server",
			// Where the usage and descriptions left out of the list are found
			"agenc <command> --help",
			// Repo Formats postamble (prime_postamble.md)
			"Repo Formats",
			// Operational CLI warning
			"Never use interactive commands",
		}
		for _, phrase := range expectedPhrases {
			if !strings.Contains(content, phrase) {
				t.Errorf("content missing expected phrase: %q", phrase)
			}
		}
	})
}
