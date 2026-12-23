package mission

import (
	"path/filepath"
	"strings"
	"testing"
)

// Git refuses to move a tag it already has unless told to, and fails the whole
// fetch over it, so one re-pointed release tag used to stop the library copy
// for good.
func TestForceUpdateRepo_FollowsATagThatMovedUpstream(t *testing.T) {
	sourceURL := makeSourceRepo(t)
	sourceDirpath := strings.TrimPrefix(sourceURL, "file://")
	runGitForTest(t, sourceDirpath, "tag", "--no-sign", "v1.0.0")
	repoDirpath := filepath.Join(t.TempDir(), "library")
	runGitForTest(t, "", "clone", "-q", sourceURL, repoDirpath)
	runGitForTest(t, sourceDirpath, "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "second")
	runGitForTest(t, sourceDirpath, "tag", "--no-sign", "--force", "v1.0.0")

	if err := ForceUpdateRepo(repoDirpath); err != nil {
		t.Fatalf("expected the refresh to follow the moved tag, got %v", err)
	}

	want, err := GetHEAD(sourceDirpath)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"HEAD", "v1.0.0"} {
		got, err := gitOutput(repoDirpath, "rev-parse", ref)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s is at %s, want the remote's %s", ref, got, want)
		}
	}
}
