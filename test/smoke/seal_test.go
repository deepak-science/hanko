package smoke

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmallubhotla/hanko/internal/testrepo"
)

const noPush = "seal:\n  push-remote: \"\"\n"

// sealRepo is a repo with a committed no-push .hanko.yaml.
func sealRepo(t *testing.T) *testrepo.Builder {
	t.Helper()
	return testrepo.New(t).Commit("one").WriteFile(".hanko.yaml", noPush).CommitAll("add hanko config")
}

func tagList(r *testrepo.Builder) string {
	return strings.ReplaceAll(git(r, "tag", "-l"), "\n", ",")
}

func TestSeal(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).Commit("one").
		WriteFile(".hanko.yaml", noPush+"  pre-commit:\n    - \"echo hook saw {semver}\"\n").
		CommitAll("add hanko config").
		Tag("v0.1.0").Commit("two")
	dir := r.Dir()

	t.Run("dry-run", func(t *testing.T) {
		out := ok(t, dir, "seal", "--dry-run")
		contains(t, "shows version", "version:        0.1.1", out)
		contains(t, "shows tag", "tag name:       v0.1.1", out)
		contains(t, "shows default commit message with chore prefix", "chore: Release 0.1.1", out)
		contains(t, "expands hook template", "echo hook saw 0.1.1", out)
		eq(t, "created no tag", "v0.1.0", tagList(r))
	})

	t.Run("happy path, local", func(t *testing.T) {
		contains(t, "prints created tag", "v0.1.1", hanko(t, dir, "seal").combined)
		eq(t, "tag v0.1.1 was created", "v0.1.1", git(r, "tag", "-l", "v0.1.1"))
	})
}

func TestSeal_stampsBeforeHooks(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).
		WriteFile("pyproject.toml", pyproject).
		WriteFile(".hanko.yaml", noPush+"stamp-targets:\n  - path: pyproject.toml\n    format: toml\n    key: project.version\n").
		CommitAll("initial").Tag("v1.0.0").Commit("two")

	ok(t, r.Dir(), "seal")
	eq(t, "seal bumped pyproject", `version = "1.0.1"`, lineWithPrefix(t, r, "pyproject.toml", "version"))
	eq(t, "seal created tag", "v1.0.1", git(r, "tag", "-l", "v1.0.1"))
	contains(t, "release commit touched pyproject", "pyproject.toml", git(r, "show", "--name-only", "--pretty=format:", "HEAD"))
}

// Bare repo as origin: seal must push the release commit and tag together.
func TestSeal_pushesToBareOrigin(t *testing.T) {
	t.Parallel()
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).
		WriteFile("flake.nix", "{\n  outputs = _: {\n    packages.default = mkDerivation {\n      version = \"0.0.1\";\n    };\n  };\n}\n").
		WriteFile(".hanko.yaml", "stamp-targets:\n  - path: flake.nix\n    format: nix\n    key: version\nseal:\n  commit-message: \"Release {semver}\"\n").
		CommitAll("add flake").Tag("v1.0.0").Commit("two")
	r.Git("remote", "add", "origin", bare)

	contains(t, "seal output names the tag", "v1.0.1", hanko(t, r.Dir(), "seal").combined)

	head := git(r, "rev-parse", "HEAD")
	eq(t, "tag pushed to bare origin", "v1.0.1", git(r, "-C", bare, "tag", "-l", "v1.0.1"))
	eq(t, "tag in origin points at the release commit", head, git(r, "-C", bare, "rev-list", "-n1", "v1.0.1"))
	eq(t, "main updated in origin", head, git(r, "-C", bare, "rev-parse", "main"))
	contains(t, "flake.nix in release commit was bumped", `version = "1.0.1"`, git(r, "-C", bare, "show", "v1.0.1:flake.nix"))
}

// pushableRepo is a repo one commit past v1.0.0 with a bare origin, plus that origin's path.
func pushableRepo(t *testing.T, hankoYAML string) (*testrepo.Builder, string) {
	t.Helper()
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("one").
		WriteFile(".hanko.yaml", hankoYAML).CommitAll("add hanko config").
		Tag("v1.0.0").Commit("two")
	r.Git("remote", "add", "origin", bare)
	return r, bare
}

// A push that fails leaves the release commit and tag behind locally; the re-run must publish them, not report success.
func TestSeal_recoversFromFailedPush(t *testing.T) {
	t.Parallel()
	r, bare := pushableRepo(t, "seal:\n  commit-message: \"Release {semver}\"\n")
	dir := r.Dir()
	hook := filepath.Join(bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho origin says no >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	contains(t, "first seal reports the push failure", "push:", fails(t, dir, "seal"))
	head := git(r, "rev-parse", "HEAD")
	eq(t, "release tag exists locally", head, git(r, "rev-list", "-n1", "v1.0.1"))
	eq(t, "origin did not get the tag", "", git(r, "-C", bare, "tag", "-l"))

	contains(t, "re-run still fails while origin rejects", "push:", fails(t, dir, "seal"))

	plan := ok(t, dir, "seal", "--dry-run")
	contains(t, "dry-run names the pending push", "not on origin", plan)
	eq(t, "dry-run pushed nothing", "", git(r, "-C", bare, "tag", "-l"))

	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	eq(t, "re-run prints the tag", "v1.0.1", ok(t, dir, "seal"))
	eq(t, "re-run made no new commit", head, git(r, "rev-parse", "HEAD"))
	eq(t, "tag in origin points at the release commit", head, git(r, "-C", bare, "rev-list", "-n1", "v1.0.1"))
	eq(t, "main updated in origin", head, git(r, "-C", bare, "rev-parse", "main"))

	res := hanko(t, dir, "seal")
	if res.code != 0 {
		t.Errorf("fully pushed re-run: want exit 0, got %d\n%s", res.code, res.combined)
	}
	contains(t, "fully pushed re-run is a no-op", "no release needed", res.combined)
	eq(t, "no further tags", "v1.0.0,v1.0.1", tagList(r))
}

// The push goes to two pushurls and only the first accepts it; the re-run must not be satisfied by the one that has the tag.
func TestSeal_recoversFromPartialMultiDestinationPush(t *testing.T) {
	t.Parallel()
	r, first := pushableRepo(t, "seal:\n  commit-message: \"Release {semver}\"\n")
	second := testrepo.NewBare(t)
	r.Git("remote", "set-url", "--add", "--push", "origin", first)
	r.Git("remote", "set-url", "--add", "--push", "origin", second)
	hook := filepath.Join(second, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	contains(t, "seal reports the push failure", "push:", fails(t, r.Dir(), "seal"))
	eq(t, "first destination got the tag", "v1.0.1", git(r, "-C", first, "tag", "-l", "v1.0.1"))
	eq(t, "second destination did not", "", git(r, "-C", second, "tag", "-l"))

	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	eq(t, "re-run prints the tag", "v1.0.1", ok(t, r.Dir(), "seal"))
	head := git(r, "rev-parse", "HEAD")
	eq(t, "second destination has the tag at the release commit", head, git(r, "-C", second, "rev-list", "-n1", "v1.0.1"))
	eq(t, "second destination has main", head, git(r, "-C", second, "rev-parse", "main"))
	contains(t, "then a no-op", "no release needed", hanko(t, r.Dir(), "seal").combined)
}

// With push disabled, a tag at HEAD that origin lacks is none of seal's business.
func TestSeal_noPushLeavesUnpushedTagAlone(t *testing.T) {
	t.Parallel()
	r, bare := pushableRepo(t, noPush)
	ok(t, r.Dir(), "seal")

	res := hanko(t, r.Dir(), "seal")
	if res.code != 0 {
		t.Errorf("want exit 0, got %d\n%s", res.code, res.combined)
	}
	contains(t, "re-run is a no-op", "no release needed", res.combined)
	eq(t, "origin got nothing", "", git(r, "-C", bare, "tag", "-l"))
	eq(t, "origin has no branch", "", git(r, "-C", bare, "branch", "--list"))
}

// Only a feat:/fix: commit releases on this config, so a chore: commit after a release leaves the computed tag unchanged.
const signalOnly = `branches:
  - name: all
    regex: .*
    is-mainline: true
    increment: none
    label: ""
`

// The tag is behind HEAD, nothing since calls for a release, and origin has the tag: nothing to do, nothing pushed.
func TestSeal_noReleaseNeededPushesNothingWhenTagIsPublished(t *testing.T) {
	t.Parallel()
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("one").
		WriteFile(".hanko.yaml", signalOnly).CommitAll("add hanko config").Tag("v1.0.0")
	r.Git("remote", "add", "origin", bare)
	r.Git("push", "-q", "origin", "main", "v1.0.0")
	published := git(r, "rev-parse", "HEAD")
	r.Commit("chore: tidy")

	res := hanko(t, r.Dir(), "seal")
	if res.code != 0 {
		t.Errorf("want exit 0, got %d\n%s", res.code, res.combined)
	}
	contains(t, "names the no-release path", "no release needed", res.combined)
	eq(t, "origin's branch was not pushed", published, git(r, "-C", bare, "rev-parse", "main"))
}

// D-025: the push failed, then a commit that calls for no release landed.
// The tag is no longer at HEAD, but it is still the latest release and still unpublished, so seal must not report "no release needed".
func TestSeal_recoversFromFailedPushAfterNonReleaseCommit(t *testing.T) {
	t.Parallel()
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("one").
		WriteFile(".hanko.yaml", signalOnly).CommitAll("add hanko config").Tag("v1.0.0")
	r.Git("remote", "add", "origin", bare)
	r.Git("push", "-q", "origin", "main", "v1.0.0")
	r.Commit("fix: a bug")
	dir := r.Dir()
	allow := rejectPushes(t, bare)

	contains(t, "first seal reports the push failure", "push:", fails(t, dir, "seal"))
	release := git(r, "rev-parse", "HEAD")
	eq(t, "release tag exists locally", release, git(r, "rev-list", "-n1", "v1.0.1"))

	r.Commit("chore: tidy")
	head := git(r, "rev-parse", "HEAD")

	plan := ok(t, dir, "seal", "--dry-run")
	contains(t, "dry-run names the unpublished tag", "latest release tag v1.0.1 is not on origin", plan)
	contains(t, "dry-run names the pending push", "(main + v1.0.1)", plan)
	eq(t, "dry-run pushed nothing", "v1.0.0", git(r, "-C", bare, "tag", "-l"))

	out := fails(t, dir, "seal")
	contains(t, "re-run fails while origin rejects", "push:", out)
	if strings.Contains(out, "no release needed") {
		t.Errorf("re-run reported no release needed with v1.0.1 unpublished:\n%s", out)
	}

	allow()
	res := hanko(t, dir, "seal")
	if res.code != 0 {
		t.Fatalf("re-run: want exit 0, got %d\n%s", res.code, res.combined)
	}
	contains(t, "re-run says why it pushes", "latest release tag v1.0.1 is not on origin; pushing", res.combined)
	eq(t, "re-run made no new commit", head, git(r, "rev-parse", "HEAD"))
	eq(t, "re-run made no new tag", "v1.0.0,v1.0.1", tagList(r))
	eq(t, "tag in origin points at the release commit", release, git(r, "-C", bare, "rev-list", "-n1", "v1.0.1"))
	eq(t, "main updated in origin", head, git(r, "-C", bare, "rev-parse", "main"))

	contains(t, "then a no-op", "no release needed", ok(t, dir, "seal"))
}

// D-025: the push failed, then a commit that does call for a release landed.
// The new release's push carries the stranded tag with it.
func TestSeal_nextReleasePublishesUnpushedPreviousTag(t *testing.T) {
	t.Parallel()
	r, bare := pushableRepo(t, "seal:\n  commit-message: \"Release {semver}\"\n")
	r.Git("push", "-q", "origin", "v1.0.0")
	dir := r.Dir()
	allow := rejectPushes(t, bare)

	contains(t, "first seal reports the push failure", "push:", fails(t, dir, "seal"))
	stranded := git(r, "rev-list", "-n1", "v1.0.1")
	r.Commit("three")

	plan := ok(t, dir, "seal", "--dry-run")
	contains(t, "dry-run plans the next release", "tag name:       v1.0.2", plan)
	contains(t, "dry-run names the stranded tag", "also push:      v1.0.1", plan)

	allow()
	res := hanko(t, dir, "seal")
	if res.code != 0 {
		t.Fatalf("want exit 0, got %d\n%s", res.code, res.combined)
	}
	contains(t, "says it pushes the stranded tag", "latest release tag v1.0.1 is not on origin; pushing it with v1.0.2", res.combined)
	head := git(r, "rev-parse", "HEAD")
	eq(t, "origin has the stranded tag", stranded, git(r, "-C", bare, "rev-list", "-n1", "v1.0.1"))
	eq(t, "origin has the new tag", head, git(r, "-C", bare, "rev-list", "-n1", "v1.0.2"))
	eq(t, "main updated in origin", head, git(r, "-C", bare, "rev-parse", "main"))

	plan = ok(t, dir, "seal", "--dry-run")
	if strings.Contains(plan, "also push") {
		t.Errorf("dry-run still plans an extra tag push once everything is published:\n%s", plan)
	}
}

// With push disabled, an unpublished tag behind HEAD is none of seal's business either.
func TestSeal_noPushLeavesUnpushedOlderTagAlone(t *testing.T) {
	t.Parallel()
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("one").
		WriteFile(".hanko.yaml", noPush+signalOnly).CommitAll("add hanko config").Tag("v1.0.0").Commit("chore: tidy")
	r.Git("remote", "add", "origin", bare)

	contains(t, "names the no-release path", "no release needed", ok(t, r.Dir(), "seal"))
	eq(t, "origin got nothing", "", git(r, "-C", bare, "tag", "-l"))
	eq(t, "origin has no branch", "", git(r, "-C", bare, "branch", "--list"))
}

// With `increment: none` and no feat:/fix: signal, the computed tag is the one we already have.
func TestSeal_noReleaseNeeded(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).Commit("one").
		WriteFile(".hanko.yaml", noPush+`branches:
  - name: mainline
    regex: ^(main|master)$
    is-mainline: true
    increment: none
    label: ""
  - name: feature
    regex: .*
    increment: none
    label: "{branch}"
`).
		CommitAll("add hanko config").
		Tag("v1.0.0").Commit("chore: tidy").Commit("docs: typo")

	res := hanko(t, r.Dir(), "seal")
	if res.code != 0 {
		t.Errorf("want exit 0 on no-release-needed, got %d", res.code)
	}
	contains(t, "names the no-release path", "no release needed", res.combined)
	contains(t, "identifies the unchanged tag", "v1.0.0", res.combined)
	contains(t, "hints at why (no signal)", "none with feat", res.combined)
	eq(t, "no new tag was created", "v1.0.0", tagList(r))
}

func TestSeal_refusesDirty(t *testing.T) {
	t.Parallel()
	r := sealRepo(t).Tag("v0.1.0").Commit("two").WriteFile("dirt", "dirt\n")
	contains(t, "error mentions dirty", "dirty", fails(t, r.Dir(), "seal"))
}

func TestSeal_refusesPrerelease(t *testing.T) {
	t.Parallel()
	r := sealRepo(t).Tag("v0.1.0").Checkout("feature/x").Commit("two")
	contains(t, "error mentions pre-release", "pre-release", fails(t, r.Dir(), "seal"))
}

func TestSeal_initial(t *testing.T) {
	t.Parallel()

	t.Run("verbatim value", func(t *testing.T) {
		t.Parallel()
		r := sealRepo(t)
		contains(t, "seal output names the tag", "v0.1.0", hanko(t, r.Dir(), "seal", "--initial=v0.1.0").combined)
		eq(t, "tag v0.1.0 was created", "v0.1.0", git(r, "tag", "-l", "v0.1.0"))
	})

	t.Run("bare form uses initial-version from config", func(t *testing.T) {
		t.Parallel()
		r := testrepo.New(t).Commit("one").
			WriteFile(".hanko.yaml", "initial-version: \"0.2.0\"\n"+noPush).
			CommitAll("add hanko config")
		contains(t, "seal output names the configured tag", "0.2.0", hanko(t, r.Dir(), "seal", "--initial").combined)
		eq(t, "bare tag 0.2.0 was created", "0.2.0", git(r, "tag", "-l", "0.2.0"))
	})

	t.Run("stamps the initial value into stamp-targets", func(t *testing.T) {
		t.Parallel()
		r := testrepo.New(t).
			WriteFile("pyproject.toml", "[project]\nname = \"demo\"\nversion = \"0.0.0\"\n").
			WriteFile(".hanko.yaml", noPush+"stamp-targets:\n  - path: pyproject.toml\n    format: toml\n    key: project.version\n").
			CommitAll("initial")
		ok(t, r.Dir(), "seal", "--initial=v0.1.0")
		eq(t, "stamp-target received the semver without v", `version = "0.1.0"`, lineWithPrefix(t, r, "pyproject.toml", "version"))
	})

	t.Run("refuses if a semver tag exists", func(t *testing.T) {
		t.Parallel()
		r := testrepo.New(t).Commit("one").Tag("v0.1.0").
			WriteFile(".hanko.yaml", noPush).CommitAll("add hanko config").Commit("two")
		contains(t, "error explains why", "--initial only valid when no semver-shaped tag exists", fails(t, r.Dir(), "seal", "--initial=v1.0.0"))
	})

	t.Run("refuses non-semver values", func(t *testing.T) {
		t.Parallel()
		contains(t, "error mentions shape", "not a semver-shaped tag", fails(t, sealRepo(t).Dir(), "seal", "--initial=banana"))
	})

	t.Run("refuses combination with --bump", func(t *testing.T) {
		t.Parallel()
		contains(t, "error mentions mutually exclusive", "mutually exclusive", fails(t, sealRepo(t).Dir(), "seal", "--initial=v0.1.0", "--bump=minor"))
	})

	t.Run("prerelease-shaped initial still trips the blocker", func(t *testing.T) {
		t.Parallel()
		contains(t, "error mentions pre-release", "pre-release", fails(t, sealRepo(t).Dir(), "seal", "--initial=v0.1.0-beta.1"))
	})
}
