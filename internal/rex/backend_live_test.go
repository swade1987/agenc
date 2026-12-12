//go:build rexlive

package rex

import (
	"fmt"
	"math/rand"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type testLogger struct{ t *testing.T }

func (l testLogger) Printf(f string, a ...any) { l.t.Logf(f, a...) }

// TestLiveRespawn exercises RespawnPane against a running Rex server in a
// throwaway session, then deletes that session. Run with:
//
//	go test -tags rexlive -run TestLiveRespawn -v ./internal/rex/
func TestLiveRespawn(t *testing.T) {
	session := fmt.Sprintf("agenc-task4-%06d", rand.Intn(1000000))
	b := NewBackend(session, testLogger{t})
	defer func() {
		out, err := exec.Command("rex", "--autostart=false", "kill", session).CombinedOutput()
		t.Logf("cleanup: rex kill %s: err=%v out=%s", session, err, strings.TrimSpace(string(out)))
	}()

	oldID, err := b.CreatePoolWindow("respawn-probe", "sleep 300")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	before, err := b.inspectBlock(oldID)
	if err != nil {
		t.Fatal(err)
	}
	oldPID := livePID(t, b, oldID)
	t.Logf("session=%s old block=%s window=%s old child pid=%d (%s)", session, oldID, before.Block.WindowID, oldPID, psCmd(oldPID))

	newID, err := b.RespawnPane(oldID, "sleep 301", func() error {
		t.Logf("beforeRespawn: killing old pid %d", oldPID)
		return syscall.Kill(oldPID, syscall.SIGTERM)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("RespawnPane returned %s", newID)
	time.Sleep(1500 * time.Millisecond)

	if newID == oldID {
		t.Errorf("new block ID equals old: %s", newID)
	}
	if !b.PaneExists(newID) {
		t.Errorf("new block %s does not exist", newID)
	}
	if b.PaneExists(oldID) {
		t.Errorf("old block %s still exists", oldID)
	}
	after, err := b.inspectBlock(newID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("new block window=%s", after.Block.WindowID)
	if after.Block.WindowID != before.Block.WindowID {
		t.Errorf("window changed: %s -> %s", before.Block.WindowID, after.Block.WindowID)
	}
	ids, err := b.windowBlocks(after)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("window blocks after respawn: %v", ids)

	raw, _ := b.rex("block", "call", "-b", newID, "process")
	t.Logf("block call process (new): %s", strings.TrimSpace(string(raw)))
	newPID := livePID(t, b, newID)
	cmd := psCmd(newPID)
	t.Logf("new child pid=%d command=%q", newPID, cmd)
	if cmd != "sleep 301" {
		t.Errorf("new child runs %q, want sleep 301", cmd)
	}
	pg, _ := exec.Command("pgrep", "-fx", "sleep 301").Output()
	var sleepPIDs []int
	for _, f := range strings.Fields(string(pg)) {
		p, _ := strconv.Atoi(f)
		sleepPIDs = append(sleepPIDs, p)
	}
	t.Logf("pgrep -fx 'sleep 301': %v", sleepPIDs)
	if len(sleepPIDs) != 1 || sleepPIDs[0] != newPID {
		t.Errorf("block child pid %d != sleep 301 pid(s) %v", newPID, sleepPIDs)
	}
}

func livePID(t *testing.T, b *Backend, block string) int {
	t.Helper()
	out, err := b.rex("block", "call", "-b", block, "process")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := parseProcessPID(out)
	if err != nil || pid == 0 {
		t.Fatalf("no child pid for %s: %v %s", block, err, out)
	}
	return pid
}

func psCmd(pid int) string {
	out, _ := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	return strings.TrimSpace(string(out))
}
