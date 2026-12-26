package server

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odyssey/agenc/internal/config"
)

// setForTest replaces a package variable for the rest of the test.
func setForTest[T any](t *testing.T, variable *T, value T) {
	t.Helper()
	original := *variable
	*variable = value
	t.Cleanup(func() { *variable = original })
}

// newLibraryRepoForTest makes a library clone that is one commit behind its
// origin.
func newLibraryRepoForTest(t *testing.T, agencDirpath, repoName string) (repoDirpath string) {
	t.Helper()
	sourceDirpath := newRepoForTest(t)
	repoDirpath = config.GetRepoDirpath(agencDirpath, repoName)
	runGitForTest(t, sourceDirpath, "clone", "-q", sourceDirpath, repoDirpath)
	writeFileForTest(t, filepath.Join(sourceDirpath, "new.md"), "new")
	runGitForTest(t, sourceDirpath, "add", "-A")
	runGitForTest(t, sourceDirpath, "commit", "-q", "-m", "second")
	return repoDirpath
}

func TestRepoUpdateWorker_ACommandThatNeverReturnsDoesNotStopTheRefresh(t *testing.T) {
	const hungRepo, otherRepo = "github.com/example/hung", "github.com/example/other"
	realGitFilepath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		hungGitCommand string
		hasHungHook    bool
		wantLog        string
	}{
		"git remote set-head": {hungGitCommand: "remote set-head", wantLog: "git remote set-head failed for '" + hungRepo + "'"},
		"git gc":              {hungGitCommand: "gc --prune=now", wantLog: "git gc failed for '" + hungRepo + "'"},
		"postUpdateHook":      {hasHungHook: true, wantLog: "postUpdateHook failed for '" + hungRepo + "'"},
	} {
		t.Run(name, func(t *testing.T) {
			agencDirpath := t.TempDir()
			hungDirpath := newLibraryRepoForTest(t, agencDirpath, hungRepo)
			otherDirpath := newLibraryRepoForTest(t, agencDirpath, otherRepo)
			pidFilepath := filepath.Join(t.TempDir(), "pid")
			hang := "sleep 120 & echo $! > '" + pidFilepath + "'; wait"

			cfg := &config.AgencConfig{}
			if tc.hasHungHook {
				cfg.SetRepoConfig(hungRepo, config.RepoConfig{PostUpdateHook: hang})
			}
			if err := os.MkdirAll(config.GetConfigDirpath(agencDirpath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := config.WriteAgencConfig(agencDirpath, cfg, nil); err != nil {
				t.Fatal(err)
			}
			if tc.hungGitCommand != "" {
				installServerFakeGit(t, `if [ "$1 $2" = "`+tc.hungGitCommand+`" ] && [ "$PWD" -ef "`+hungDirpath+`" ]; then `+hang+`; fi
exec "`+realGitFilepath+`" "$@"`)
			}
			// Long enough for the real commands of the other repo.
			setForTest(t, &setHeadTimeout, 5*time.Second)
			setForTest(t, &gcTimeout, 5*time.Second)
			setForTest(t, &postUpdateHookTimeout, 5*time.Second)

			logs := &lockedBuffer{}
			srv := &Server{agencDirpath: agencDirpath, logger: log.New(logs, "", 0), repoUpdateCh: make(chan repoUpdateRequest, 4)}
			ctx, cancel := context.WithCancel(context.Background())
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				srv.runRepoUpdateWorker(ctx)
			}()
			t.Cleanup(func() {
				cancel()
				<-stopped
			})

			srv.repoUpdateCh <- repoUpdateRequest{repoName: hungRepo, refreshDefaultBranch: true}
			srv.repoUpdateCh <- repoUpdateRequest{repoName: otherRepo, refreshDefaultBranch: true}
			pid := readHookPID(t, pidFilepath)
			waitFor(t, "the other repo to refresh", func() bool { return pathExists(filepath.Join(otherDirpath, "new.md")) })

			if isProcessRunning(pid) {
				t.Error("expected the hung command's process to be gone")
			}
			if got := logs.String(); !strings.Contains(got, tc.wantLog) || !strings.Contains(got, "timed out after 5s") {
				t.Errorf("expected the log to say %q and that it timed out, got:\n%s", tc.wantLog, got)
			}
		})
	}
}

// After the hang the next cycle has to save the config: git killed outright
// while adding leaves an index.lock that would fail every later cycle.
func TestConfigAutoCommit_ACommandThatNeverReturnsDoesNotStopTheNextCycle(t *testing.T) {
	for name, tc := range map[string]struct {
		hang    func(t *testing.T, configDirpath, script string) (stopHanging func())
		wantLog string
	}{
		"git add": {
			hang: func(t *testing.T, configDirpath, script string) func() {
				writeFileForTest(t, filepath.Join(configDirpath, ".gitattributes"), "*.yml filter=slow\n")
				runGitForTest(t, configDirpath, "config", "filter.slow.clean", script)
				return func() { runGitForTest(t, configDirpath, "config", "--unset", "filter.slow.clean") }
			},
			wantLog: "git add failed: ",
		},
		"commit hook": {
			hang: func(t *testing.T, configDirpath, script string) func() {
				hookFilepath := installHook(t, configDirpath, "pre-commit", script)
				return func() { _ = os.Remove(hookFilepath) }
			},
			wantLog: "git commit failed: ",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, copyDirpath := newSyncedCopyForTest(t)
			agencDirpath := t.TempDir()
			configDirpath := config.GetConfigDirpath(agencDirpath)
			if err := os.Rename(copyDirpath, configDirpath); err != nil {
				t.Fatal(err)
			}
			runGitForTest(t, configDirpath, "config", "core.hooksPath", filepath.Join(configDirpath, ".git", "hooks"))
			pidFilepath := filepath.Join(t.TempDir(), "pid")
			stopHanging := tc.hang(t, configDirpath, "sleep 120 & echo $! > '"+pidFilepath+"'; wait")
			writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), "{}\n")
			logs := &lockedBuffer{}
			srv := &Server{agencDirpath: agencDirpath, logger: log.New(logs, "", 0), db: openTestDatabase(t)}
			setForTest(t, &configGitTimeout, 5*time.Second)

			startedAt := time.Now()
			srv.runConfigAutoCommitCycle(context.Background())
			if took := time.Since(startedAt); took > 30*time.Second {
				t.Errorf("expected the cycle to end soon after the timeout, took %v", took)
			}
			pid := readHookPID(t, pidFilepath)
			waitFor(t, "the hung command's process to be gone", func() bool { return !isProcessRunning(pid) })
			if got := logs.String(); !strings.Contains(got, tc.wantLog) || !strings.Contains(got, "timed out after 5s") {
				t.Errorf("expected the log to say %q and that it timed out, got:\n%s", tc.wantLog, got)
			}

			stopHanging()
			srv.runConfigAutoCommitCycle(context.Background())
			if got := logs.String(); !strings.Contains(got, "Config auto-commit: pushed to remote") {
				t.Errorf("expected the next cycle to save the config, got:\n%s", got)
			}
		})
	}
}

// Only the first cycle has a change to commit: every later push is a retry.
func TestConfigAutoCommit_AFailedPushIsRetriedWithoutANewChange(t *testing.T) {
	for name, tc := range map[string]struct {
		prePushScript string
		// commitKeepsFailing leaves a change that no later cycle can commit.
		commitKeepsFailing bool
		wantLog            string
	}{
		"the push fails":                     {prePushScript: "echo unreachable >&2; exit 1", wantLog: "unreachable"},
		"the push never returns":             {prePushScript: "sleep 120 & wait", wantLog: "timed out after 5s"},
		"a later change cannot be committed": {prePushScript: "exit 1", commitKeepsFailing: true, wantLog: "git push failed: "},
	} {
		t.Run(name, func(t *testing.T) {
			_, copyDirpath := newSyncedCopyForTest(t)
			remoteDirpath := filepath.Join(filepath.Dir(copyDirpath), "remote.git")
			agencDirpath := t.TempDir()
			configDirpath := config.GetConfigDirpath(agencDirpath)
			if err := os.Rename(copyDirpath, configDirpath); err != nil {
				t.Fatal(err)
			}
			runGitForTest(t, configDirpath, "config", "core.hooksPath", filepath.Join(configDirpath, ".git", "hooks"))
			prePushFilepath := installHook(t, configDirpath, "pre-push", tc.prePushScript)
			writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), "{}\n")
			logs := &lockedBuffer{}
			srv := &Server{agencDirpath: agencDirpath, logger: log.New(logs, "", 0), db: openTestDatabase(t)}
			setForTest(t, &configGitTimeout, 5*time.Second)
			remoteHasConfig := func() bool {
				return exec.Command("git", "-C", remoteDirpath, "cat-file", "-e", "main:config.yml").Run() == nil
			}

			srv.runConfigAutoCommitCycle(context.Background())
			if got := logs.String(); !strings.Contains(got, "git push failed: ") || !strings.Contains(got, tc.wantLog) {
				t.Fatalf("expected the first push to fail with %q, got:\n%s", tc.wantLog, got)
			}
			if remoteHasConfig() {
				t.Fatal("the first push reached the remote, so there is nothing to retry")
			}

			if err := os.Remove(prePushFilepath); err != nil {
				t.Fatal(err)
			}
			if tc.commitKeepsFailing {
				installHook(t, configDirpath, "pre-commit", "exit 1")
				writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), "{} # changed\n")
			}
			srv.runConfigAutoCommitCycle(context.Background())
			if !remoteHasConfig() {
				t.Fatalf("expected the next cycle to push the earlier commit, got:\n%s", logs.String())
			}

			// With nothing left to push, a cycle leaves the remote alone.
			srv.runConfigAutoCommitCycle(context.Background())
			if n := strings.Count(logs.String(), "pushed to remote"); n != 1 {
				t.Errorf("expected exactly one push to succeed, got %d:\n%s", n, logs.String())
			}
		})
	}
}

func TestAutoSummary_AClaudeThatHangsOrLeavesAProcessDoesNotStopTheNextSession(t *testing.T) {
	const leaveProcess = `sleep 120 & echo $! > "$PID_FILE"; `
	for name, tc := range map[string]struct {
		script      string
		wantSummary string
		// wantEnded: the process claude started is ended with it.
		wantEnded bool
		wantLog   string
	}{
		"hangs":                         {script: leaveProcess + "wait", wantEnded: true, wantLog: "timed out after 5s"},
		"succeeds and leaves a process": {script: leaveProcess + "echo Stalled title; exit 0", wantSummary: "Stalled title"},
		"fails and leaves a process":    {script: leaveProcess + "echo broken >&2; exit 1", wantLog: "exit status 1: broken"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("AGENC_CLAUDE_BIN", "")
			pidFilepath := filepath.Join(t.TempDir(), "pid")
			t.Setenv("PID_FILE", pidFilepath)
			setForTest(t, &summarizerTimeout, 5*time.Second)
			standIn := filepath.Join(t.TempDir(), "claude")
			writeFileForTest(t, standIn, "#!/bin/sh\ncase \"$*\" in *stall-me*) "+tc.script+";; esac\necho Healthy title\n")
			if err := os.Chmod(standIn, 0o755); err != nil {
				t.Fatal(err)
			}

			srv := newAutoSummaryTestServer(t)
			logs := &lockedBuffer{}
			srv.logger = log.New(logs, "", 0)
			srv.cachedConfig.Store(&config.AgencConfig{ClaudeBinary: standIn})
			mission, err := srv.db.CreateMission("github.com/owner/repo", nil)
			if err != nil {
				t.Fatal(err)
			}
			addSession := func(sessionID, message string) {
				if _, err := srv.db.CreateSession(mission.ID, sessionID); err != nil {
					t.Fatal(err)
				}
				content := `{"type":"user","message":{"role":"user","content":"` + message + `"}}` + "\n"
				writeSessionJSONL(t, srv.agencDirpath, mission.ID, sessionID, content)
				if err := srv.db.UpdateKnownFileSize(sessionID, int64(len(content))); err != nil {
					t.Fatal(err)
				}
			}
			summaryOf := func(sessionID string) string {
				sess, err := srv.db.GetSession(sessionID)
				if err != nil {
					t.Fatal(err)
				}
				return sess.AutoSummary
			}
			addSession("sess-1-stalled", "stall-me")
			addSession("sess-2-healthy", "hello")
			// The healthy session proves the loop moved on only if it comes second.
			if sessions, err := srv.db.SessionsNeedingAutoSummary(); err != nil || len(sessions) != 2 || sessions[0].ID != "sess-1-stalled" {
				t.Fatalf("expected the stalled session first, got %v, %v", sessions, err)
			}

			startedAt := time.Now()
			srv.runAutoSummaryCycle(context.Background())
			if took := time.Since(startedAt); took > 30*time.Second {
				t.Errorf("expected the cycle to end soon after the timeout, took %v", took)
			}
			pid := readHookPID(t, pidFilepath)

			if got := summaryOf("sess-2-healthy"); got != "Healthy title" {
				t.Errorf("expected the next session to get its title, got %q", got)
			}
			if got := summaryOf("sess-1-stalled"); got != tc.wantSummary {
				t.Errorf("stalled session's title = %q, want %q", got, tc.wantSummary)
			}
			if tc.wantEnded {
				waitFor(t, "claude's process to be gone", func() bool { return !isProcessRunning(pid) })
			}
			if got := logs.String(); !strings.Contains(got, tc.wantLog) {
				t.Errorf("expected the log to say %q, got:\n%s", tc.wantLog, got)
			}
		})
	}
}
