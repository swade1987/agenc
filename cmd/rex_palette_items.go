package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"

	"github.com/mieubrisse/stacktrace"
	"github.com/spf13/cobra"

	"github.com/odyssey/agenc/internal/rex"
)

var rexPaletteItemsCmd = &cobra.Command{
	Use:    paletteItemsCmdStr,
	Short:  "Print the AgenC palette as JSON for Rex's native picker",
	Hidden: true,
	Long: `Prints the AgenC command palette as one JSON object for rex.ui.pick:
{"title": "...", "items": [{"id", "title", "subtitle", "detail"}]}.

Each item's id is a palette command name, which is what the generated
agenc.lua passes to "agenc rex dispatch". Commands that cannot run under Rex
are left out, and so are mission-scoped commands when --block is not a
mission's block. The title carries the unread-notification count.

This command is called by the agenc.lua that "agenc rex inject" writes; it is
not meant to be run by hand.`,
	Args: cobra.NoArgs,
	RunE: runRexPaletteItems,
}

var (
	rexPaletteItemsBlock   string
	rexPaletteItemsSession string
)

func init() {
	rexPaletteItemsCmd.Flags().StringVar(&rexPaletteItemsBlock, rexBlockFlagName, "", "the calling Rex block, used to find the calling mission")
	// The generated agenc.lua sends the same caller flags to both rex
	// subcommands; the palette has no use for the session.
	rexPaletteItemsCmd.Flags().StringVar(&rexPaletteItemsSession, rexSessionFlagName, "", "the calling Rex session (accepted, unused)")
	rexCmd.AddCommand(rexPaletteItemsCmd)
}

// rexPaletteItem is one row of rex.ui.pick. Field names follow the Rex docs
// (customize/custom-ui, "Asking for a Choice").
type rexPaletteItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type rexPaletteItems struct {
	Title string           `json:"title"`
	Items []rexPaletteItem `json:"items"`
}

func runRexPaletteItems(cmd *cobra.Command, args []string) error {
	missionUUID := ""
	if rexPaletteItemsBlock != "" {
		missionUUID = resolveMissionUUIDForPane(rexPaletteItemsBlock)
	}
	unread := 0
	if client, err := serverClient(); err == nil {
		// Best effort, as in the tmux palette header: the palette must still
		// open when the server is down.
		if count, err := client.CountUnreadNotifications(); err == nil {
			unread = count
		}
	}
	out, err := renderRexPaletteItems(missionUUID, unread)
	if err != nil {
		failRexAction(err)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		failRexAction(err)
	}
	return nil
}

// renderRexPaletteItems builds the palette-items JSON. Every string, including
// user-configured titles, goes through encoding/json, which escapes quotes,
// backslashes and every control byte (ESC included), so the output is valid
// JSON with no raw escape byte whatever a title holds.
func renderRexPaletteItems(callingMissionUUID string, unread int) ([]byte, error) {
	entries, err := buildPaletteEntries(callingMissionUUID)
	if err != nil {
		return nil, err
	}
	result := rexPaletteItems{Title: rexPaletteTitle(unread), Items: []rexPaletteItem{}}
	for _, entry := range entries {
		if rex.PlanFor(entry).Kind == rex.PlanUnsupported {
			continue
		}
		item := rexPaletteItem{ID: entry.Name, Title: entry.Title, Subtitle: entry.Description}
		if entry.TmuxKeybinding != "" {
			if key, err := rex.BindingKey(entry.TmuxKeybinding); err == nil {
				item.Detail = key
			}
		}
		result.Items = append(result.Items, item)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(result); err != nil {
		return nil, stacktrace.Propagate(err, "failed to encode the Rex palette items")
	}
	return buf.Bytes(), nil
}

// rexPaletteTitle is the picker's title. The tmux palette shows unread
// notifications in a coloured header; rex.ui.pick has no header, so the count
// moves into the title, as plain text.
func rexPaletteTitle(unread int) string {
	switch unread {
	case 0:
		return "AgenC"
	case 1:
		return "AgenC — 1 unread notification"
	default:
		return fmt.Sprintf("AgenC — %d unread notifications", unread)
	}
}
