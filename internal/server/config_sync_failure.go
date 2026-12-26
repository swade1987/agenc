package server

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/odyssey/agenc/internal/database"
)

// configSyncRecordName is the config directory's key in the
// writeable_copy_pauses table, which keeps one failure to one notification
// across server restarts. It has no slashes, so no repo name can equal it.
const configSyncRecordName = "agenc-config"

// Reasons the config directory stops syncing until a person steps in. Used as
// the recorded reason and, after "config_sync.", as the notification kind.
const (
	configSyncReasonConflict   = "conflict"
	configSyncReasonUnreadable = "unreadable"
)

// configMergeWithoutCommitCommand merges the remote's commits but stops before
// the commit even when they would fast-forward. The auto-commit leaves a merge
// in progress alone, so a config.yml being corrected is not pushed half-done.
const configMergeWithoutCommitCommand = "git pull --no-rebase --no-ff --no-commit"

// reportConfigSyncFailure posts a notification that the config has stopped
// syncing, unless this failure has already been reported. Every cycle meets the
// same failure again until someone resolves it.
func (s *Server) reportConfigSyncFailure(reason, detail string) {
	existing, err := s.db.GetPause(configSyncRecordName)
	if err != nil {
		s.logger.Printf("Config auto-commit: failed to read the recorded sync failure: %v", err)
		return
	}
	if existing != nil && existing.PausedReason == reason {
		return
	}

	title := "AgenC config is not syncing: it conflicts with the remote"
	if reason == configSyncReasonUnreadable {
		title = "AgenC config is not syncing: the merged config.yml cannot be read"
	}
	notification := &database.Notification{
		ID:           uuid.New().String(),
		Kind:         "config_sync." + reason,
		Title:        title,
		BodyMarkdown: detail,
	}
	record := &database.WriteableCopyPause{
		RepoName:         configSyncRecordName,
		PausedReason:     reason,
		LocalHeadAtPause: "unknown",
		NotificationID:   notification.ID,
	}
	if existing == nil {
		_, err = s.db.UpsertPauseAndNotification(record, notification)
	} else {
		// The failure changed, so the old notification no longer says what to do.
		if err := s.db.MarkNotificationRead(existing.NotificationID); err != nil {
			s.logger.Printf("Config auto-commit: %v", err)
		}
		_, err = s.db.ReplacePauseAndNotification(record, notification)
	}
	if err != nil {
		s.logger.Printf("Config auto-commit: failed to post the sync failure notification: %v", err)
	}
}

// clearConfigSyncFailure marks the notification about a failed config sync as
// read and forgets the failure, so that a later one is reported again.
func (s *Server) clearConfigSyncFailure() {
	existing, err := s.db.GetPause(configSyncRecordName)
	if err != nil {
		s.logger.Printf("Config auto-commit: failed to read the recorded sync failure: %v", err)
		return
	}
	if existing == nil {
		return
	}
	// In this order, a failure here leaves the record for the next cycle to clear.
	if err := s.db.MarkNotificationRead(existing.NotificationID); err != nil {
		s.logger.Printf("Config auto-commit: %v", err)
		return
	}
	if err := s.db.DeletePause(configSyncRecordName); err != nil {
		s.logger.Printf("Config auto-commit: %v", err)
		return
	}
	s.logger.Println("Config auto-commit: the config has caught up with the remote, clearing the sync failure")
}

func buildConfigConflictDetail(configDirpath, conflicts string) string {
	return buildConfigSyncFailureDetail(configDirpath,
		"The remote has commits that conflict with the ones on this machine.",
		"What git said", conflicts,
		"git pull --no-rebase",
		"Resolve the conflict in the files listed above, then `git add` them and run `git commit`.")
}

func buildConfigUnreadableDetail(configDirpath, parseError string) string {
	return buildConfigSyncFailureDetail(configDirpath,
		"With the remote's commits brought in, AgenC could not read `config.yml`, so they were left out.",
		"What is wrong with it", parseError,
		configMergeWithoutCommitCommand,
		"Correct `config.yml`, then `git add` it and run `git commit`. If git says there is a conflict, resolve that first.")
}

func buildConfigSyncFailureDetail(configDirpath, cause, evidenceHeading, evidence, command, nextStep string) string {
	var sb strings.Builder
	sb.WriteString("# AgenC's config has stopped syncing\n\n")
	sb.WriteString(fmt.Sprintf("**Path:** %s\n\n", configDirpath))
	sb.WriteString(cause + " Nothing was merged or pushed, and the config on this machine is unchanged. " +
		"Until this is resolved, config changes made here stay here, and changes made on other machines do not arrive.\n\n")
	sb.WriteString(fmt.Sprintf("## %s\n\n```\n%s\n```\n\n", evidenceHeading, evidence))
	sb.WriteString(fmt.Sprintf("## How to resolve\n\n```\ncd '%s'\n%s\n```\n\n%s\n\n", configDirpath, command, nextStep))
	sb.WriteString(fmt.Sprintf("AgenC checks again every %d minutes. This is the only notification you will get for this problem, "+
		"and it is marked as read once the config has caught up.\n", int(configAutoCommitInterval.Minutes())))
	return sb.String()
}
