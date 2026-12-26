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
	"github.com/odyssey/agenc/internal/database"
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
	return &Server{agencDirpath: agencDirpath, logger: log.New(logs, "", 0), db: openTestDatabase(t)}, logs, configDirpath, otherDirpath
}

func openTestDatabase(t *testing.T) *database.DB {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "database.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func configSyncNotificationsForTest(t *testing.T, srv *Server, unreadOnly bool) []*database.Notification {
	t.Helper()
	notifications, err := srv.db.ListNotifications(database.ListNotificationsParams{UnreadOnly: unreadOnly})
	if err != nil {
		t.Fatal(err)
	}
	return notifications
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

func TestConfigAutoCommit_NotifiesOncePerConflict(t *testing.T) {
	srv, logs, configDirpath, otherDirpath := newSharedConfigForTest(t)
	pushConfigFromOtherMachine(t, otherDirpath, "one: 1", "one: remote")
	writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), strings.Replace(sharedConfigForTest, "one: 1", "one: local", 1))

	srv.runConfigAutoCommitCycle(context.Background())
	unread := configSyncNotificationsForTest(t, srv, true)
	if len(unread) != 1 {
		t.Fatalf("expected one notification, got %d\nlog:\n%s", len(unread), logs.String())
	}
	if n := unread[0]; n.Kind != "config_sync.conflict" ||
		!strings.Contains(n.BodyMarkdown, "Merge conflict in config.yml") || !strings.Contains(n.BodyMarkdown, configDirpath) {
		t.Errorf("expected a config_sync.conflict notification that names the file and the directory, got %+v", n)
	}

	// Reading it does not resolve the conflict, and neither does a restart, a
	// failed fetch or another commit on this side.
	if err := srv.db.MarkNotificationRead(unread[0].ID); err != nil {
		t.Fatal(err)
	}
	srv = &Server{agencDirpath: srv.agencDirpath, logger: srv.logger, db: srv.db}
	srv.runConfigAutoCommitCycle(context.Background())
	remoteURL := gitOutputForTest(t, configDirpath, "remote", "get-url", "origin")
	runGitForTest(t, configDirpath, "remote", "set-url", "origin", remoteURL+"-unreachable")
	srv.runConfigAutoCommitCycle(context.Background())
	runGitForTest(t, configDirpath, "remote", "set-url", "origin", remoteURL)
	writeFileForTest(t, filepath.Join(configDirpath, "other.txt"), "local\n")
	srv.runConfigAutoCommitCycle(context.Background())
	if got := configSyncNotificationsForTest(t, srv, false); len(got) != 1 {
		t.Fatalf("expected the same conflict to be reported once, got %d notifications", len(got))
	}
	if err := srv.db.MarkNotificationUnread(unread[0].ID); err != nil {
		t.Fatal(err)
	}

	// The person resolves it as the notification says.
	pull := exec.Command("git", "pull", "--no-rebase")
	pull.Dir = configDirpath
	if output, err := pull.CombinedOutput(); err == nil {
		t.Fatalf("expected the pull to conflict, got:\n%s", output)
	}
	srv.runConfigAutoCommitCycle(context.Background())
	if got := configSyncNotificationsForTest(t, srv, true); len(got) != 1 {
		t.Errorf("expected the notification to stay until the merge is committed, got %d unread", len(got))
	}
	resolved := strings.Replace(sharedConfigForTest, "one: 1", "one: both", 1)
	writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), resolved)
	runGitForTest(t, configDirpath, "commit", "-q", "-am", "resolved")
	srv.runConfigAutoCommitCycle(context.Background())
	if got := configSyncNotificationsForTest(t, srv, true); len(got) != 0 {
		t.Errorf("expected the notification to be cleared once the config caught up, got %d unread\nlog:\n%s", len(got), logs.String())
	}
	runGitForTest(t, otherDirpath, "pull", "-q", "--ff-only")
	if got := readFileForTest(t, filepath.Join(otherDirpath, "config.yml")); got != resolved {
		t.Errorf("the other machine pulled %q, want %q", got, resolved)
	}

	// A later conflict is a new one.
	writeFileForTest(t, filepath.Join(otherDirpath, "config.yml"), strings.Replace(resolved, "one: both", "one: remote again", 1))
	runGitForTest(t, otherDirpath, "commit", "-q", "-am", "from the other machine again")
	runGitForTest(t, otherDirpath, "push", "-q")
	writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), strings.Replace(resolved, "one: both", "one: local again", 1))
	srv.runConfigAutoCommitCycle(context.Background())
	if unread, all := configSyncNotificationsForTest(t, srv, true), configSyncNotificationsForTest(t, srv, false); len(unread) != 1 || len(all) != 2 {
		t.Errorf("expected a second conflict to be reported, got %d unread of %d", len(unread), len(all))
	}
}

func TestConfigAutoCommit_NotifiesOnceWhenTheRemoteKeepsFailing(t *testing.T) {
	for name, tc := range map[string]struct {
		setURLArgs []string
		run        func(srv *Server) *fetchFailureRun
		wantKind   string
	}{
		"fetch": {
			setURLArgs: []string{"remote", "set-url", "origin"},
			run:        func(srv *Server) *fetchFailureRun { return &srv.configFetchFailures },
			wantKind:   "config_sync.fetch_failing",
		},
		"push": {
			setURLArgs: []string{"remote", "set-url", "--push", "origin"},
			run:        func(srv *Server) *fetchFailureRun { return &srv.configPushFailures },
			wantKind:   "config_sync.push_failing",
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv, logs, configDirpath, otherDirpath := newSharedConfigForTest(t)
			remoteURL := gitOutputForTest(t, configDirpath, "remote", "get-url", "origin")
			setRemote := func(url string) { runGitForTest(t, configDirpath, append(tc.setURLArgs, url)...) }
			age := func(d time.Duration) {
				t.Helper()
				run := tc.run(srv)
				if run.since.IsZero() {
					t.Fatalf("expected a run of failures to be tracked\nlog:\n%s", logs.String())
				}
				run.since = run.since.Add(-d)
			}
			expect := func(when string, wantUnread, wantAll int) {
				t.Helper()
				unread, all := configSyncNotificationsForTest(t, srv, true), configSyncNotificationsForTest(t, srv, false)
				if len(unread) != wantUnread || len(all) != wantAll {
					t.Fatalf("%s: expected %d unread of %d notifications, got %d of %d\nlog:\n%s",
						when, wantUnread, wantAll, len(unread), len(all), logs.String())
				}
			}
			cycle := func() { srv.runConfigAutoCommitCycle(context.Background()) }

			// A short failure, and one that ended before a new one began.
			writeFileForTest(t, filepath.Join(configDirpath, "other.txt"), "first\n")
			setRemote(remoteURL + "-unreachable")
			cycle()
			age(fetchFailureGrace - time.Minute)
			cycle()
			expect("a short failure", 0, 0)
			setRemote(remoteURL)
			cycle()
			if !tc.run(srv).since.IsZero() {
				t.Error("expected a success to end the run of failures")
			}
			expect("a short failure that ended", 0, 0)

			writeFileForTest(t, filepath.Join(configDirpath, "other.txt"), "second\n")
			setRemote(remoteURL + "-unreachable")
			cycle()
			age(fetchFailureGrace)
			cycle()
			cycle()
			expect("a standing failure", 1, 1)
			n := configSyncNotificationsForTest(t, srv, true)[0]
			if n.Kind != tc.wantKind {
				t.Errorf("kind = %q, want %q", n.Kind, tc.wantKind)
			}
			for _, want := range []string{"does not appear to be a git repository", configDirpath, "git " + name} {
				if !strings.Contains(n.BodyMarkdown, want) {
					t.Errorf("expected the notification to contain %q, got:\n%s", want, n.BodyMarkdown)
				}
			}

			// A restart forgets how long it has been failing, not that it was reported.
			srv = &Server{agencDirpath: srv.agencDirpath, logger: srv.logger, db: srv.db}
			cycle()
			age(fetchFailureGrace)
			cycle()
			expect("the same failure after a restart", 1, 1)

			setRemote(remoteURL)
			cycle()
			expect("syncing again", 0, 1)
			runGitForTest(t, otherDirpath, "pull", "-q", "--ff-only")
			if got := readFileForTest(t, filepath.Join(otherDirpath, "other.txt")); got != "second\n" {
				t.Errorf("the other machine pulled %q", got)
			}

			writeFileForTest(t, filepath.Join(configDirpath, "other.txt"), "third\n")
			setRemote(remoteURL + "-unreachable")
			cycle()
			age(fetchFailureGrace)
			cycle()
			expect("a second standing failure", 1, 2)
		})
	}
}

// A conflict outlives an outage that is reported in its place, so it has to be
// reported again afterwards.
func TestConfigAutoCommit_ReportsAConflictAgainAfterAnOutage(t *testing.T) {
	srv, logs, configDirpath, otherDirpath := newSharedConfigForTest(t)
	pushConfigFromOtherMachine(t, otherDirpath, "one: 1", "one: remote")
	writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), strings.Replace(sharedConfigForTest, "one: 1", "one: local", 1))
	expectUnread := func(wantKind string) {
		t.Helper()
		unread := configSyncNotificationsForTest(t, srv, true)
		if len(unread) != 1 || unread[0].Kind != wantKind {
			t.Fatalf("expected one unread %s notification, got %+v\nlog:\n%s", wantKind, unread, logs.String())
		}
	}

	srv.runConfigAutoCommitCycle(context.Background())
	expectUnread("config_sync.conflict")

	remoteURL := gitOutputForTest(t, configDirpath, "remote", "get-url", "origin")
	runGitForTest(t, configDirpath, "remote", "set-url", "origin", remoteURL+"-unreachable")
	srv.runConfigAutoCommitCycle(context.Background())
	srv.configFetchFailures.since = srv.configFetchFailures.since.Add(-fetchFailureGrace)
	srv.runConfigAutoCommitCycle(context.Background())
	expectUnread("config_sync.fetch_failing")

	runGitForTest(t, configDirpath, "remote", "set-url", "origin", remoteURL)
	srv.runConfigAutoCommitCycle(context.Background())
	expectUnread("config_sync.conflict")
}

func TestConfigAutoCommit_KeepsOutAConfigItCannotRead(t *testing.T) {
	for name, tc := range map[string]struct {
		remoteText string
		localText  string // empty for no change on this machine
		wantLog    string
	}{
		"both sides added the same key in different places": {
			remoteText: "one: 1\nshellPathMode: login",
			localText:  "seven: 7\nshellPathMode: off",
			wantLog:    "shellPathMode",
		},
		"the merge is valid YAML but not valid config": {
			remoteText: "one: 1\nterminalBackend: nonsense",
			localText:  "seven: local",
			wantLog:    "nonsense",
		},
		"a fast-forward": {
			remoteText: "one: 1\nterminalBackend: nonsense",
			wantLog:    "nonsense",
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv, logs, configDirpath, otherDirpath := newSharedConfigForTest(t)
			pushConfigFromOtherMachine(t, otherDirpath, "one: 1", tc.remoteText)
			remoteHead := gitOutputForTest(t, otherDirpath, "rev-parse", "HEAD")
			localConfig := sharedConfigForTest
			if tc.localText != "" {
				localConfig = strings.Replace(sharedConfigForTest, "seven: 7", tc.localText, 1)
				writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), localConfig)
			}
			if _, _, err := config.ReadAgencConfig(srv.agencDirpath); err != nil {
				t.Fatalf("expected this machine's own config to be readable: %v", err)
			}

			srv.runConfigAutoCommitCycle(context.Background())
			srv.runConfigAutoCommitCycle(context.Background())

			if got := readFileForTest(t, filepath.Join(configDirpath, "config.yml")); got != localConfig {
				t.Errorf("config.yml = %q, want %q", got, localConfig)
			}
			if got := gitOutputForTest(t, otherDirpath, "ls-remote", "origin", "refs/heads/main"); !strings.HasPrefix(got, remoteHead) {
				t.Errorf("expected the remote still at %s, got %s", remoteHead, got)
			}
			if got := logs.String(); !strings.Contains(got, "AgenC could not read config.yml") || !strings.Contains(got, tc.wantLog) {
				t.Errorf("expected the log to say why, naming %q, got:\n%s", tc.wantLog, got)
			}
			unread := configSyncNotificationsForTest(t, srv, true)
			if len(unread) != 1 || unread[0].Kind != "config_sync.unreadable" || !strings.Contains(unread[0].BodyMarkdown, tc.wantLog) {
				t.Fatalf("expected one config_sync.unreadable notification naming %q, got %+v", tc.wantLog, unread)
			}

			// The person resolves it as the notification says.
			runGitForTest(t, configDirpath, strings.Fields(configMergeWithoutCommitCommand)[1:]...)
			head := gitOutputForTest(t, configDirpath, "rev-parse", "HEAD")
			srv.runConfigAutoCommitCycle(context.Background())
			if got := gitOutputForTest(t, configDirpath, "rev-parse", "HEAD"); got != head {
				t.Errorf("expected a config.yml that is being corrected not to be committed, but HEAD moved from %s to %s", head, got)
			}
			corrected := sharedConfigForTest + "eight: 8\n"
			writeFileForTest(t, filepath.Join(configDirpath, "config.yml"), corrected)
			runGitForTest(t, configDirpath, "commit", "-q", "-am", "corrected")
			srv.runConfigAutoCommitCycle(context.Background())
			if got := configSyncNotificationsForTest(t, srv, true); len(got) != 0 {
				t.Errorf("expected the notification to be cleared, got %d unread\nlog:\n%s", len(got), logs.String())
			}
			runGitForTest(t, otherDirpath, "pull", "-q", "--ff-only")
			if got := readFileForTest(t, filepath.Join(otherDirpath, "config.yml")); got != corrected {
				t.Errorf("the other machine pulled %q, want %q", got, corrected)
			}
		})
	}
}

// There is no config to read in a commit without a config.yml, or in one where
// it is a symlink, because Git stores only the link's target.
func TestConfigAutoCommit_BringsInACommitWithNoConfigToRead(t *testing.T) {
	for name, linkTarget := range map[string]string{"config.yml is a symlink": "real.yml", "config.yml is gone": ""} {
		t.Run(name, func(t *testing.T) {
			srv, logs, configDirpath, otherDirpath := newSharedConfigForTest(t)
			runGitForTest(t, otherDirpath, "mv", "config.yml", "real.yml")
			if linkTarget != "" {
				if err := os.Symlink(linkTarget, filepath.Join(otherDirpath, "config.yml")); err != nil {
					t.Fatal(err)
				}
			}
			writeFileForTest(t, filepath.Join(otherDirpath, "config.yml.lock"), "")
			runGitForTest(t, otherDirpath, "add", "-A")
			runGitForTest(t, otherDirpath, "commit", "-q", "-m", "move the config")
			runGitForTest(t, otherDirpath, "push", "-q")

			srv.runConfigAutoCommitCycle(context.Background())

			if got := readFileForTest(t, filepath.Join(configDirpath, "real.yml")); got != sharedConfigForTest {
				t.Errorf("real.yml = %q, want %q\nlog:\n%s", got, sharedConfigForTest, logs.String())
			}
			if target, _ := os.Readlink(filepath.Join(configDirpath, "config.yml")); target != linkTarget {
				t.Errorf("expected config.yml to link to %q, got %q", linkTarget, target)
			}
		})
	}
}
