package server

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/odyssey/agenc/internal/config"
	"github.com/odyssey/agenc/internal/database"
)

// repoUpdateFailingNotificationKind tags the notification posted when a library
// repo has not refreshed for longer than fetchFailureGrace.
const repoUpdateFailingNotificationKind = "repo.update_failing"

// repoUpdateFailure is what the server remembers about a library repo whose
// refresh is failing. It ends with the first refresh that succeeds.
type repoUpdateFailure struct {
	run        fetchFailureRun
	isReported bool
}

// reportRepoUpdateFailure notes one failed refresh or first clone of a library
// repo, and notifies once per episode when the run has outlasted
// fetchFailureGrace. Missions are copied from the library, so a repo stuck here
// hands out old code while everything looks normal.
func (s *Server) reportRepoUpdateFailure(repoName string, updateErr error) {
	s.repoUpdateFailuresMu.Lock()
	defer s.repoUpdateFailuresMu.Unlock()
	if s.repoUpdateFailures == nil {
		s.repoUpdateFailures = map[string]repoUpdateFailure{}
	}
	failure := s.repoUpdateFailures[repoName]
	failure.run = extendFetchFailureRun(failure.run, time.Now())
	if !failure.isReported && failure.run.last.Sub(failure.run.since) >= fetchFailureGrace {
		notification := &database.Notification{
			ID:           uuid.New().String(),
			Kind:         repoUpdateFailingNotificationKind,
			SourceRepo:   repoName,
			Title:        sanitizeNotificationLine(fmt.Sprintf("Library copy of %s has stopped updating", repoName)),
			BodyMarkdown: buildRepoUpdateFailingDetail(config.GetRepoDirpath(s.agencDirpath, repoName), failure.run.since, updateErr),
		}
		if err := s.db.CreateNotification(notification); err != nil {
			// Left unreported, so the next failure tries again.
			s.logger.Printf("Repo update: failed to post the notification for '%s': %v", repoName, err)
		} else {
			failure.isReported = true
		}
	}
	s.repoUpdateFailures[repoName] = failure
}

func (s *Server) forgetRepoUpdateFailures(repoName string) {
	s.repoUpdateFailuresMu.Lock()
	defer s.repoUpdateFailuresMu.Unlock()
	delete(s.repoUpdateFailures, repoName)
}

func buildRepoUpdateFailingDetail(repoDirpath string, since time.Time, updateErr error) string {
	var sb strings.Builder
	sb.WriteString("# This repo's library copy has stopped updating\n\n")
	sb.WriteString(fmt.Sprintf("**Path:** %s\n\n", repoDirpath))
	sb.WriteString(fmt.Sprintf("**Failing since:** %s\n\n", since.UTC().Format(time.RFC3339)))
	sb.WriteString("Every refresh has failed since then. New missions are copied from the library, so they may start from old code, or not start if the repo was never cloned.\n\n")
	// %#s is stacktrace's one-line form: git's output without the Go trace.
	sb.WriteString("## What git said\n\n```\n" + trimGitOutputTail(fmt.Sprintf("%#s", updateErr)) + "\n```\n\n")
	sb.WriteString("## How to resolve\n\n")
	sb.WriteString("If this machine has simply been offline, nothing: the refresh is retried every minute and recovers once the network is back. " +
		"Otherwise fix what git reports above. Expired credentials, and a remote that was moved, renamed or deleted, are the usual causes.\n\n")
	sb.WriteString("This is posted once. The next refresh that succeeds ends it, and nothing announces the recovery.\n")
	return sb.String()
}
