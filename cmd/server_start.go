package cmd

import (
	"fmt"

	"github.com/mieubrisse/stacktrace"
	"github.com/spf13/cobra"

	"github.com/odyssey/agenc/internal/config"
	"github.com/odyssey/agenc/internal/server"
)

var serverStartCmd = &cobra.Command{
	Use:   startCmdStr,
	Short: "Start the AgenC server",
	RunE:  runServerStart,
}

func init() {
	serverCmd.AddCommand(serverStartCmd)
}

func runServerStart(cmd *cobra.Command, args []string) error {
	agencDirpath, err := ensureConfigured()
	if err != nil {
		return err
	}
	return forkServer(agencDirpath)
}

func forkServer(agencDirpath string) error {
	pidFilepath := config.GetServerPIDFilepath(agencDirpath)
	logFilepath := config.GetServerLogFilepath(agencDirpath)

	if server.IsRunning(pidFilepath) {
		pid, _ := server.ReadPID(pidFilepath)
		fmt.Printf("Server is already running (PID %d).\n", pid)
		return nil
	}

	socketFilepath := config.GetServerSocketFilepath(agencDirpath)
	if err := server.StartServer(logFilepath, pidFilepath, socketFilepath); err != nil {
		return stacktrace.Propagate(err, "failed to start the AgenC server")
	}

	newPID, _ := server.ReadPID(pidFilepath)
	fmt.Printf("Server started (PID %d).\n", newPID)

	return nil
}

// ensureServerRunning starts the server if it is not already running, waits for
// it to be ready to accept connections, and says why if it cannot. Resolves the
// agenc directory path internally via config.GetAgencDirpath().
func ensureServerRunning() error {
	agencDirpath, err := config.GetAgencDirpath()
	if err != nil {
		return stacktrace.Propagate(err, "failed to get agenc directory path")
	}
	cleanupDaemonDir(agencDirpath)
	pidFilepath := config.GetServerPIDFilepath(agencDirpath)
	socketFilepath := config.GetServerSocketFilepath(agencDirpath)
	// A sandbox can hide a running server's PID and forbid writing its files,
	// yet allow its socket, so a server that answers is enough.
	if server.IsRunning(pidFilepath) || server.IsReady(socketFilepath) {
		return nil
	}
	logFilepath := config.GetServerLogFilepath(agencDirpath)
	if err := server.StartServer(logFilepath, pidFilepath, socketFilepath); err != nil {
		// A server that is listening but slow to answer (a loaded machine, just
		// after boot) has not failed: the caller's request waits for it.
		if server.IsListening(socketFilepath) {
			return nil
		}
		return stacktrace.Propagate(err, "failed to start the AgenC server")
	}
	return nil
}
