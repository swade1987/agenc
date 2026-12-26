package server

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/odyssey/agenc/internal/config"
	"github.com/odyssey/agenc/internal/database"
)

const updateFailingTestRepo = "github.com/example/library"

func ageRepoUpdateFailures(t *testing.T, srv *Server, repoName string, d time.Duration) {
	t.Helper()
	failure, found := srv.repoUpdateFailures[repoName]
	if !found {
		t.Fatal("expected the server to be tracking failed refreshes")
	}
	failure.run.since = failure.run.since.Add(-d)
	srv.repoUpdateFailures[repoName] = failure
}

// updateFailingNotifications returns the notices about repoName, newest first.
func updateFailingNotifications(t *testing.T, srv *Server, repoName string) []*database.Notification {
	t.Helper()
	notifications, err := srv.db.ListNotifications(database.ListNotificationsParams{
		SourceRepo: repoName,
		Kind:       repoUpdateFailingNotificationKind,
	})
	if err != nil {
		t.Fatal(err)
	}
	return notifications
}

func TestRepoUpdate_AStandingFailureNotifiesOncePerEpisode(t *testing.T) {
	srv := newWriteableCopyTestServerForRepos(t, nil, newRealGit())
	repoDirpath := newLibraryRepoForTest(t, srv.agencDirpath, updateFailingTestRepo)
	remoteURL, err := exec.Command("git", "-C", repoDirpath, "remote", "get-url", "origin").Output()
	if err != nil {
		t.Fatal(err)
	}
	remoteDirpath := strings.TrimSpace(string(remoteURL))
	refresh := func() {
		srv.processRepoUpdate(context.Background(), repoUpdateRequest{repoName: updateFailingTestRepo})
	}
	moveRemote := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	expectNotices := func(want int, when string) {
		t.Helper()
		if got := len(updateFailingNotifications(t, srv, updateFailingTestRepo)); got != want {
			t.Fatalf("%s: expected %d notifications, got %d", when, want, got)
		}
	}

	moveRemote(remoteDirpath, remoteDirpath+".away")
	refresh()
	ageRepoUpdateFailures(t, srv, updateFailingTestRepo, fetchFailureGrace-time.Minute)
	refresh()
	expectNotices(0, "a short outage")

	ageRepoUpdateFailures(t, srv, updateFailingTestRepo, time.Minute)
	refresh()
	refresh()
	expectNotices(1, "a standing failure")
	body := updateFailingNotifications(t, srv, updateFailingTestRepo)[0].BodyMarkdown
	for _, want := range []string{"does not appear to be a git repository", repoDirpath} {
		if !strings.Contains(body, want) {
			t.Errorf("expected the notification to contain %q, got:\n%s", want, body)
		}
	}
	if strings.Contains(body, " --- at ") {
		t.Errorf("expected no Go stack trace in the notification, got:\n%s", body)
	}

	moveRemote(remoteDirpath+".away", remoteDirpath)
	refresh()
	moveRemote(remoteDirpath, remoteDirpath+".away")
	refresh()
	expectNotices(1, "a new outage starts from nothing")
	ageRepoUpdateFailures(t, srv, updateFailingTestRepo, fetchFailureGrace)
	refresh()
	expectNotices(2, "a second standing failure")
}

// A synced repo that was never cloned has no library copy to go stale, but its
// refresh is failing all the same.
func TestRepoUpdate_AFirstCloneThatKeepsFailingNotifies(t *testing.T) {
	srv := newWriteableCopyTestServerForRepos(t, nil, newRealGit())
	srv.repoUpdateCh = make(chan repoUpdateRequest, 4)
	cfg := &config.AgencConfig{}
	cfg.SetRepoConfig(updateFailingTestRepo, config.RepoConfig{AlwaysSynced: true})
	if err := os.MkdirAll(config.GetConfigDirpath(srv.agencDirpath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteAgencConfig(srv.agencDirpath, cfg, nil); err != nil {
		t.Fatal(err)
	}
	installServerFakeGit(t, `echo "fatal: no such repo here" >&2; exit 128`)

	srv.runRepoUpdateCycle(context.Background())
	ageRepoUpdateFailures(t, srv, updateFailingTestRepo, fetchFailureGrace)
	srv.runRepoUpdateCycle(context.Background())

	notifications := updateFailingNotifications(t, srv, updateFailingTestRepo)
	if len(notifications) != 1 {
		t.Fatalf("expected one notification, got %d", len(notifications))
	}
	if body := notifications[0].BodyMarkdown; !strings.Contains(body, "fatal: no such repo here") {
		t.Errorf("expected git's output in the notification, got:\n%s", body)
	}
}
