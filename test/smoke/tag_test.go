package smoke

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmallubhotla/hanko/internal/testrepo"
)

func TestTag(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).Commit("one").Tag("v1.0.0").Commit("two")
	dir := r.Dir()

	t.Run("happy path", func(t *testing.T) {
		eq(t, "creates v1.0.1", "v1.0.1", ok(t, dir, "tag"))
		eq(t, "tag is annotated", "tag", git(r, "cat-file", "-t", "v1.0.1"))
	})

	t.Run("idempotent rerun", func(t *testing.T) {
		eq(t, "second run echoes existing tag", "v1.0.1", ok(t, dir, "tag"))
	})

	// D-011: `hanko tag` never creates pre-release tags; no escape-hatch flag.
	t.Run("refuses prerelease", func(t *testing.T) {
		r.Checkout("feature/bar").Commit("three")
		out := fails(t, dir, "tag")
		contains(t, "error mentions pre-release", "pre-release", out)
		contains(t, "error suggests merging to main", "merge to main", out)
	})
}

// D-002: a repo bootstrapped with a bare tag keeps getting bare tags.
func TestTag_followsBareTagConvention(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).Commit("one").Tag("1.0.0").Commit("two")
	eq(t, "creates bare 1.0.1", "1.0.1", ok(t, r.Dir(), "tag"))
}

// HEAD is past the latest tag, so the idempotency short-circuit doesn't fire and the dirty check must.
func TestTag_refusesDirty(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).Commit("one").Tag("v1.0.0").Commit("two").WriteFile("c", "dirt\n")
	contains(t, "error mentions dirty", "dirty", fails(t, r.Dir(), "tag"))
}

func TestTag_dryRun(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).Commit("one").Tag("v2.0.0").Commit("two")
	contains(t, "announces would-create", "would create annotated tag", hanko(t, r.Dir(), "tag", "--dry-run").combined)
	eq(t, "no new tag created", "v2.0.0", tagList(r))
}

// D-011 (revised): --initial is the only escape hatch from the pre-release refusal, and only before any semver tag exists.
func TestTag_initial(t *testing.T) {
	t.Parallel()

	t.Run("bootstraps a fresh repo", func(t *testing.T) {
		t.Parallel()
		r := testrepo.New(t).Commit("one")
		eq(t, "creates v0.1.0 verbatim", "v0.1.0", ok(t, r.Dir(), "tag", "--initial", "v0.1.0"))
		eq(t, "initial tag is annotated", "tag", git(r, "cat-file", "-t", "v0.1.0"))
		eq(t, "rerun echoes existing tag", "v0.1.0", ok(t, r.Dir(), "tag", "--initial", "v0.1.0"))
	})

	t.Run("verbatim value preserves bare-tag convention", func(t *testing.T) {
		t.Parallel()
		r := testrepo.New(t).Commit("one")
		eq(t, "creates bare 0.1.0", "0.1.0", ok(t, r.Dir(), "tag", "--initial", "0.1.0"))
	})

	t.Run("refuses if a semver tag exists", func(t *testing.T) {
		t.Parallel()
		r := testrepo.New(t).Commit("one").Tag("v0.1.0").Commit("two")
		contains(t, "error explains why", "--initial only valid when no semver-shaped tag exists", fails(t, r.Dir(), "tag", "--initial", "v1.0.0"))
	})

	t.Run("refuses non-semver values", func(t *testing.T) {
		t.Parallel()
		r := testrepo.New(t).Commit("one")
		contains(t, "error mentions shape", "not a semver-shaped tag", fails(t, r.Dir(), "tag", "--initial", "banana"))
	})
}

// hanko computes v1.0.1 on main; v1.0.1 is squatted on an unreachable side branch.
// git describe is reachable-only so the computation is unaffected, but show-ref is global, so create-time detects the conflict.
func TestTag_refusesConflictingTag(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).Commit("one").Tag("v1.0.0").
		Checkout("side").Commit("side-one").Tag("v1.0.1")
	r.Git("checkout", "-q", "main")
	r.Commit("two")
	contains(t, "error mentions conflict", "does not point at HEAD", fails(t, r.Dir(), "tag"))
}

// rejectPushes makes the bare repo refuse every push until the returned func is called.
func rejectPushes(t *testing.T, bare string) (allow func()) {
	t.Helper()
	hook := filepath.Join(bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho origin says no >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(hook); err != nil {
			t.Fatal(err)
		}
	}
}

// A failed push leaves the tag at HEAD locally; the re-run must push it rather than stop at "already tagged".
func TestTag_pushRecoversFromFailedPush(t *testing.T) {
	t.Parallel()
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("one").Tag("v1.0.0").Commit("two")
	r.Git("remote", "add", "origin", bare)
	dir := r.Dir()
	allow := rejectPushes(t, bare)

	contains(t, "first run reports the push failure", "push tag", fails(t, dir, "tag", "--push"))
	head := git(r, "rev-parse", "HEAD")
	eq(t, "tag exists locally", head, git(r, "rev-list", "-n1", "v1.0.1"))
	contains(t, "re-run still fails while origin rejects", "push tag", fails(t, dir, "tag", "--push"))

	plan := ok(t, dir, "tag", "--push", "--dry-run")
	contains(t, "dry-run names the pending push", "would push v1.0.1 to origin", plan)
	eq(t, "dry-run pushed nothing", "", git(r, "-C", bare, "tag", "-l"))

	eq(t, "without --push the re-run only echoes the tag", "v1.0.1", ok(t, dir, "tag"))
	eq(t, "without --push nothing is pushed", "", git(r, "-C", bare, "tag", "-l"))

	allow()
	eq(t, "re-run prints the tag", "v1.0.1", ok(t, dir, "tag", "--push"))
	eq(t, "origin has the tag at HEAD", head, git(r, "-C", bare, "rev-list", "-n1", "v1.0.1"))
	eq(t, "only the computed tag was pushed", "v1.0.1", git(r, "-C", bare, "tag", "-l"))

	res := hanko(t, dir, "tag", "--push")
	if res.code != 0 {
		t.Errorf("fully pushed re-run: want exit 0, got %d\n%s", res.code, res.combined)
	}
	eq(t, "fully pushed re-run only echoes the tag", "v1.0.1", trim(res.combined))
}

// Same recovery on the --initial path, which has its own already-at-HEAD exit.
func TestTag_initialPushRecoversFromFailedPush(t *testing.T) {
	t.Parallel()
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("one")
	r.Git("remote", "add", "origin", bare)
	dir := r.Dir()
	allow := rejectPushes(t, bare)

	contains(t, "first run reports the push failure", "push tag", fails(t, dir, "tag", "--initial", "v0.1.0", "--push"))
	allow()
	eq(t, "re-run prints the tag", "v0.1.0", ok(t, dir, "tag", "--initial", "v0.1.0", "--push"))
	eq(t, "origin has the tag at HEAD", git(r, "rev-parse", "HEAD"), git(r, "-C", bare, "rev-list", "-n1", "v0.1.0"))
}

// A tag made without --push is pushed by a later --push run on the same HEAD.
func TestTag_pushPublishesLocalOnlyTagAtHead(t *testing.T) {
	t.Parallel()
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("one").Tag("v1.0.0").Commit("two")
	r.Git("remote", "add", "origin", bare)

	ok(t, r.Dir(), "tag")
	eq(t, "plain tag pushes nothing", "", git(r, "-C", bare, "tag", "-l"))
	res := hanko(t, r.Dir(), "tag", "--push")
	contains(t, "says why it pushes", "already at HEAD but not on origin; pushing", res.combined)
	eq(t, "origin has the tag", "v1.0.1", git(r, "-C", bare, "tag", "-l"))
}

// --initial's shape check sits after the already-at-HEAD exit, so push recovery must not publish a marker tag it would have refused to create.
func TestTag_initialPushRefusesNonSemverTagAtHead(t *testing.T) {
	t.Parallel()
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("one").Tag("banana")
	r.Git("remote", "add", "origin", bare)

	eq(t, "without --push the marker tag is echoed as before", "banana", ok(t, r.Dir(), "tag", "--initial", "banana"))
	contains(t, "dry-run refuses too", "not a semver-shaped tag", fails(t, r.Dir(), "tag", "--initial", "banana", "--push", "--dry-run"))
	contains(t, "error mentions shape", "not a semver-shaped tag", fails(t, r.Dir(), "tag", "--initial", "banana", "--push"))
	eq(t, "origin got nothing", "", git(r, "-C", bare, "tag", "-l"))
}
