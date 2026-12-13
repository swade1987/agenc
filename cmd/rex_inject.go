package cmd

import (
	"github.com/mieubrisse/stacktrace"
	"github.com/spf13/cobra"

	"github.com/odyssey/agenc/internal/config"
	"github.com/odyssey/agenc/internal/rex"
)

var rexInjectCmd = &cobra.Command{
	Use:   injectCmdStr,
	Short: "Install AgenC keybindings into the Rex config",
	Long: `Install AgenC's keybindings and command palette into Rex.

Writes agenc.lua beside Rex's init.lua and adds one marked block to init.lua
that loads it with require("agenc"). init.lua is created only if it does not
exist; anything else in it is left exactly as it is. Rex's init.lua is
REX_CONFIG when set, otherwise $XDG_CONFIG_HOME/rex/init.lua, otherwise
~/.config/rex/init.lua.

The keys come from paletteTmuxKeybinding and each palette command's
tmuxKeybinding, translated to Rex key names. A key Rex cannot bind, or a
command that cannot run under Rex, is skipped and the reason printed.

After writing, inject runs "rex config check" on init.lua. If the check
reports an error, both files are put back as they were and Rex is not
reloaded. Otherwise inject reloads the Rex config and confirms through
"rex keymap" that the server picked up the bindings. Running inject again
changes nothing unless the keybindings changed.

inject refuses to overwrite an agenc.lua it did not write, and never writes
through a symlinked init.lua: if init.lua is a symlink, add the block it
prints to the file the link points to, then run inject again.

Under AGENC_TEST_ENV, inject refuses any init.lua outside the AgenC
directory and never reloads Rex.

agenc.lua pins the path of the agenc binary that ran inject and its PATH,
because the Rex server runs actions with a minimal PATH. Config commands
that change keybindings regenerate only the bindings and keep those pinned
values; run inject again to re-pin them, for example after moving agenc.
REX_CONFIG must be an absolute path.

Remove everything inject added with "agenc rex uninject".`,
	Args: cobra.NoArgs,
	RunE: runRexInject,
}

func init() {
	rexCmd.AddCommand(rexInjectCmd)
}

func runRexInject(cmd *cobra.Command, args []string) error {
	agencDirpath, initPath, err := rexInjectPaths()
	if err != nil {
		return err
	}
	return rex.Inject(cmd.OutOrStdout(), initPath, agencDirpath, rex.NewConfigTool())
}

// rexInjectPaths resolves the AgenC directory and the Rex init.lua.
func rexInjectPaths() (agencDirpath, initPath string, err error) {
	agencDirpath, err = config.GetAgencDirpath()
	if err != nil {
		return "", "", stacktrace.Propagate(err, "failed to resolve agenc directory")
	}
	initPath, err = rex.CurrentRexConfigFilepath()
	if err != nil {
		return "", "", err
	}
	return agencDirpath, initPath, nil
}
