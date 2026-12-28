package server

import (
	"bufio"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mieubrisse/stacktrace"

	"github.com/odyssey/agenc/internal/config"
)

func TestTryAcquireServerLock_FirstCallerSucceeds(t *testing.T) {
	lockFilepath := filepath.Join(t.TempDir(), "server.lock")

	lockFile, err := tryAcquireServerLock(lockFilepath)
	if err != nil {
		t.Fatalf("expected lock to succeed, got error: %v", err)
	}
	defer lockFile.Close()

	if lockFile == nil {
		t.Fatal("expected non-nil file handle")
	}
}

func TestTryAcquireServerLock_SecondCallerFails(t *testing.T) {
	lockFilepath := filepath.Join(t.TempDir(), "server.lock")

	lockFile1, err := tryAcquireServerLock(lockFilepath)
	if err != nil {
		t.Fatalf("first lock should succeed: %v", err)
	}
	defer lockFile1.Close()

	lockFile2, err := tryAcquireServerLock(lockFilepath)
	if err != ErrServerLocked {
		t.Fatalf("expected ErrServerLocked, got: %v", err)
	}
	if lockFile2 != nil {
		lockFile2.Close()
		t.Fatal("expected nil file handle when lock is held")
	}
}

func TestTryAcquireServerLock_ReleasedLockCanBeReacquired(t *testing.T) {
	lockFilepath := filepath.Join(t.TempDir(), "server.lock")

	lockFile1, err := tryAcquireServerLock(lockFilepath)
	if err != nil {
		t.Fatalf("first lock should succeed: %v", err)
	}
	lockFile1.Close()

	lockFile2, err := tryAcquireServerLock(lockFilepath)
	if err != nil {
		t.Fatalf("second lock should succeed after release: %v", err)
	}
	defer lockFile2.Close()
}

func TestTryAcquireServerLock_CreatesParentDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "dir")
	lockFilepath := filepath.Join(dir, "server.lock")

	lockFile, err := tryAcquireServerLock(lockFilepath)
	if err != nil {
		t.Fatalf("expected lock to succeed, got error: %v", err)
	}
	defer lockFile.Close()

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Fatal("expected parent directory to be created")
	}
}

func TestFindOrphanServerPIDs_EmptyPathReturnsNothing(t *testing.T) {
	// Defensive: with no lock file to scope by, the sweep must not run at all.
	// An unscoped sweep is the cross-directory kill bug (issue #73).
	pids := findOrphanServerPIDs("", map[int]bool{})
	if len(pids) != 0 {
		t.Fatalf("expected no PIDs when lockFilepath is empty, got %v", pids)
	}
}

func TestFindOrphanServerPIDs_NoMatchForMissingLockFile(t *testing.T) {
	// A lock file no process has open (here: one that does not exist) must
	// yield no PIDs.
	missing := filepath.Join(t.TempDir(), "server", "server.lock")
	pids := findOrphanServerPIDs(missing, map[int]bool{})
	if len(pids) != 0 {
		t.Fatalf("expected no PIDs for a lock file nobody holds, got %v", pids)
	}
}

// lockHolderEnvVar names the lock file a re-executed test binary should hold.
// Deliberately not an AGENC_* name, so sanitised environments keep it.
const lockHolderEnvVar = "SERVER_PROCESS_TEST_LOCK_HOLDER_FILE"

// TestHelperLockHolder is not a test. When re-executed by startLockHolder it
// flocks the file named by lockHolderEnvVar, prints "ready", and blocks until
// it is killed, standing in for a server holding its directory's lock.
func TestHelperLockHolder(t *testing.T) {
	lockFilepath := os.Getenv(lockHolderEnvVar)
	if lockFilepath == "" {
		return
	}
	f, err := tryAcquireServerLock(lockFilepath)
	if err != nil {
		_, _ = os.Stdout.WriteString("lock failed: " + err.Error() + "\n")
		os.Exit(1)
	}
	defer f.Close()
	_, _ = os.Stdout.WriteString("ready\n")
	select {}
}

// startLockHolder starts a process holding an flock on lockFilepath. With
// asServer, its command line ends in "server run", like a real server's.
func startLockHolder(t *testing.T, lockFilepath string, asServer bool) int {
	t.Helper()
	args := []string{"-test.run=^TestHelperLockHolder$"}
	if asServer {
		args = append(args, "--", "server", "run")
	}
	cmd := exec.Command(os.Args[0], args...) //nolint:gosec // G204: re-executing the test binary
	cmd.Env = append(os.Environ(), lockHolderEnvVar+"="+lockFilepath)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lock holder: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("lock holder did not become ready: line=%q err=%v", line, err)
	}
	return cmd.Process.Pid
}

func requireLsof(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not available")
	}
}

func TestFindOrphanServerPIDs_OnlyHoldersOfThisLock(t *testing.T) {
	requireLsof(t)
	lockA := filepath.Join(t.TempDir(), "server", "server.lock")
	lockB := filepath.Join(t.TempDir(), "server", "server.lock")

	serverA := startLockHolder(t, lockA, true)
	serverB := startLockHolder(t, lockB, true)

	pids := findOrphanServerPIDs(lockA, nil)
	if !slices.Equal(pids, []int{serverA}) {
		t.Fatalf("expected only directory A's server %d, got %v (directory B's server is %d)", serverA, pids, serverB)
	}

	if got := findOrphanServerPIDs(lockA, map[int]bool{serverA: true}); len(got) != 0 {
		t.Fatalf("expected excluded PID to be skipped, got %v", got)
	}
}

func TestFindOrphanServerPIDs_IgnoresLockHolderThatIsNotAServer(t *testing.T) {
	requireLsof(t)
	lockA := filepath.Join(t.TempDir(), "server", "server.lock")
	holder := startLockHolder(t, lockA, false)

	if pids := findOrphanServerPIDs(lockA, nil); len(pids) != 0 {
		t.Fatalf("expected no PIDs for holder %d whose command line lacks ' server run', got %v", holder, pids)
	}
}

func TestStopServer_SweepsOnlyThisDirectoryEvenWithDeadPIDFile(t *testing.T) {
	requireLsof(t)
	dirA := t.TempDir()
	lockA := filepath.Join(dirA, "server", "server.lock")
	lockB := filepath.Join(t.TempDir(), "server", "server.lock")

	serverA := startLockHolder(t, lockA, true)
	serverB := startLockHolder(t, lockB, true)

	// The PID file names a process that has already exited, so only the sweep
	// can find directory A's server.
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatalf("run true: %v", err)
	}
	deadPID := dead.Process.Pid
	pidFilepath := filepath.Join(dirA, "server", "server.pid")
	if err := os.WriteFile(pidFilepath, []byte(strconv.Itoa(deadPID)), 0644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}

	if err := StopServer(pidFilepath, lockA); err != nil {
		t.Fatalf("StopServer: %v", err)
	}

	if processAlive(serverA) {
		t.Fatalf("directory A's server %d survived StopServer", serverA)
	}
	if !processAlive(serverB) {
		t.Fatalf("directory B's server %d was killed by a stop aimed at directory A", serverB)
	}
}

// processAlive reports whether pid is running and not a zombie. The helpers are
// our children, so a killed one lingers as a zombie until t.Cleanup reaps it.
func processAlive(pid int) bool {
	var ws syscall.WaitStatus
	reaped, err := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil)
	if err == nil && reaped == pid {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	return len(out) > 0 && out[0] != 'Z'
}

// startCommandForTest runs startServerCommand on a shell script standing in for
// the server, in a directory where server/ does not exist yet.
func startCommandForTest(t *testing.T, script string) (string, error) {
	t.Helper()
	serverDirpath := filepath.Join(t.TempDir(), "agenc", "server")
	pidFilepath := filepath.Join(serverDirpath, "server.pid")
	err := startServerCommand(
		exec.Command("/bin/sh", "-c", script), //nolint:gosec // G204: fixed test scripts
		filepath.Join(serverDirpath, "server.log"),
		pidFilepath,
		filepath.Join(serverDirpath, "server.sock"),
	)
	return pidFilepath, err
}

func TestStartServerCommand_ExitedServerReportsItsOutput(t *testing.T) {
	start := time.Now()
	pidFilepath, err := startCommandForTest(t, "echo config is broken >&2; echo ' --- at x.go:1 (f) ---'; exit 3")
	if err == nil {
		t.Fatal("expected an error when the server process exits")
	}
	// The root cause is all that Rex shows a person, without stack frames.
	shown := stacktrace.RootCause(err).Error()
	for _, want := range []string{"config is broken", "exit status 3"} {
		if !strings.Contains(shown, want) {
			t.Errorf("root cause %q does not contain %q", shown, want)
		}
	}
	if strings.Contains(shown, " --- at ") {
		t.Errorf("root cause %q carries stack frames", shown)
	}
	if elapsed := time.Since(start); elapsed >= readyPollTimeout {
		t.Errorf("took %s: should return when the process exits, not wait out the ready timeout", elapsed)
	}
	if pid, _ := ReadPID(pidFilepath); pid == 0 {
		t.Error("expected the PID file to be written into a directory that did not exist")
	}
}

func TestStartServerCommand_ReportsOnlyThisStartsOutput(t *testing.T) {
	serverDirpath := t.TempDir()
	logFilepath := filepath.Join(serverDirpath, "server.log")
	if err := os.WriteFile(logFilepath, []byte("an older failure\n"), 0600); err != nil {
		t.Fatal(err)
	}
	err := startServerCommand(exec.Command("/bin/sh", "-c", "echo new failure; exit 1"), logFilepath,
		filepath.Join(serverDirpath, "server.pid"), filepath.Join(serverDirpath, "server.sock"))
	if err == nil || !strings.Contains(err.Error(), "new failure") || strings.Contains(err.Error(), "an older failure") {
		t.Errorf("want only this start's output in the error, got: %v", err)
	}
}

func TestStartServerCommand_UnreadyServerNamesTheLog(t *testing.T) {
	// Exit 0 is what a server says when another one holds the lock, so it is
	// not a failure on its own: the wait goes on until the timeout.
	_, err := startCommandForTest(t, "exit 0")
	if err == nil || !strings.Contains(err.Error(), "server.log") {
		t.Errorf("want a timeout naming the log file, got: %v", err)
	}
}

func TestStartServerCommand_KeepsALiveServersPID(t *testing.T) {
	serverDirpath := t.TempDir()
	pidFilepath := filepath.Join(serverDirpath, "server.pid")
	if err := os.WriteFile(pidFilepath, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	_ = startServerCommand(exec.Command("/bin/sh", "-c", "exit 1"), filepath.Join(serverDirpath, "server.log"),
		pidFilepath, filepath.Join(serverDirpath, "server.sock"))
	if pid, _ := ReadPID(pidFilepath); pid != os.Getpid() {
		t.Errorf("PID file names %d, want the live process %d", pid, os.Getpid())
	}
}

func TestServerRun_LosingTheLockLeavesThePIDFileAlone(t *testing.T) {
	agencDirpath := t.TempDir()
	lock, err := tryAcquireServerLock(config.GetServerLockFilepath(agencDirpath))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	pidFilepath := config.GetServerPIDFilepath(agencDirpath)
	if err := os.WriteFile(pidFilepath, []byte("4242"), 0600); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(agencDirpath, config.GetServerSocketFilepath(agencDirpath), log.New(io.Discard, "", 0))
	if err := srv.Run(t.Context()); !errors.Is(err, ErrServerLocked) {
		t.Fatalf("want ErrServerLocked, got: %v", err)
	}
	if pid, _ := ReadPID(pidFilepath); pid != 4242 {
		t.Errorf("PID file names %d, want the lock holder's 4242", pid)
	}
}

func TestIsListening_TellsASlowServerFromNone(t *testing.T) {
	// /tmp keeps the path under macOS's 104-byte socket limit.
	dirpath, err := os.MkdirTemp("/tmp", "agenc-listen")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dirpath) })
	socketFilepath := filepath.Join(dirpath, "s.sock")
	if IsListening(socketFilepath) {
		t.Error("reported a server where there is no socket")
	}
	listener, err := net.Listen("unix", socketFilepath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if !IsListening(socketFilepath) {
		t.Error("missed a server that accepts connections")
	}
	if IsReady(socketFilepath) {
		t.Error("called a server that never answers ready")
	}
	if IsSocketForbidden(socketFilepath) {
		t.Error("called an open socket forbidden")
	}
	if err := os.Chmod(socketFilepath, 0); err != nil {
		t.Fatal(err)
	}
	if IsListening(socketFilepath) || !IsSocketForbidden(socketFilepath) {
		t.Error("missed that the socket may not be connected to")
	}
}
