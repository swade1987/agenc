package cmd

import (
	"fmt"
	"os"

	"github.com/mieubrisse/stacktrace"
	"github.com/spf13/cobra"

	"github.com/odyssey/agenc/internal/config"
	"github.com/odyssey/agenc/internal/server"
)

var serverStopCmd = &cobra.Command{
	Use:   stopCmdStr,
	Short: "Stop the AgenC server",
	RunE:  runServerStop,
}

func init() {
	serverCmd.AddCommand(serverStopCmd)
}

func runServerStop(cmd *cobra.Command, args []string) error {
	agencDirpath, err := config.GetAgencDirpath()
	if err != nil {
		return stacktrace.Propagate(err, "failed to get agenc directory path")
	}

	// Stopping must never create the directory or run first-run setup, which
	// would prompt. A server whose directory was deleted under it is still
	// swept, because StopServer copes with a missing PID file. If the directory
	// cannot be statted, fall back to the normal path.
	dirMissing := false
	if _, statErr := os.Stat(agencDirpath); os.IsNotExist(statErr) {
		dirMissing = true
	}

	if !dirMissing {
		// Use ensureConfigured directly — skip the version check since
		// we're about to stop the server anyway.
		agencDirpath, err = ensureConfigured()
		if err != nil {
			return err
		}
	}

	pidFilepath := config.GetServerPIDFilepath(agencDirpath)

	// Always run StopServer — it handles missing/stale PID files gracefully
	// and sweeps for orphaned server processes regardless.
	if err := server.StopServer(pidFilepath); err != nil {
		return err
	}

	if dirMissing {
		fmt.Printf("No AgenC directory at %s; nothing else to stop.\n", agencDirpath)
		return nil
	}

	fmt.Println("Server stopped.")
	return nil
}
