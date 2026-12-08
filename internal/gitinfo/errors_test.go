package gitinfo

import (
	"errors"
	"os"
	"os/exec"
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

// shimGit puts a `git` ahead of the real one on PATH that runs `body` when its arguments contain `args`, and is the real git otherwise.
// For calls that no repo state can make fail on their own once HEAD resolves.
func shimGit(t *testing.T, args, body string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in *\"" + args + "\"*) " + body + " ;; esac\nexec \"" + real + "\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

const shimFail = "echo 'fatal: shim says no' >&2; exit 128"

func TestRead_revParseFailuresAreErrors(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"rev-parse --short HEAD", "resolve short sha"},
		{"rev-parse --abbrev-ref HEAD", "resolve branch"},
		{"rev-parse --is-shallow-repository", "check for shallow repository"},
		{"rev-parse --git-dir", "locate git dir"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			r := testrepo.New(t).Commit("first")
			shimGit(t, tc.args, shimFail)
			_, err := Read(r.Dir(), defaultGlobs())
			wantErrContaining(t, err, tc.want)
			wantErrContaining(t, err, "fatal: shim says no")
		})
	}
}

// git before 2.15 doesn't know --is-shallow-repository: it echoes the flag and exits 0.
func TestRead_unrecognisedShallowAnswerIsAnError(t *testing.T) {
	r := testrepo.New(t).Commit("first")
	shimGit(t, "rev-parse --is-shallow-repository", "echo --is-shallow-repository; exit 0")
	_, err := Read(r.Dir(), defaultGlobs())
	wantErrContaining(t, err, `unexpected rev-parse output "--is-shallow-repository"`)
}

// `rev-parse --abbrev-ref HEAD` fails on an unborn branch even when the repo has commits elsewhere.
// That is the no-commits state, not a git failure.
func TestRead_orphanBranchReturnsErrNoCommits(t *testing.T) {
	r := testrepo.New(t).Commit("first")
	r.Git("checkout", "-q", "--orphan", "fresh")
	_, err := Read(r.Dir(), defaultGlobs())
	if !errors.Is(err, ErrNoCommits) {
		t.Fatalf("want ErrNoCommits, got %v", err)
	}
}

// A detached HEAD is an answer from --abbrev-ref, not a failure: every other field is still read.
func TestRead_detachedHeadReadsEverythingElse(t *testing.T) {
	r := testrepo.New(t).Commit("first").Tag("v1.0.0").Commit("second")
	r.Git("checkout", "-q", "--detach")
	info, err := Read(r.Dir(), defaultGlobs())
	if err != nil {
		t.Fatal(err)
	}
	if !info.Detached || info.Branch != "" {
		t.Errorf("Detached, Branch = %v, %q, want true, empty", info.Detached, info.Branch)
	}
	if info.ShortSha == "" || !strings.HasPrefix(info.Sha, info.ShortSha) {
		t.Errorf("ShortSha = %q, want a prefix of %q", info.ShortSha, info.Sha)
	}
	if info.LatestTag != "v1.0.0" || info.CommitsSinceTag != 1 {
		t.Errorf("LatestTag, CommitsSinceTag = %q, %d, want v1.0.0, 1", info.LatestTag, info.CommitsSinceTag)
	}
	if info.Shallow || info.InProgress != "" {
		t.Errorf("Shallow, InProgress = %v, %q, want false, empty", info.Shallow, info.InProgress)
	}
}
