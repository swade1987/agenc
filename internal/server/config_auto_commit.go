package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/odyssey/agenc/internal/boundedexec"
	"github.com/odyssey/agenc/internal/config"
)

const (
	configAutoCommitInterval = 10 * time.Minute
)

// configGitTimeout caps each git command of an auto-commit cycle, hooks
// included. A variable so tests can shorten it.
var configGitTimeout = gitOperationTimeout

// runConfigGit runs one git command in the config directory and returns its
// combined output.
func runConfigGit(ctx context.Context, configDirpath string, args ...string) (string, error) {
	output, err := boundedexec.CombinedOutput(ctx, configGitTimeout, configDirpath, "git", args...)
	return strings.TrimSpace(output), err
}

// readConfigGit runs one git command in the config directory and returns only
// its stdout, for output that is parsed: a warning on stderr is not part of it.
func readConfigGit(ctx context.Context, configDirpath string, args ...string) (stdout string, stderr string, err error) {
	var stdoutBuffer, stderrBuffer bytes.Buffer
	err = boundedexec.Run(ctx, configGitTimeout, configDirpath, &stdoutBuffer, &stderrBuffer, "git", args...)
	return strings.TrimSpace(stdoutBuffer.String()), strings.TrimSpace(stderrBuffer.String()), err
}

// runConfigAutoCommitLoop periodically commits the config directory's changes,
// brings in the remote's commits and pushes, if the directory is a Git
// repository.
func (s *Server) runConfigAutoCommitLoop(ctx context.Context) {
	// Run first cycle after a short delay so it doesn't race with startup I/O
	select {
	case <-ctx.Done():
		return
	case <-time.After(configAutoCommitInterval):
		s.runConfigAutoCommitCycle(ctx)
	}

	ticker := time.NewTicker(configAutoCommitInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runConfigAutoCommitCycle(ctx)
		}
	}
}

// runConfigAutoCommitCycle performs a single commit, catch-up and push cycle
// for the config directory. It pushes whether or not it had anything to commit,
// so a commit whose push failed is retried without waiting for the next change.
func (s *Server) runConfigAutoCommitCycle(ctx context.Context) {
	configDirpath := config.GetConfigDirpath(s.agencDirpath)

	if !isGitRepo(configDirpath) {
		return
	}

	// Someone resolving a conflict by hand: `git add -A` would commit their
	// files with the conflict markers still in them.
	if gc := newRealGit(); gc.IsMergeInProgress(configDirpath) || gc.IsRebaseInProgress(configDirpath) {
		s.logger.Println("Config auto-commit: skipped, because a merge or rebase is in progress in the config directory")
		return
	}

	// Taking the config lock creates config.yml.lock, which is committed like
	// any other file here. Created only when the merge takes the lock, it would
	// be an untracked file in the way of a remote that has one.
	releaseLock, err := config.AcquireConfigLock(s.agencDirpath)
	if err != nil {
		s.logger.Printf("Config auto-commit: %v", err)
		return
	}
	releaseLock()

	s.commitConfigChanges(ctx, configDirpath)

	// Fails when there is no "origin" remote
	if _, err := runConfigGit(ctx, configDirpath, "remote", "get-url", "origin"); err != nil {
		return
	}
	if !s.catchUpConfigWithRemote(ctx, configDirpath) {
		return
	}
	s.clearConfigSyncFailure(configSyncReasonConflict, configSyncReasonUnreadable)
	s.pushConfigCommits(ctx, configDirpath)
}

// commitConfigChanges commits every uncommitted change in the config
// directory, if there is any.
func (s *Server) commitConfigChanges(ctx context.Context, configDirpath string) {
	// git status --porcelain prints nothing to stdout when the working tree is
	// clean. A warning on stderr is not a change.
	var status, statusErrors bytes.Buffer
	if err := boundedexec.Run(ctx, configGitTimeout, configDirpath, &status, &statusErrors, "git", "status", "--porcelain"); err != nil {
		s.logger.Printf("Config auto-commit: git status failed: %v\n%s", err, strings.TrimSpace(statusErrors.String()))
		return
	}
	if status.Len() == 0 {
		return
	}

	// Stage all changes
	if output, err := runConfigGit(ctx, configDirpath, "add", "-A"); err != nil {
		s.logger.Printf("Config auto-commit: git add failed: %v\n%s", err, output)
		return
	}

	// Commit with timestamp
	timestamp := time.Now().UTC().Format(time.RFC3339)
	commitMsg := fmt.Sprintf("%s agenc auto-commit", timestamp)
	if output, err := runConfigGit(ctx, configDirpath, "commit", "-m", commitMsg); err != nil {
		s.logger.Printf("Config auto-commit: git commit failed: %v\n%s", err, output)
		return
	}

	s.logger.Printf("Config auto-commit: committed changes: %s", commitMsg)
}

// catchUpConfigWithRemote brings the remote's commits into the config
// directory's current branch, for example those another machine pushed. It
// returns false when the branch is still behind the remote, or may be, so a
// push would be rejected.
//
// The running server reads the config directory, so the merge is worked out in
// the object store, and the files move only once its result is known to be
// clean. `git pull` would put conflict markers, or with --rebase the remote's
// version without the local changes, into the live config.yml on the way.
//
// The result is also read with AgenC's own config parser first: a merge that is
// clean as text can still be a config.yml AgenC cannot read, for example when
// both sides added the same key in different places.
func (s *Server) catchUpConfigWithRemote(ctx context.Context, configDirpath string) bool {
	if output, err := runConfigGit(ctx, configDirpath, "fetch", "origin"); err != nil {
		s.logger.Printf("Config auto-commit: git fetch failed: %v\n%s", err, output)
		s.reportConfigRemoteFailure(&s.configFetchFailures, configSyncReasonFetchFailing, configDirpath, output, err)
		return false
	}
	s.configFetchFailures = fetchFailureRun{}
	s.clearConfigSyncFailure(configSyncReasonFetchFailing)

	remoteHead, _, err := readConfigGit(ctx, configDirpath, "rev-parse", "--verify", "--quiet", "@{upstream}")
	if err != nil {
		// No upstream, so there is nothing to catch up with.
		return true
	}
	localHead, stderr, err := readConfigGit(ctx, configDirpath, "rev-parse", "--verify", "HEAD")
	if err != nil {
		s.logger.Printf("Config auto-commit: git rev-parse failed: %v\n%s", err, stderr)
		return false
	}
	mergeBase, stderr, err := readConfigGit(ctx, configDirpath, "merge-base", localHead, remoteHead)
	if err != nil {
		s.logger.Printf("Config auto-commit: git merge-base failed: %v\n%s", err, stderr)
		return false
	}
	if mergeBase == remoteHead {
		return true
	}

	isFastForward := mergeBase == localHead
	incoming := remoteHead
	if !isFastForward {
		var ok bool
		if incoming, ok = s.mergeConfigTrees(ctx, configDirpath, localHead, remoteHead); !ok {
			return false
		}
	}
	if !s.isIncomingConfigReadable(ctx, configDirpath, incoming) {
		return false
	}
	target := remoteHead
	if !isFastForward {
		var ok bool
		if target, ok = s.createConfigMergeCommit(ctx, configDirpath, localHead, remoteHead, incoming); !ok {
			return false
		}
	}

	// A command that read config.yml before the files move and wrote it after
	// would undo the remote's changes.
	releaseLock, err := config.AcquireConfigLock(s.agencDirpath)
	if err != nil {
		s.logger.Printf("Config auto-commit: %v", err)
		return false
	}
	defer releaseLock()

	// Refuses, changing nothing, if the branch has moved since or if it would
	// overwrite a change that is not committed yet. The next cycle tries again.
	if output, err := runConfigGit(ctx, configDirpath, "merge", "--ff-only", target); err != nil {
		s.logger.Printf("Config auto-commit: bringing in the remote's commits failed: %v\n%s", err, output)
		return false
	}
	s.logger.Println("Config auto-commit: brought in the remote's commits")
	return true
}

// mergeConfigTrees merges remoteHead into localHead and returns the merged
// tree, without touching the working tree, the index or any branch. It returns
// false, having logged and reported why, when the two conflict.
func (s *Server) mergeConfigTrees(ctx context.Context, configDirpath, localHead, remoteHead string) (mergedTree string, ok bool) {
	merge, stderr, err := readConfigGit(ctx, configDirpath, "merge-tree", "--write-tree", "--name-only", localHead, remoteHead)
	// The first line is the merged tree. On a conflict the files in conflict
	// and git's description of each conflict follow it.
	tree, conflicts, _ := strings.Cut(merge, "\n")
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && tree != "" {
		s.logger.Printf("Config auto-commit: the remote has commits that conflict with the ones here, so nothing was merged or pushed. "+
			"Run `git pull --no-rebase` in '%s' and resolve the conflict:\n%s", configDirpath, conflicts)
		s.reportConfigSyncFailure(configSyncReasonConflict, buildConfigConflictDetail(configDirpath, conflicts))
		return "", false
	}
	if err != nil {
		s.logger.Printf("Config auto-commit: git merge-tree failed: %v\n%s", err, stderr)
		return "", false
	}
	return tree, true
}

// isIncomingConfigReadable reports whether AgenC can read the config.yml in
// treeish, a commit or tree that is about to go into the config directory. When
// it cannot, it has logged and reported why.
func (s *Server) isIncomingConfigReadable(ctx context.Context, configDirpath, treeish string) bool {
	configFilepath := config.GetConfigFilepath(s.agencDirpath)
	configFilename := filepath.Base(configFilepath)
	entry, stderr, err := readConfigGit(ctx, configDirpath, "ls-tree", treeish, "--", configFilename)
	if err != nil {
		s.logger.Printf("Config auto-commit: git ls-tree failed: %v\n%s", err, stderr)
		return false
	}
	// "100" starts the mode of a regular file. AgenC reads a missing config.yml
	// as an empty one, and a symlink's content here is only its target's path.
	if !strings.HasPrefix(entry, "100") {
		return true
	}

	// Read as a checkout would write it, and not trimmed as readConfigGit does,
	// because leading spaces mean something in YAML.
	var content, contentErrors bytes.Buffer
	if err := boundedexec.Run(ctx, configGitTimeout, configDirpath, &content, &contentErrors, "git", "cat-file", "--filters", treeish+":"+configFilename); err != nil {
		s.logger.Printf("Config auto-commit: git cat-file failed: %v\n%s", err, strings.TrimSpace(contentErrors.String()))
		return false
	}
	if _, _, err := config.ParseAgencConfig(content.Bytes(), configFilepath); err != nil {
		// %#s is stacktrace's one-line form: the parser's message without the Go trace.
		parseError := fmt.Sprintf("%#s", err)
		s.logger.Printf("Config auto-commit: with the remote's commits brought in, AgenC could not read config.yml, so nothing was merged or pushed. "+
			"Run `%s` in '%s', correct config.yml and commit:\n%s", configMergeWithoutCommitCommand, configDirpath, parseError)
		s.reportConfigSyncFailure(configSyncReasonUnreadable, buildConfigUnreadableDetail(configDirpath, parseError))
		return false
	}
	return true
}

// createConfigMergeCommit creates a commit of mergedTree whose parents are
// localHead and remoteHead, without moving any branch.
func (s *Server) createConfigMergeCommit(ctx context.Context, configDirpath, localHead, remoteHead, mergedTree string) (mergeCommit string, ok bool) {
	commitArgs := []string{"commit-tree", "-p", localHead, "-p", remoteHead,
		"-m", fmt.Sprintf("%s agenc auto-commit: merge remote changes", time.Now().UTC().Format(time.RFC3339))}
	// Unlike `git commit`, commit-tree ignores commit.gpgSign.
	if sign, _, _ := readConfigGit(ctx, configDirpath, "config", "--type=bool", "--get", "commit.gpgSign"); sign == "true" {
		commitArgs = append(commitArgs, "-S")
	}
	mergeCommit, stderr, err := readConfigGit(ctx, configDirpath, append(commitArgs, mergedTree)...)
	if err != nil {
		s.logger.Printf("Config auto-commit: git commit-tree failed: %v\n%s", err, stderr)
		return "", false
	}
	return mergeCommit, true
}

// pushConfigCommits pushes the config directory's current branch if it has
// commits the remote lacks.
func (s *Server) pushConfigCommits(ctx context.Context, configDirpath string) {
	// Compared with every remote branch rather than the branch's upstream,
	// which a branch that has never been pushed does not have.
	unpushed, err := runConfigGit(ctx, configDirpath, "rev-list", "--max-count=1", "HEAD", "--not", "--remotes")
	if err != nil {
		s.logger.Printf("Config auto-commit: git rev-list failed: %v\n%s", err, unpushed)
		return
	}
	if unpushed == "" {
		s.forgetConfigPushFailures()
		return
	}

	if output, err := runConfigGit(ctx, configDirpath, "push"); err != nil {
		s.logger.Printf("Config auto-commit: git push failed: %v\n%s", err, output)
		s.reportConfigRemoteFailure(&s.configPushFailures, configSyncReasonPushFailing, configDirpath, output, err)
		return
	}
	s.forgetConfigPushFailures()

	s.logger.Println("Config auto-commit: pushed to remote")
}

// isGitRepo returns true if the given directory contains a .git subdirectory.
func isGitRepo(dirpath string) bool {
	gitDirpath := dirpath + "/.git"
	info, err := os.Stat(gitDirpath)
	if err != nil {
		return false
	}
	return info.IsDir()
}
