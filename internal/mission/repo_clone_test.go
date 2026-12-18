package mission

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/odyssey/agenc/internal/config"
)

const testCloneRepoName = "github.com/owner/repo"

// makeSourceRepo creates a git repo with one commit and returns a file:// URL
// that git can clone from.
func makeSourceRepo(t *testing.T) string {
	t.Helper()
	srcDirpath := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = srcDirpath
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s: %v", args, output, err)
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@test.com")
	runGit("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(srcDirpath, "file.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "file.txt")
	runGit("-c", "commit.gpgsign=false", "commit", "-m", "initial commit")
	return "file://" + srcDirpath
}

// installFakeGit puts a `git` shell script with the given body first on PATH
// for the rest of the test. Only the tests that call it see the fake.
func installFakeGit(t *testing.T, body string) {
	t.Helper()
	binDirpath := t.TempDir()
	script := "#!/bin/sh\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(binDirpath, "git"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDirpath+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// cloneTempEntries lists the entries in dirpath that look like a temporary
// clone directory.
func cloneTempEntries(t *testing.T, dirpath string) []string {
	t.Helper()
	entries, err := os.ReadDir(dirpath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".clone-") {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestEnsureRepoClone_ClonesAtomically(t *testing.T) {
	cloneURL := makeSourceRepo(t)
	agencDirpath := t.TempDir()
	finalDirpath := config.GetRepoDirpath(agencDirpath, testCloneRepoName)

	got, err := EnsureRepoClone(context.Background(), agencDirpath, testCloneRepoName, cloneURL)
	if err != nil {
		t.Fatalf("EnsureRepoClone: %v", err)
	}
	if got != finalDirpath {
		t.Errorf("path = %q, want %q", got, finalDirpath)
	}
	if _, err := os.Stat(filepath.Join(finalDirpath, ".git")); err != nil {
		t.Errorf("final path has no .git: %v", err)
	}
	if _, err := os.Stat(filepath.Join(finalDirpath, "file.txt")); err != nil {
		t.Errorf("final path has no checked-out file: %v", err)
	}
	if leftover := cloneTempEntries(t, filepath.Dir(finalDirpath)); len(leftover) != 0 {
		t.Errorf("temporary clone entries left behind: %v", leftover)
	}
}

func TestEnsureRepoClone_ExistingPathIsKept(t *testing.T) {
	agencDirpath := t.TempDir()
	finalDirpath := config.GetRepoDirpath(agencDirpath, testCloneRepoName)
	if err := os.MkdirAll(finalDirpath, 0755); err != nil {
		t.Fatal(err)
	}
	keepFilepath := filepath.Join(finalDirpath, "keep.txt")
	if err := os.WriteFile(keepFilepath, []byte("mine"), 0644); err != nil {
		t.Fatal(err)
	}
	markerFilepath := filepath.Join(t.TempDir(), "git-ran")
	t.Setenv("FAKE_GIT_MARKER", markerFilepath)
	installFakeGit(t, `touch "$FAKE_GIT_MARKER"; exit 1`)

	got, err := EnsureRepoClone(context.Background(), agencDirpath, testCloneRepoName, "file:///nonexistent")
	if err != nil {
		t.Fatalf("EnsureRepoClone: %v", err)
	}
	if got != finalDirpath {
		t.Errorf("path = %q, want %q", got, finalDirpath)
	}
	if data, err := os.ReadFile(keepFilepath); err != nil || string(data) != "mine" {
		t.Errorf("existing content changed: %q, %v", data, err)
	}
	if _, err := os.Stat(markerFilepath); err == nil {
		t.Error("git was run for a path that already exists")
	}
}

// A clone whose context is cancelled must stop promptly, kill git's own
// children too (a grandchild holding git's stdout would otherwise keep a
// reader waiting), and leave nothing at the final path or in a temporary
// directory.
func TestEnsureRepoClone_CancelLeavesNothing(t *testing.T) {
	agencDirpath := t.TempDir()
	finalDirpath := config.GetRepoDirpath(agencDirpath, testCloneRepoName)
	pidFilepath := filepath.Join(t.TempDir(), "grandchild.pid")
	t.Setenv("FAKE_GIT_PIDFILE", pidFilepath)
	installFakeGit(t, `sleep 60 &
echo $! > "$FAKE_GIT_PIDFILE"
sleep 60`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(200*time.Millisecond, cancel)

	start := time.Now()
	_, err := EnsureRepoClone(ctx, agencDirpath, testCloneRepoName, "file:///nonexistent")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("EnsureRepoClone succeeded after cancel")
	}
	if elapsed > 3*time.Second {
		t.Errorf("took %v after cancel, want under 3s", elapsed)
	}
	if _, statErr := os.Stat(finalDirpath); !os.IsNotExist(statErr) {
		t.Errorf("final path exists after cancel: %v", statErr)
	}
	if leftover := cloneTempEntries(t, filepath.Dir(finalDirpath)); len(leftover) != 0 {
		t.Errorf("temporary clone entries left behind: %v", leftover)
	}

	pidBytes, err := os.ReadFile(pidFilepath)
	if err != nil {
		t.Fatalf("fake git never recorded its background child: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatalf("bad pid %q: %v", pidBytes, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("git's background child %d is still alive after cancel", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// When a concurrent clone puts the final path in place first, this clone
// gives way: it removes its own copy and returns the winner's path.
func TestEnsureRepoClone_LosesRaceCleanly(t *testing.T) {
	agencDirpath := t.TempDir()
	finalDirpath := config.GetRepoDirpath(agencDirpath, testCloneRepoName)
	t.Setenv("FAKE_GIT_FINAL", finalDirpath)
	installFakeGit(t, `for target; do :; done
mkdir -p "$FAKE_GIT_FINAL/.git" && touch "$FAKE_GIT_FINAL/winner"
mkdir -p "$target/.git" && touch "$target/loser"`)

	got, err := EnsureRepoClone(context.Background(), agencDirpath, testCloneRepoName, "file:///nonexistent")
	if err != nil {
		t.Fatalf("EnsureRepoClone: %v", err)
	}
	if got != finalDirpath {
		t.Errorf("path = %q, want %q", got, finalDirpath)
	}
	if _, err := os.Stat(filepath.Join(finalDirpath, "winner")); err != nil {
		t.Errorf("the winner's clone is not at the final path: %v", err)
	}
	if _, err := os.Stat(filepath.Join(finalDirpath, "loser")); err == nil {
		t.Error("the losing clone replaced the winner's")
	}
	if leftover := cloneTempEntries(t, filepath.Dir(finalDirpath)); len(leftover) != 0 {
		t.Errorf("temporary clone entries left behind: %v", leftover)
	}
}

// A clone that fails for a real reason reports the error and removes its
// temporary directory.
func TestEnsureRepoClone_FailureLeavesNothing(t *testing.T) {
	agencDirpath := t.TempDir()
	finalDirpath := config.GetRepoDirpath(agencDirpath, testCloneRepoName)
	missingURL := "file://" + filepath.Join(t.TempDir(), "no-such-repo")

	if _, err := EnsureRepoClone(context.Background(), agencDirpath, testCloneRepoName, missingURL); err == nil {
		t.Fatal("EnsureRepoClone succeeded for a repo that does not exist")
	}
	if _, statErr := os.Stat(finalDirpath); !os.IsNotExist(statErr) {
		t.Errorf("final path exists after a failed clone: %v", statErr)
	}
	if leftover := cloneTempEntries(t, filepath.Dir(finalDirpath)); len(leftover) != 0 {
		t.Errorf("temporary clone entries left behind: %v", leftover)
	}
}
