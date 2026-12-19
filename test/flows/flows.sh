#!/usr/bin/env bash
#
# Full-flow tests.
# Each scenario builds a mock repo with realistic tag history and asserts what hanko does at multiple points in that history.
#
# Distinct from the `test/smoke/` Go tests, which verifies command shape on minimal repos.
# Flows verify *outcomes* on real-looking inputs: pre-existing tags, multiple branches, release-branch maintenance, detached HEADs at tag pushes, push-to-remote, end-to-end stamping pipelines.
#
# Usage:
#   test/flows/flows.sh                     # builds hanko via `go build`
#   test/flows/flows.sh /path/to/hanko      # uses an existing binary
#   HANKO=./result/bin/hanko test/flows/flows.sh
#
# Exits 0 if everything passes, non-zero otherwise.

set -euo pipefail

HANKO="${1:-${HANKO:-}}"
if [[ -z $HANKO ]]; then
	echo "building hanko via go build..."
	HANKO="$(mktemp -d)/hanko"
	go build -o "$HANKO" .
fi
[[ -x $HANKO ]] || {
	echo "hanko binary not found or not executable: $HANKO" >&2
	exit 2
}

# ── tiny assertion framework ───────────────────────────────────────────────

pass=0
fail=0
fail_names=()

ok() {
	printf "  ok   %s\n" "$1"
	pass=$((pass + 1))
}
fail() {
	printf "  FAIL %s\n        want: %q\n        got:  %q\n" "$1" "$2" "$3"
	fail=$((fail + 1))
	fail_names+=("$1")
}

assert_eq() {
	if [[ $2 == "$3" ]]; then ok "$1"; else fail "$1" "$2" "$3"; fi
}
assert_contains() {
	if [[ $3 == *"$2"* ]]; then ok "$1"; else fail "$1" "*$2*" "$3"; fi
}
assert_exit() {
	if [[ $2 -eq $3 ]]; then ok "$1"; else fail "$1" "exit $2" "exit $3"; fi
}

# ── repo helpers ───────────────────────────────────────────────────────────
# Deterministic env so SHAs and dates reproduce across runs.

export GIT_AUTHOR_NAME="flow"
export GIT_AUTHOR_EMAIL="flow@example.invalid"
export GIT_COMMITTER_NAME="flow"
export GIT_COMMITTER_EMAIL="flow@example.invalid"

mkrepo() {
	local dir
	dir="$(mktemp -d)"
	git -C "$dir" init -q --initial-branch=main
	git -C "$dir" config user.email flow@example.invalid
	git -C "$dir" config user.name flow
	git -C "$dir" config commit.gpgsign false
	git -C "$dir" config tag.gpgsign false
	printf "%s" "$dir"
}

# commit <repo> <msg> [date]
# Bumps a numbered counter file so each commit's content is unique even with the same message.
commit() {
	local repo="$1" msg="$2" date="${3:-2026-01-01T00:00:00Z}"
	local n
	n=$(($(cat "$repo/.n" 2>/dev/null || echo 0) + 1))
	echo "$n" >"$repo/.n"
	echo "$msg" >>"$repo/f"
	git -C "$repo" add f .n
	GIT_AUTHOR_DATE="$date" GIT_COMMITTER_DATE="$date" \
		git -C "$repo" commit -q -m "$msg"
}

# annotated_tag <repo> <name>
annotated_tag() {
	GIT_AUTHOR_DATE="2026-01-01T00:00:00Z" GIT_COMMITTER_DATE="2026-01-01T00:00:00Z" \
		git -C "$1" tag -a "$2" -m "$2"
}

# lightweight_tag <repo> <name>
lightweight_tag() {
	git -C "$1" tag "$2"
}

section() { printf "\n== %s ==\n" "$1"; }

# ── S1 — Mainline progression with prior tag history ──────────────────────
# Repo with three tagged releases on main, then 3 more commits past the latest tag.
# Confirms hanko picks the most recent reachable tag and bumps patch by commit count.

section "S1 — mainline progression with pre-existing tag history"
repo=$(mkrepo)
commit "$repo" c1
annotated_tag "$repo" v0.1.0
commit "$repo" c2
annotated_tag "$repo" v0.2.0
commit "$repo" c3
commit "$repo" c4
annotated_tag "$repo" v1.0.0
commit "$repo" c5
commit "$repo" c6
commit "$repo" c7

# At HEAD (3 commits past v1.0.0).
# D-013: one-time +1 bump regardless of commit count; counter stays in build metadata.
assert_eq "main HEAD past v1.0.0 by 3 → 1.0.1" "1.0.1" "$("$HANKO" --repo "$repo" version)"

# Walk back through history and verify each tagged-commit gives the clean version:
sha_v1=$(git -C "$repo" rev-parse v1.0.0)

git -C "$repo" checkout -q "$sha_v1"
# D-001: detached + tag-at-HEAD emits the tag verbatim.
assert_eq "at v1.0.0 (detached) → 1.0.0 verbatim (D-001)" "1.0.0" "$("$HANKO" --repo "$repo" version)"
git -C "$repo" checkout -q main

# One commit past v1.0.0 (c5).
# Detached + feature-rule applies (no patch bump; base 1.0.0 unchanged), so → 1.0.0-detached.1.
# Not 1.0.1-detached.1 — that would require a "mainline" rule which hanko doesn't apply to detached HEADs.
git -C "$repo" checkout -q main
git -C "$repo" checkout -q HEAD~2 # back to c5, detached
assert_eq "one commit past v1.0.0 (detached) → 1.0.0-detached.1" "1.0.0-detached.1" "$("$HANKO" --repo "$repo" version)"
git -C "$repo" checkout -q main

# ── S2 — Hotfix branch off the latest release tag ──────────────────────────
# Production line: v1.1.0 is shipped, main has moved on, a P1 bug needs a fix.
# Branch hotfix/p1 from v1.1.0, commit two fixes.
# Hanko computes a hotfix pre-release; per D-011, `hanko tag` refuses unconditionally — no escape hatch.

section "S2 — hotfix branch off a release tag"
repo=$(mkrepo)
commit "$repo" c1
annotated_tag "$repo" v1.0.0
commit "$repo" c2
annotated_tag "$repo" v1.1.0
commit "$repo" c3 # main moves on past the hotfix base

# Branch hotfix from v1.1.0:
git -C "$repo" checkout -q -b hotfix/p1 v1.1.0
commit "$repo" fix-1
commit "$repo" fix-2

got=$("$HANKO" --repo "$repo" version)
assert_eq "hotfix HEAD → 1.1.1-hotfix.2" "1.1.1-hotfix.2" "$got"

# D-011: tagging refuses prereleases unconditionally; no `--allow-prerelease-tag` flag.
set +e
out=$("$HANKO" --repo "$repo" tag 2>&1)
code=$?
set -e
assert_exit "tag refuses prerelease unconditionally" 1 "$code"
assert_contains "error mentions prerelease" "pre-release" "$out"
assert_contains "error suggests merging to main" "merge to main" "$out"

# Simulate the merge-back: merge hotfix into main with --no-ff.
# The shared counter file `.n` would otherwise conflict; resolve in favour of the hotfix side.
git -C "$repo" checkout -q main
GIT_AUTHOR_DATE="2026-01-01T00:00:00Z" GIT_COMMITTER_DATE="2026-01-01T00:00:00Z" \
	git -C "$repo" merge --no-ff -X theirs -q -m "Merge hotfix/p1" hotfix/p1
# After merge: main is past v1.1.0; D-013 bumps patch by 1.
# Latest reachable semver tag is v1.1.0 (no prerelease tags were created because D-011 prevented them).
got=$("$HANKO" --repo "$repo" version)
assert_eq "main after merge-back computes from v1.1.0 → 1.1.1" "1.1.1" "$got"
# Tag the merge commit normally:
got=$("$HANKO" --repo "$repo" tag 2>&1)
assert_eq "release tag after merge-back" "v1.1.1" "$got"

# ── S3 — Release branch maintenance ────────────────────────────────────────
# Repo with v1.0.0 on main, then main moves to v2.0.0.
# release/1.0 branch from v1.0.0 takes its own bug-fix commits.
# Hanko should pick the latest *reachable* tag for the release branch (v1.0.0), not v2.0.0.

section "S3 — release/x.y maintenance branch"
repo=$(mkrepo)
commit "$repo" c1
annotated_tag "$repo" v1.0.0
commit "$repo" c2
annotated_tag "$repo" v2.0.0
commit "$repo" c3-main

git -C "$repo" checkout -q -b release/1.0 v1.0.0
commit "$repo" fix-a
commit "$repo" fix-b

assert_eq "release/1.0 HEAD → 1.0.1" "1.0.1" "$("$HANKO" --repo "$repo" version)"

# release/x.y is non-prerelease, so plain `hanko tag` works:
got=$("$HANKO" --repo "$repo" tag 2>&1)
assert_eq "tag on release branch → v1.0.1" "v1.0.1" "$got"

# Main remains independent:
git -C "$repo" checkout -q main
assert_eq "main is still 2.0.1" "2.0.1" "$("$HANKO" --repo "$repo" version)"

# ── S4 — Mixed tag formats ─────────────────────────────────────────────────
# Real repos accumulate tags with inconsistent prefixes over years.
# Confirm hanko parses `v1.0.0`, bare `1.0.1`, and silently ignores non-semver tags.

section "S4 — mixed tag formats"
repo=$(mkrepo)
commit "$repo" c1
annotated_tag "$repo" v1.0.0
commit "$repo" c2
annotated_tag "$repo" "1.0.1" # bare semver
commit "$repo" c3
annotated_tag "$repo" "release-frozen" # non-semver, should be ignored by version parser
commit "$repo" c4

# D-012: hanko passes --match patterns to `git describe`, so non-semver tags like release-frozen are skipped at the source.
# Describe walks back to the most recent semver-shaped tag (bare `1.0.1` here, 2 commits past HEAD).
got=$("$HANKO" --repo "$repo" version)
assert_eq "non-semver tag is skipped; walks back to 1.0.1 → 1.0.2" "1.0.2" "$got"

# Same result even after we delete the rogue tag, by construction:
git -C "$repo" tag -d release-frozen
got=$("$HANKO" --repo "$repo" version)
assert_eq "deleting the rogue tag doesn't change the answer" "1.0.2" "$got"

# ── S5 — Detached HEAD on a tag (CI tag-push event) ────────────────────────
# D-001: hanko emits the tag's version verbatim when detached at a tagged commit.
# Covers the canonical GHA `on: push: tags:` flow.

section "S5 — detached HEAD on a tag (D-001)"
repo=$(mkrepo)
commit "$repo" c1
annotated_tag "$repo" v1.2.3
git -C "$repo" checkout -q v1.2.3

got=$("$HANKO" --repo "$repo" version)
assert_eq "tag-push event → 1.2.3 verbatim" "1.2.3" "$got"

# Even with a prerelease tag, hanko emits it exactly:
commit "$repo" c2
annotated_tag "$repo" v1.2.4-rc.1
git -C "$repo" checkout -q v1.2.4-rc.1
got=$("$HANKO" --repo "$repo" version)
assert_eq "prerelease tag-push event → 1.2.4-rc.1 verbatim" "1.2.4-rc.1" "$got"

# ── S6 — Tag conflict on an unreachable side branch ────────────────────────
# Common in busy repos: feature branches that get tagged but never merged.
# Hanko should detect the conflict at create-time even though `git describe` doesn't see the rogue tag.

section "S6 — conflicting tag on unreachable side branch"
repo=$(mkrepo)
commit "$repo" c1
annotated_tag "$repo" v1.0.0
git -C "$repo" checkout -q -b dead-end v1.0.0
commit "$repo" abandoned
annotated_tag "$repo" v1.0.1
git -C "$repo" checkout -q main
commit "$repo" c2

# hanko on main computes v1.0.1, but the tag exists pointing at dead-end:
set +e
out=$("$HANKO" --repo "$repo" tag 2>&1)
code=$?
set -e
assert_exit "tag refuses conflict" 1 "$code"
assert_contains "error mentions conflict" "does not point at HEAD" "$out"

# ── S7 — Long-running release with newer mainline tags ─────────────────────
# Same as S3 but with extended history: years pass, mainline reaches v3.x, an old release/1.x still takes patches.

section "S7 — release/1.0 maintained while mainline reaches v3.x"
repo=$(mkrepo)
commit "$repo" c1
annotated_tag "$repo" v1.0.0
commit "$repo" c2
annotated_tag "$repo" v1.1.0
commit "$repo" c3
annotated_tag "$repo" v2.0.0
commit "$repo" c4
annotated_tag "$repo" v3.0.0
commit "$repo" c5 # main HEAD is 1 commit past v3.0.0

git -C "$repo" checkout -q -b release/1.0 v1.0.0
commit "$repo" oldfix-1
commit "$repo" oldfix-2

assert_eq "release/1.0 sees v1.0.0 as latest reachable → 1.0.1" "1.0.1" "$("$HANKO" --repo "$repo" version)"
git -C "$repo" checkout -q main
assert_eq "main sees v3.0.0 → 3.0.1" "3.0.1" "$("$HANKO" --repo "$repo" version)"

# ── S8 — End-to-end build pipeline ─────────────────────────────────────────
# A repo with two prior tags, three commits past the latest, contains both a Helm chart and a Go program.
# Run hanko's three stamping commands; build the Go binary and verify it embeds the right values; verify Chart.yaml edit.

section "S8 — end-to-end stamping pipeline against multi-tag history"
repo=$(mkrepo)

# Set up the Go program:
cat >"$repo/go.mod" <<'EOF'
module example.invalid/demo
go 1.24
EOF
cat >"$repo/main.go" <<'EOF'
package main
import "fmt"
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
	builtBy = "nobody"
	note    = "none"
)
func main() {
	fmt.Printf("version=%s\ncommit=%s\ndate=%s\nbuiltBy=%s\nnote=%s\n", version, commit, date, builtBy, note)
}
EOF

# Set up the Helm chart:
mkdir -p "$repo/charts/demo"
cat >"$repo/charts/demo/Chart.yaml" <<'EOF'
apiVersion: v2
name: demo
version: 0.0.0
appVersion: "0.0.0"  # bumped by hanko in CI
EOF

# Declare the helm chart as a stamp-target so `hanko stamp helm` (filter form)
# can find it. Build-time emitters (ldflags, docker tags/labels) don't need
# config — they stay stdout-shaped under `hanko version`.
cat >"$repo/.hanko.yaml" <<'EOF'
stamp-targets:
  - path: charts/demo/Chart.yaml
    format: helm
EOF

git -C "$repo" add -A
GIT_AUTHOR_DATE="2026-01-01T00:00:00Z" GIT_COMMITTER_DATE="2026-01-01T00:00:00Z" git -C "$repo" commit -q -m initial
annotated_tag "$repo" v1.0.0
commit "$repo" "more"
annotated_tag "$repo" v1.1.0
commit "$repo" "post-tag-1"
commit "$repo" "post-tag-2"
commit "$repo" "post-tag-3"

# Expected version: 1.1.1 (D-013: one-time +1 bump, regardless of commit count).
expected_semver="1.1.1"
assert_eq "version on this multi-tag repo" "$expected_semver" "$("$HANKO" --repo "$repo" version)"

# 1. Go ldflags — build the binary and check it embeds the right strings,
# including --var extras whose values need -ldflags quoting.
ldflags=$("$HANKO" --repo "$repo" version go-ldflags --var "builtBy=ci runner 7" --var "note=it's here")
(cd "$repo" && go build -ldflags "$ldflags" -o "$repo/demo" .)
embedded=$("$repo/demo")
assert_contains "embedded version=$expected_semver" "version=$expected_semver" "$embedded"
assert_contains "embedded commit=full sha" "commit=$(git -C "$repo" rev-parse HEAD)" "$embedded"
assert_contains "embedded date=commit date" "date=2026-01-01T00:00:00" "$embedded"
assert_contains "embedded --var with spaces" "builtBy=ci runner 7" "$embedded"
assert_contains "embedded --var with a quote and spaces" "note=it's here" "$embedded"

# 2. Docker tags — untagged mainline gets only its branch-sha ref; the tag-push checkout gets the fan-out.
out=$("$HANKO" --repo "$repo" version docker tags --latest-on-release-tag ghcr.io/example/demo)
short=$(git -C "$repo" rev-parse --short HEAD)
assert_eq "untagged mainline: no unreleased semver refs or :latest" "ghcr.io/example/demo:main-$short" "$out"

git -C "$repo" checkout -q v1.1.0
out=$("$HANKO" --repo "$repo" version docker tags --latest-on-release-tag ghcr.io/example/demo)
expected_tags="ghcr.io/example/demo:1.1.0
ghcr.io/example/demo:1.1
ghcr.io/example/demo:1
ghcr.io/example/demo:latest
ghcr.io/example/demo:detached-$(git -C "$repo" rev-parse --short HEAD)"
assert_eq "docker tag fan-out on the release tag" "$expected_tags" "$out"
git -C "$repo" checkout -q main

# 3. Docker labels — args mode.
out=$("$HANKO" --repo "$repo" version docker labels --source https://example.com/demo --title demo)
assert_contains "version label" "--label org.opencontainers.image.version=$expected_semver" "$out"
assert_contains "created label is commit date" "--label org.opencontainers.image.created=2026-01-01T00:00:00" "$out"

# 4. Helm — apply via the stamp filter (helm engine + stamp-targets entry).
"$HANKO" --repo "$repo" stamp helm >/dev/null
chart_after=$(<"$repo/charts/demo/Chart.yaml")
assert_contains "Chart.yaml has new version" "version: $expected_semver" "$chart_after"
assert_contains "Chart.yaml has quoted appVersion" "appVersion: \"$expected_semver\"" "$chart_after"
assert_contains "Chart.yaml preserves trailing comment" "# bumped by hanko in CI" "$chart_after"

# ── S10 — Refuse on shallow clones ─────────────────────────────────────────
# D-004: a shallow clone is silently miscount-able under git rev-list, so hanko refuses outright.
# Set up a bare remote with two commits and a tag, then clone shallowly.

section "S10 — refuse on shallow clone (D-004)"
src=$(mkrepo)
commit "$src" c1
annotated_tag "$src" v1.0.0
commit "$src" c2
bare=$(mktemp -d)/shallow-src.git
git init -q --bare --initial-branch=main "$bare"
git -C "$src" remote add origin "$bare"
git -C "$src" push -q origin main
git -C "$src" push -q origin --tags

# `git clone --depth` ignores --depth for local-path sources unless we use a file:// URL.
shallow=$(mktemp -d)/shallow-clone
git clone -q --depth 1 --branch main "file://$bare" "$shallow"

set +e
out=$("$HANKO" --repo "$shallow" version 2>&1)
code=$?
set -e
assert_exit "version refuses on shallow" 1 "$code"
assert_contains "error names the problem" "shallow" "$out"
assert_contains "error hints at the fix" "fetch-depth" "$out"

# Deepen the clone; hanko should now compute fine.
git -C "$shallow" fetch -q --unshallow
got=$("$HANKO" --repo "$shallow" version)
assert_eq "after --unshallow, hanko computes" "1.0.1" "$got"

# ── S9 — Push to a bare remote ─────────────────────────────────────────────
# Verifies the actual --push path, which smoke tests skip.
# Bare remote in a tmp dir; push the new tag; reclone to confirm.

section "S9 — hanko tag --push against a bare remote"
repo=$(mkrepo)
bare=$(mktemp -d)/origin.git
git init -q --bare "$bare"
git -C "$repo" remote add origin "$bare"

commit "$repo" c1
annotated_tag "$repo" v1.0.0
commit "$repo" c2
git -C "$repo" push -q origin main

got=$("$HANKO" --repo "$repo" tag --push)
assert_eq "hanko tag --push creates v1.0.1" "v1.0.1" "$got"

# Reclone and verify the tag landed:
reclone=$(mktemp -d)/reclone
git clone -q "$bare" "$reclone"
got=$(git -C "$reclone" tag -l)
assert_contains "bare remote has v1.0.1" "v1.0.1" "$got"

# Idempotent: rerun --push on the same HEAD should no-op (already at tag).
got=$("$HANKO" --repo "$repo" tag --push)
assert_eq "rerun --push is idempotent" "v1.0.1" "$got"

# A tag that is at HEAD but never reached the remote (failed push, or made without --push) is pushed by the rerun.
late=$(mkrepo)
late_bare=$(mktemp -d)/origin.git
git init -q --bare "$late_bare"
git -C "$late" remote add origin "$late_bare"
commit "$late" c1
annotated_tag "$late" v1.0.0
commit "$late" c2
git -C "$late" push -q origin main v1.0.0
got=$("$HANKO" --repo "$late" tag)
assert_eq "plain hanko tag creates v1.0.1 locally" "v1.0.1" "$got"
assert_eq "remote does not have v1.0.1 yet" "" "$(git -C "$late_bare" tag -l v1.0.1)"
got=$("$HANKO" --repo "$late" tag --push --dry-run)
assert_contains "tag --push --dry-run reports the pending push" "would push v1.0.1 to origin" "$got"
assert_eq "dry-run pushed nothing" "" "$(git -C "$late_bare" tag -l v1.0.1)"
got=$("$HANKO" --repo "$late" tag --push 2>/dev/null)
assert_eq "tag --push on an already-tagged HEAD prints the tag" "v1.0.1" "$got"
assert_eq "remote now has v1.0.1 at HEAD" "$(git -C "$late" rev-parse HEAD)" "$(git -C "$late_bare" rev-list -n1 v1.0.1)"

# ── S11 — Releasing from a clone that's missing the remote's tags ──────────
# A tagless CI checkout (or a stale clone) would compute an already-released version; tag --push and seal fetch tags first.

section "S11 — tag --push / seal fetch remote tags before computing"
git -C "$repo" push -q origin v1.0.0
tagless_clone() {
	local dir
	dir=$(mktemp -d)/clone
	git clone -q -b main "$bare" "$dir"
	git -C "$dir" config user.email t@e.invalid
	git -C "$dir" config user.name t
	git -C "$dir" config commit.gpgsign false
	git -C "$dir" config tag.gpgsign false
	git -C "$dir" tag -d v1.0.1 >/dev/null
	printf "%s" "$dir"
}

stale=$(tagless_clone)
commit "$stale" c3
assert_eq "without the fetch, the clone computes the released 1.0.1" "1.0.1" "$("$HANKO" --repo "$stale" version)"

got=$("$HANKO" --repo "$stale" tag --push --dry-run)
assert_contains "tag --push fetches v1.0.1 and computes v1.0.2" "would create annotated tag v1.0.2" "$got"

git -C "$stale" tag -d v1.0.1 >/dev/null
got=$("$HANKO" --repo "$stale" seal --dry-run)
assert_contains "seal fetches v1.0.1 and plans v1.0.2" "tag name:       v1.0.2" "$got"

# A local tag that disagrees with the remote's must not be silently moved.
diverged=$(tagless_clone)
commit "$diverged" c3
git -C "$diverged" tag -a v1.0.1 -m "local v1.0.1"
set +e
got=$("$HANKO" --repo "$diverged" tag --push 2>&1)
code=$?
set -e
assert_exit "tag --push refuses when a local tag conflicts with the remote's" 1 "$code"
assert_contains "error names the fetch" "fetch tags from origin" "$got"
assert_eq "local tag left in place" "$(git -C "$diverged" rev-parse HEAD)" "$(git -C "$diverged" rev-list -n1 v1.0.1)"

# ── S12 — seal: a release whose push failed is still published later ───────
# D-024/D-025: the push fails, work continues, and a later seal must not leave the release tag stranded locally.

section "S12 — seal publishes a release tag stranded by a failed push"
repo=$(mkrepo)
bare=$(mktemp -d)/origin.git
git init -q --bare "$bare"
git -C "$repo" remote add origin "$bare"
# Only feat:/fix: commits release here, so a chore: commit after the release computes the same tag.
cat >"$repo/.hanko.yaml" <<'YAML'
branches:
  - name: all
    regex: .*
    is-mainline: true
    increment: none
    label: ""
YAML
git -C "$repo" add .hanko.yaml
commit "$repo" "c1"
annotated_tag "$repo" v1.0.0
git -C "$repo" push -q origin main v1.0.0
commit "$repo" "fix: a bug"

printf '#!/bin/sh\necho origin says no >&2\nexit 1\n' >"$bare/hooks/pre-receive"
chmod +x "$bare/hooks/pre-receive"
set +e
got=$("$HANKO" --repo "$repo" seal 2>&1)
code=$?
set -e
assert_exit "seal fails when origin rejects the push" 1 "$code"
assert_eq "v1.0.1 exists locally" "v1.0.1" "$(git -C "$repo" tag -l v1.0.1)"
assert_eq "origin does not have v1.0.1" "" "$(git -C "$bare" tag -l v1.0.1)"

commit "$repo" "chore: tidy"
set +e
got=$("$HANKO" --repo "$repo" seal 2>&1)
code=$?
set -e
assert_exit "seal still fails, not 'no release needed', while v1.0.1 is unpublished" 1 "$code"
got=$("$HANKO" --repo "$repo" seal --dry-run)
assert_contains "dry-run names the unpublished tag" "latest release tag v1.0.1 is not on origin" "$got"

rm "$bare/hooks/pre-receive"
got=$("$HANKO" --repo "$repo" seal 2>/dev/null)
assert_eq "seal publishes v1.0.1 once origin accepts" "v1.0.1" "$got"
assert_eq "origin has v1.0.1 at the release commit" "$(git -C "$repo" rev-list -n1 v1.0.1)" "$(git -C "$bare" rev-list -n1 v1.0.1)"
assert_eq "origin's main is at HEAD" "$(git -C "$repo" rev-parse HEAD)" "$(git -C "$bare" rev-parse main)"
got=$("$HANKO" --repo "$repo" seal)
assert_contains "then seal is a no-op" "no release needed" "$got"

# ── summary ────────────────────────────────────────────────────────────────

printf "\n%d passed, %d failed\n" "$pass" "$fail"
if ((fail > 0)); then
	printf "failed tests:\n"
	for n in "${fail_names[@]}"; do printf "  - %s\n" "$n"; done
	exit 1
fi
