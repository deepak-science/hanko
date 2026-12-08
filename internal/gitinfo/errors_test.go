package gitinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmallubhotla/hanko/internal/testrepo"
)

func wantErrContaining(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want an error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not contain %q", err, want)
	}
}

// A corrupt index breaks `git status` but leaves HEAD and history readable.
func TestRead_statusFailureIsAnError(t *testing.T) {
	r := testrepo.New(t).Commit("first").Tag("v1.0.0").Commit("second")
	if err := os.WriteFile(filepath.Join(r.Dir(), ".git", "index"), []byte("not an index"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Read(r.Dir(), defaultGlobs())
	wantErrContaining(t, err, "read worktree status")
}

// HEAD's ref still resolves when its parent commit object is gone, but nothing can walk history.
func TestRead_revListFailureIsAnError(t *testing.T) {
	r := testrepo.New(t).Commit("first").Commit("second")
	parent := strings.TrimSpace(r.Git("rev-parse", "HEAD~1"))
	if err := os.Remove(filepath.Join(r.Dir(), ".git", "objects", parent[:2], parent[2:])); err != nil {
		t.Fatal(err)
	}
	_, err := Read(r.Dir(), defaultGlobs())
	wantErrContaining(t, err, "count commits in HEAD")
}

func TestCommitsSince_logFailureIsAnError(t *testing.T) {
	r := testrepo.New(t).Commit("first")
	cs, err := CommitsSince(r.Dir(), "v9.9.9")
	wantErrContaining(t, err, "list commits in v9.9.9..HEAD")
	if cs != nil {
		t.Errorf("got %d commits alongside the error, want none", len(cs))
	}
}
