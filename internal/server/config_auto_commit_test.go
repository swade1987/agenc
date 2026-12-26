package server

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odyssey/agenc/internal/config"
)

const sharedConfigForTest = "one: 1\ntwo: 2\nthree: 3\nfour: 4\nfive: 5\nsix: 6\nseven: 7\n"

// newSharedConfigForTest makes a config directory and another machine's clone
// of the same remote, both holding sharedConfigForTest as config.yml.
func newSharedConfigForTest(t *testing.T) (srv *Server, logs *lockedBuffer, configDirpath, otherDirpath string) {
	t.Helper()
	_, copyDirpath := newSyncedCopyForTest(t)
	remoteDirpath := filepath.Join(filepath.Dir(copyDirpath), "remote.git")
	agencDirpath := t.TempDir()
	configDirpath = config.GetConfigDirpath(agencDirpath)
	if err := os.Rename(copyDirpath, configDirpath); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, configDirpath, "config", "core.hooksPath", filepath.Join(configDirpath, ".git", "hooks"))
	writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), sharedConfigForTest)
	runGitForTest(t, configDirpath, "add", "-A")
	runGitForTest(t, configDirpath, "commit", "-q", "-m", "config")
	runGitForTest(t, configDirpath, "push", "-q")

	otherDirpath = filepath.Join(t.TempDir(), "other")
	runGitForTest(t, agencDirpath, "clone", "-q", remoteDirpath, otherDirpath)
	runGitForTest(t, otherDirpath, "config", "user.email", "other@example.com")
	runGitForTest(t, otherDirpath, "config", "user.name", "other")
	runGitForTest(t, otherDirpath, "config", "commit.gpgsign", "false")

	logs = &lockedBuffer{}
	return &Server{agencDirpath: agencDirpath, logger: log.New(logs, "", 0)}, logs, configDirpath, otherDirpath
}

// pushConfigFromOtherMachine replaces text in the other clone's config.yml and
// pushes it.
func pushConfigFromOtherMachine(t *testing.T, otherDirpath, oldText, newText string) {
	t.Helper()
	writeFileForTest(t, filepath.Join(otherDirpath, "config.yml"), strings.Replace(sharedConfigForTest, oldText, newText, 1))
	// AgenC on the other machine has taken its config lock; here nothing has.
	writeFileForTest(t, filepath.Join(otherDirpath, "config.yml.lock"), "")
	runGitForTest(t, otherDirpath, "add", "-A")
	runGitForTest(t, otherDirpath, "commit", "-q", "-m", "from the other machine")
	runGitForTest(t, otherDirpath, "push", "-q")
}

func gitOutputForTest(t *testing.T, dirpath string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dirpath
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func readFileForTest(t *testing.T, filepathToRead string) string {
	t.Helper()
	content, err := os.ReadFile(filepathToRead)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestConfigAutoCommit_BringsInCommitsAnotherMachinePushed(t *testing.T) {
	remoteChange := func(content string) string { return strings.Replace(content, "one: 1", "one: remote", 1) }
	localChange := func(content string) string { return strings.Replace(content, "seven: 7", "seven: local", 1) }
	for name, tc := range map[string]struct {
		hasLocalCommit, hasLocalEdit bool
		wantConfig                   string
	}{
		"nothing changed here":   {wantConfig: remoteChange(sharedConfigForTest)},
		"an uncommitted change":  {hasLocalEdit: true, wantConfig: localChange(remoteChange(sharedConfigForTest))},
		"an unpushed old commit": {hasLocalCommit: true, wantConfig: localChange(remoteChange(sharedConfigForTest))},
	} {
		t.Run(name, func(t *testing.T) {
			srv, logs, configDirpath, otherDirpath := newSharedConfigForTest(t)
			pushConfigFromOtherMachine(t, otherDirpath, "one: 1", "one: remote")
			if tc.hasLocalCommit || tc.hasLocalEdit {
				writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), localChange(sharedConfigForTest))
			}
			if tc.hasLocalCommit {
				runGitForTest(t, configDirpath, "commit", "-q", "-am", "local")
			}

			srv.runConfigAutoCommitCycle(context.Background())

			if got := readFileForTest(t, filepath.Join(configDirpath, "config.yml")); got != tc.wantConfig {
				t.Errorf("config.yml = %q, want %q\nlog:\n%s", got, tc.wantConfig, logs.String())
			}
			if status := gitOutputForTest(t, configDirpath, "status", "--porcelain"); status != "" {
				t.Errorf("expected a clean config directory, got:\n%s", status)
			}
			runGitForTest(t, otherDirpath, "pull", "-q", "--ff-only")
			if got := readFileForTest(t, filepath.Join(otherDirpath, "config.yml")); got != tc.wantConfig {
				t.Errorf("the other machine pulled %q, want %q\nlog:\n%s", got, tc.wantConfig, logs.String())
			}

			// Caught up, so the next cycle has nothing to do.
			head := gitOutputForTest(t, configDirpath, "rev-parse", "HEAD")
			srv.runConfigAutoCommitCycle(context.Background())
			if got := gitOutputForTest(t, configDirpath, "rev-parse", "HEAD"); got != head {
				t.Errorf("expected the next cycle to leave HEAD at %s, got %s", head, got)
			}

			// With nothing new here, the remote's commits come in as they are.
			writeFileForTest(t, filepath.Join(otherDirpath, "config.yml"), tc.wantConfig+"eight: 8\n")
			runGitForTest(t, otherDirpath, "commit", "-q", "-am", "from the other machine again")
			runGitForTest(t, otherDirpath, "push", "-q")
			srv.runConfigAutoCommitCycle(context.Background())
			if got, want := gitOutputForTest(t, configDirpath, "rev-parse", "HEAD"), gitOutputForTest(t, otherDirpath, "rev-parse", "HEAD"); got != want {
				t.Errorf("expected a fast-forward to %s, got %s\nlog:\n%s", want, got, logs.String())
			}
		})
	}
}

func TestConfigAutoCommit_AConflictLeavesTheConfigDirectoryAlone(t *testing.T) {
	srv, logs, configDirpath, otherDirpath := newSharedConfigForTest(t)
	pushConfigFromOtherMachine(t, otherDirpath, "one: 1", "one: remote")
	remoteHead := gitOutputForTest(t, otherDirpath, "rev-parse", "HEAD")
	localConfig := strings.Replace(sharedConfigForTest, "one: 1", "one: local", 1)
	writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), localConfig)
	// Already here, so the cycle has nothing of its own to commit.
	writeFileForTest(t, filepath.Join(configDirpath, "config.yml.lock"), "")
	runGitForTest(t, configDirpath, "add", "-A")
	runGitForTest(t, configDirpath, "commit", "-q", "-m", "local")
	head := gitOutputForTest(t, configDirpath, "rev-parse", "HEAD")
	configFileBefore, err := os.Stat(filepath.Join(configDirpath, "config.yml"))
	if err != nil {
		t.Fatal(err)
	}

	srv.runConfigAutoCommitCycle(context.Background())

	if got := readFileForTest(t, filepath.Join(configDirpath, "config.yml")); got != localConfig {
		t.Errorf("config.yml = %q, want %q", got, localConfig)
	}
	configFileAfter, err := os.Stat(filepath.Join(configDirpath, "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !configFileAfter.ModTime().Equal(configFileBefore.ModTime()) || !os.SameFile(configFileBefore, configFileAfter) {
		t.Error("expected config.yml never to be rewritten, even with the same content")
	}
	if got := gitOutputForTest(t, configDirpath, "symbolic-ref", "HEAD") + " " + gitOutputForTest(t, configDirpath, "rev-parse", "HEAD"); got != "refs/heads/main "+head {
		t.Errorf("expected main still at %s, got %s", head, got)
	}
	if status := gitOutputForTest(t, configDirpath, "status", "--porcelain"); status != "" {
		t.Errorf("expected a clean config directory, got:\n%s", status)
	}
	if gc := newRealGit(); gc.IsMergeInProgress(configDirpath) || gc.IsRebaseInProgress(configDirpath) {
		t.Error("expected no merge or rebase to be left in progress")
	}
	if got := gitOutputForTest(t, otherDirpath, "ls-remote", "origin", "refs/heads/main"); !strings.HasPrefix(got, remoteHead) {
		t.Errorf("expected the remote still at %s, got %s", remoteHead, got)
	}
	if got := logs.String(); !strings.Contains(got, "CONFLICT (content): Merge conflict in config.yml") {
		t.Errorf("expected the log to say what conflicted, got:\n%s", got)
	}
}

// The person resolving a conflict runs `git pull` in the config directory; a
// cycle in the middle of that must not commit the conflict markers.
func TestConfigAutoCommit_LeavesAMergeInProgressAlone(t *testing.T) {
	srv, logs, configDirpath, otherDirpath := newSharedConfigForTest(t)
	pushConfigFromOtherMachine(t, otherDirpath, "one: 1", "one: remote")
	writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), strings.Replace(sharedConfigForTest, "one: 1", "one: local", 1))
	runGitForTest(t, configDirpath, "commit", "-q", "-am", "local")
	head := gitOutputForTest(t, configDirpath, "rev-parse", "HEAD")
	pull := exec.Command("git", "pull", "--no-rebase")
	pull.Dir = configDirpath
	if output, err := pull.CombinedOutput(); err == nil {
		t.Fatalf("expected the pull to conflict, got:\n%s", output)
	}
	conflicted := readFileForTest(t, filepath.Join(configDirpath, "config.yml"))

	srv.runConfigAutoCommitCycle(context.Background())

	if got := gitOutputForTest(t, configDirpath, "rev-parse", "HEAD"); got != head {
		t.Errorf("expected HEAD to stay at %s, got %s\nlog:\n%s", head, got, logs.String())
	}
	if got := readFileForTest(t, filepath.Join(configDirpath, "config.yml")); got != conflicted {
		t.Errorf("expected config.yml untouched, got %q", got)
	}
}

// `git commit-tree` ignores commit.gpgSign, and a remote that requires signed
// commits rejects an unsigned merge.
func TestConfigAutoCommit_SignsTheMergeWhenCommitsAreSigned(t *testing.T) {
	srv, logs, configDirpath, otherDirpath := newSharedConfigForTest(t)
	keyFilepath := filepath.Join(t.TempDir(), "key")
	if output, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", keyFilepath).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen failed: %v\n%s", err, output)
	}
	runGitForTest(t, configDirpath, "config", "gpg.format", "ssh")
	runGitForTest(t, configDirpath, "config", "gpg.ssh.program", "ssh-keygen")
	runGitForTest(t, configDirpath, "config", "user.signingkey", keyFilepath)
	runGitForTest(t, configDirpath, "config", "commit.gpgsign", "true")
	pushConfigFromOtherMachine(t, otherDirpath, "one: 1", "one: remote")
	writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), strings.Replace(sharedConfigForTest, "seven: 7", "seven: local", 1))

	srv.runConfigAutoCommitCycle(context.Background())

	commit := gitOutputForTest(t, configDirpath, "cat-file", "commit", "HEAD")
	if strings.Count(commit, "\nparent ") != 2 || !strings.Contains(commit, "\ngpgsig ") {
		t.Errorf("expected a signed merge commit, got:\n%s\nlog:\n%s", commit, logs.String())
	}
}
