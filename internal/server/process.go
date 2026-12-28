package server

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mieubrisse/stacktrace"
)

// ErrServerLocked is returned when another server process holds the lock.
var ErrServerLocked = errors.New("another server is already running")

const (
	stopPollTimeout  = 3 * time.Second
	stopPollTick     = 100 * time.Millisecond
	readyPollTimeout = 5 * time.Second
	readyPollTick    = 100 * time.Millisecond
)

// tryAcquireServerLock attempts to acquire an exclusive flock on the given lock
// file. Returns the open file handle (caller must defer Close) on success, or
// ErrServerLocked if another process holds the lock. Any other error indicates
// a filesystem problem.
func tryAcquireServerLock(lockFilepath string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(lockFilepath), 0755); err != nil {
		return nil, stacktrace.Propagate(err, "failed to create lock file directory")
	}

	f, err := os.OpenFile(lockFilepath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, stacktrace.Propagate(err, "failed to open lock file")
	}

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // G115: file descriptor fits in int
	if err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrServerLocked
		}
		return nil, stacktrace.Propagate(err, "failed to acquire lock")
	}

	return f, nil
}

// stackFrameLine matches the lines stacktrace adds to an error it prints.
var stackFrameLine = regexp.MustCompile(`(?m)^ --- at .*\n?`)

// StartServer re-executes the current binary as a background server process and
// waits until it answers on socketFilepath. The child's stdout/stderr are
// redirected to logFilepath, and its PID is written to pidFilepath unless that
// already names a live process. If another server of the same directory is already
// starting, the child exits and the wait is for that one. The error says why the
// server did not start.
func StartServer(logFilepath string, pidFilepath string, socketFilepath string) error {
	executableFilepath, err := os.Executable()
	if err != nil {
		return stacktrace.Propagate(err, "failed to determine executable path")
	}
	return startServerCommand(exec.Command(executableFilepath, "server", "run"), logFilepath, pidFilepath, socketFilepath)
}

func startServerCommand(cmd *exec.Cmd, logFilepath string, pidFilepath string, socketFilepath string) error {
	// In a new agenc directory nothing has created server/ yet.
	if err := os.MkdirAll(filepath.Dir(logFilepath), 0755); err != nil {
		return stacktrace.Propagate(err, "failed to create server directory")
	}

	logFile, err := os.OpenFile(logFilepath, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0644)
	if err != nil {
		return stacktrace.Propagate(err, "failed to open server log file")
	}
	defer logFile.Close()

	logInfo, err := logFile.Stat()
	if err != nil {
		return stacktrace.Propagate(err, "failed to stat server log file")
	}

	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}

	if err := cmd.Start(); err != nil {
		return stacktrace.Propagate(err, "failed to start server process")
	}

	// This lets StopServer find a child that does not hold the lock yet. The one
	// that takes the lock writes its own PID once it listens (see Server.Run), so leave alone a
	// file that may already be its.
	if !IsRunning(pidFilepath) {
		if err := os.WriteFile(pidFilepath, []byte(strconv.Itoa(cmd.Process.Pid)), 0644); err != nil {
			return stacktrace.Propagate(err, "failed to write PID file")
		}
	}

	// The server outlives this process; the wait only notices one that dies
	// while it is still starting.
	exitCh := make(chan error, 1)
	go func() { exitCh <- cmd.Wait() }()

	deadline := time.Now().Add(readyPollTimeout)
	for time.Now().Before(deadline) {
		if IsReady(socketFilepath) {
			return nil
		}
		select {
		case exitErr := <-exitCh:
			// Exit 0 means another server holds the lock, so keep waiting for that one.
			if exitErr != nil {
				output, _ := io.ReadAll(io.NewSectionReader(logFile, logInfo.Size(), math.MaxInt64-logInfo.Size()))
				// One error, not a wrapped one: Rex shows only the root cause.
				return stacktrace.NewError("server process exited while starting (%v; log: '%s'):\n%s", exitErr, logFilepath, strings.TrimSpace(stackFrameLine.ReplaceAllString(string(output), "")))
			}
		case <-time.After(readyPollTick):
		}
	}

	return stacktrace.NewError("server did not become ready within %s; see its log at '%s'", readyPollTimeout, logFilepath)
}

// ReadPID reads the server PID from the PID file. Returns 0 if the file
// does not exist or is empty.
func ReadPID(pidFilepath string) (int, error) {
	data, err := os.ReadFile(pidFilepath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, stacktrace.Propagate(err, "failed to read PID file")
	}

	pidStr := strings.TrimSpace(string(data))
	if pidStr == "" {
		return 0, nil
	}

	pid, err := strconv.Atoi(pidStr)
	if err != nil {
		return 0, stacktrace.Propagate(err, "invalid PID in file: '%s'", pidStr)
	}

	return pid, nil
}

// IsProcessRunning checks if a process with the given PID is running.
func IsProcessRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
}

// IsRunning checks if the server process is running.
func IsRunning(pidFilepath string) bool {
	pid, err := ReadPID(pidFilepath)
	if err != nil || pid == 0 {
		return false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
}

// StopServer sends SIGTERM to the server process from the PID file, then sweeps
// for any other server of the same AgenC directory — a process holding
// lockFilepath whose command line is a `server run` — and kills those too.
// Tolerant of missing or stale PID files: the sweep runs regardless.
func StopServer(pidFilepath string, lockFilepath string) error {
	killedPIDs := map[int]bool{os.Getpid(): true}

	pid, _ := ReadPID(pidFilepath)
	if pid > 0 && IsProcessRunning(pid) {
		killProcess(pid)
		killedPIDs[pid] = true
	}

	_ = os.Remove(pidFilepath)

	// Sweep for servers of THIS directory that the PID file does not name
	// (e.g. one from an older version, whose PID file a second start overwrote).
	// Scoping by the directory's lock file is critical: every server holds
	// its own directory's lock for its whole life, so the sweep can never
	// reach another directory's server, even one run from the same binary
	// (issue #73).
	orphans := findOrphanServerPIDs(lockFilepath, killedPIDs)
	for _, orphanPID := range orphans {
		killProcess(orphanPID)
	}

	return nil
}

// killProcess sends SIGTERM to a process and waits for it to exit, falling
// back to SIGKILL if it doesn't exit within the timeout.
func killProcess(pid int) {
	process, err := os.FindProcess(pid)
	if err != nil {
		return
	}

	_ = process.Signal(syscall.SIGTERM)

	deadline := time.Now().Add(stopPollTimeout)
	for time.Now().Before(deadline) {
		if !IsProcessRunning(pid) {
			return
		}
		time.Sleep(stopPollTick)
	}

	_ = process.Signal(syscall.SIGKILL)
}

// findOrphanServerPIDs finds the processes that have lockFilepath open (via
// `lsof -t`) and whose command line contains " server run", excluding the
// given set of PIDs. A server holds an exclusive flock on its directory's lock
// file for its whole life and nothing else opens that file, so this finds
// exactly this directory's servers and never another directory's, even when
// both run from the same binary (issue #73).
//
// Returns nil (not an error) if lockFilepath is empty, if lsof is unavailable
// or fails, or if nothing holds the file: no sweep is always safe, a wrong
// sweep is the bug.
func findOrphanServerPIDs(lockFilepath string, excludePIDs map[int]bool) []int {
	if lockFilepath == "" {
		return nil
	}
	output, err := exec.Command("lsof", "-t", "--", lockFilepath).Output() //nolint:gosec // G204: fixed program, path argument
	if err != nil {
		return nil // lsof exits 1 when no process has the file open
	}

	var result []int
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		pid, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || pid <= 0 || excludePIDs[pid] {
			continue
		}
		if !isServerRunProcess(pid) {
			continue
		}
		result = append(result, pid)
	}

	return result
}

// isServerRunProcess reports whether the process's command line contains
// " server run". Holding the lock file is not enough on its own: only a
// server process is a sweep target.
func isServerRunProcess(pid int) bool {
	output, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // G204: fixed program, numeric argument
	if err != nil {
		return false
	}
	return strings.Contains(string(output), " server run")
}

// IsListening reports whether a server accepts connections on the given unix
// socket, which it does before it is ready to answer them.
func IsListening(socketFilepath string) bool {
	return dialSocket(socketFilepath) == nil
}

// IsSocketForbidden reports whether this process may not connect to the given
// unix socket, as in a sandbox, and so cannot tell whether a server listens.
func IsSocketForbidden(socketFilepath string) bool {
	return errors.Is(dialSocket(socketFilepath), os.ErrPermission)
}

func dialSocket(socketFilepath string) error {
	conn, err := net.DialTimeout("unix", socketFilepath, 1*time.Second)
	if err != nil {
		return err
	}
	return conn.Close()
}

// IsReady reports whether a server answers its /health endpoint on the given
// unix socket.
func IsReady(socketFilepath string) bool {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return net.DialTimeout("unix", socketFilepath, 1*time.Second)
			},
			DisableKeepAlives: true,
		},
		Timeout: 2 * time.Second,
	}

	resp, err := client.Get("http://agenc/health")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
