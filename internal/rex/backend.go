// Package rex implements terminal.Backend on the Rex terminal multiplexer by
// shelling out to the `rex` CLI. Pane IDs are Rex block IDs ("block:<uuid>"),
// stored as Rex prints them. Sessions are matched by label, and a session with
// no label is named by its ID. See docs/research/rex-capabilities-2026-12-12.md.
package rex

import (
	"encoding/json"
	"os/exec"
	"sort"

	"github.com/mieubrisse/stacktrace"

	"github.com/odyssey/agenc/internal/terminal"
)

// Backend is the Rex implementation of terminal.Backend.
type Backend struct {
	poolSessionName string
	logger          interface{ Printf(string, ...any) }

	// run executes rex and returns stdout only. Tests replace it.
	run func(args ...string) ([]byte, error)
}

// NewBackend returns a Rex backend whose pool session is labelled poolSessionName.
func NewBackend(poolSessionName string, logger interface{ Printf(string, ...any) }) *Backend {
	return &Backend{
		poolSessionName: poolSessionName,
		logger:          logger,
		run: func(args ...string) ([]byte, error) {
			return exec.Command("rex", args...).Output()
		},
	}
}

func (b *Backend) Name() string { return "rex" }

// rex runs the rex CLI with --autostart=false ahead of the subcommand, so AgenC
// never starts a Rex server (the same ownership rule as tmux).
func (b *Backend) rex(args ...string) ([]byte, error) {
	return b.run(append([]string{"--autostart=false"}, args...)...)
}

type sessionInfo struct {
	ID    string `json:"session_id"`
	Label string `json:"label"`
}

// name is the session's label, or its ID when it has none.
func (s sessionInfo) name() string {
	if s.Label != "" {
		return s.Label
	}
	return s.ID
}

type blockRef struct {
	BlockID string `json:"block_id"`
}

type windowList struct {
	Windows []struct {
		Layers []struct {
			Blocks []blockRef `json:"blocks"`
		} `json:"layers"`
	} `json:"windows"`
}

type blockInspect struct {
	SessionID string `json:"session_id"`
	Block     struct {
		WindowID string `json:"window_id"`
	} `json:"block"`
}

type processInfo struct {
	Child struct {
		PID int `json:"pid"`
	} `json:"child"`
}

func parseSessions(data []byte) ([]sessionInfo, error) {
	var v struct {
		Sessions []sessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, stacktrace.Propagate(err, "cannot parse 'rex ls --json' output")
	}
	return v.Sessions, nil
}

func parseWindowBlockIDs(data []byte) ([]string, error) {
	var v windowList
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, stacktrace.Propagate(err, "cannot parse 'rex window ls --json' output")
	}
	var ids []string
	for _, w := range v.Windows {
		for _, l := range w.Layers {
			for _, blk := range l.Blocks {
				ids = append(ids, blk.BlockID)
			}
		}
	}
	return ids, nil
}

func parseNewWindowBlockID(data []byte) (string, error) {
	var v struct {
		BlockIDs []string `json:"block_ids"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return "", stacktrace.Propagate(err, "cannot parse 'rex window new --json' output")
	}
	if len(v.BlockIDs) == 0 {
		return "", stacktrace.NewError("'rex window new' returned no block ID")
	}
	return v.BlockIDs[0], nil
}

func parseBlockInspect(data []byte) (blockInspect, error) {
	var v blockInspect
	if err := json.Unmarshal(data, &v); err != nil {
		return v, stacktrace.Propagate(err, "cannot parse 'rex block inspect --json' output")
	}
	return v, nil
}

func parseProcessPID(data []byte) (int, error) {
	var v processInfo
	if err := json.Unmarshal(data, &v); err != nil {
		return 0, stacktrace.Propagate(err, "cannot parse 'rex block call process' output")
	}
	return v.Child.PID, nil
}

func (b *Backend) listSessions() ([]sessionInfo, error) {
	out, err := b.rex("ls", "--json")
	if err != nil {
		return nil, stacktrace.Propagate(err, "failed to list Rex sessions")
	}
	return parseSessions(out)
}

// RequireRunning succeeds when a Rex server answers `rex whoami --json`.
func (b *Backend) RequireRunning() error {
	if _, err := b.rex("whoami", "--json"); err != nil {
		return stacktrace.Propagate(err, "the Rex server is not running or not reachable; start Rex first (AgenC never starts it)")
	}
	return nil
}

// EnsurePool creates the pool session when no session carries its label.
func (b *Backend) EnsurePool() error { return b.EnsureSession(b.poolSessionName) }

// EnsureSession creates a session labelled name only when none has that label.
func (b *Backend) EnsureSession(name string) error {
	sessions, err := b.listSessions()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.Label == name {
			return nil
		}
	}
	if _, err := b.rex("new", name); err != nil {
		return stacktrace.Propagate(err, "failed to create Rex session '%v'", name)
	}
	return nil
}

// CreatePoolWindow opens a window in the pool session running command through
// sh -c (Rex runs a command directly unless given a shell) and returns its
// block ID.
func (b *Backend) CreatePoolWindow(windowName, command string) (string, error) {
	// Self-heal like tmux: the pool may have been killed since the server started.
	if err := b.EnsurePool(); err != nil {
		return "", err
	}
	out, err := b.rex("window", "new", "-s", b.poolSessionName, windowName, "--focus=false", "--json", "--", "sh", "-c", command)
	if err != nil {
		return "", stacktrace.Propagate(err, "failed to create Rex pool window '%v'", windowName)
	}
	return parseNewWindowBlockID(out)
}

// DestroyWindow closes the window containing the block.
func (b *Backend) DestroyWindow(paneID string) error {
	out, err := b.rex("block", "inspect", paneID, "--json")
	if err != nil {
		return stacktrace.Propagate(err, "failed to inspect Rex block '%v'", paneID)
	}
	info, err := parseBlockInspect(out)
	if err != nil {
		return err
	}
	if _, err := b.rex("window", "close", "-s", info.SessionID, info.Block.WindowID); err != nil {
		return stacktrace.Propagate(err, "failed to close Rex window '%v'", info.Block.WindowID)
	}
	return nil
}

// PaneExists is true when the block can be inspected.
func (b *Backend) PaneExists(paneID string) bool {
	_, err := b.rex("block", "inspect", paneID, "--json")
	return err == nil
}

// SessionOfPane returns the label (or ID, when unlabelled) of the session that
// holds the block.
func (b *Backend) SessionOfPane(paneID string) (string, error) {
	out, err := b.rex("block", "inspect", paneID, "--json")
	if err != nil {
		return "", stacktrace.Propagate(err, "failed to inspect Rex block '%v'", paneID)
	}
	info, err := parseBlockInspect(out)
	if err != nil {
		return "", err
	}
	sessions, err := b.listSessions()
	if err != nil {
		return "", err
	}
	for _, s := range sessions {
		if s.ID == info.SessionID {
			return s.name(), nil
		}
	}
	return info.SessionID, nil
}

// PaneInSession is true when the block's session matches session by label or ID.
func (b *Backend) PaneInSession(paneID, session string) bool {
	out, err := b.rex("block", "inspect", paneID, "--json")
	if err != nil {
		return false
	}
	info, err := parseBlockInspect(out)
	if err != nil {
		return false
	}
	if info.SessionID == session {
		return true
	}
	sessions, err := b.listSessions()
	if err != nil {
		return false
	}
	for _, s := range sessions {
		if s.ID == info.SessionID && s.Label == session {
			return true
		}
	}
	return false
}

// sessionBlock is a block and the session that currently holds it.
type sessionBlock struct {
	blockID string
	session sessionInfo
}

// allBlocks lists every block in every session. A session whose window list
// fails is logged and skipped.
func (b *Backend) allBlocks() ([]sessionBlock, error) {
	sessions, err := b.listSessions()
	if err != nil {
		return nil, err
	}
	var result []sessionBlock
	for _, s := range sessions {
		out, err := b.rex("window", "ls", "-s", s.ID, "--json")
		if err != nil {
			b.logger.Printf("rex: cannot list windows of session '%v': %v", s.name(), err)
			continue
		}
		ids, err := parseWindowBlockIDs(out)
		if err != nil {
			b.logger.Printf("rex: %v", err)
			continue
		}
		for _, id := range ids {
			result = append(result, sessionBlock{blockID: id, session: s})
		}
	}
	return result, nil
}

// ListMissionPanes returns every block in every session, so it includes every
// live mission pane wherever it is shown, and may include panes that are not
// missions. Callers must match results against known missions (by wrapper PID
// or stored pane ID) and must not treat the list as missions-only. PIDs come from
// `rex block call process` (the child PID) only when withPIDs is set, because
// `rex block ls` carries none.
func (b *Backend) ListMissionPanes(withPIDs bool) ([]terminal.PaneInfo, error) {
	blocks, err := b.allBlocks()
	if err != nil {
		return nil, err
	}
	var panes []terminal.PaneInfo
	for _, blk := range blocks {
		info := terminal.PaneInfo{PaneID: blk.blockID}
		if withPIDs {
			out, err := b.rex("block", "call", "-b", blk.blockID, "process")
			if err != nil {
				b.logger.Printf("rex: cannot read the PID of block '%v': %v", blk.blockID, err)
			} else if pid, err := parseProcessPID(out); err != nil {
				b.logger.Printf("rex: %v", err)
			} else {
				info.PID = pid
			}
		}
		panes = append(panes, info)
	}
	return panes, nil
}

// LinkedSessions maps each block shown in a non-pool session to that session's
// name. A Rex window lives in exactly one session, so each list has one entry.
func (b *Backend) LinkedSessions() (map[string][]string, error) {
	blocks, err := b.allBlocks()
	if err != nil {
		return map[string][]string{}, err
	}
	result := make(map[string][]string)
	for _, blk := range blocks {
		if blk.session.Label == b.poolSessionName {
			continue
		}
		result[blk.blockID] = []string{blk.session.name()}
	}
	for _, names := range result {
		sort.Strings(names)
	}
	return result, nil
}
