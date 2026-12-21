# Design decisions log

Running list of design questions surfaced during implementation.
Each entry is either **decided** (with the chosen path and rationale) or **open** (waiting on a critical-mass review).
Add to this as you go; revisit collectively rather than litigating each one in isolation.

## Decided

- **D-001 — Detached HEAD at a tag emits the tag verbatim. No `--source` flag.**
  Canonical case: GHA `on: push: tags:` workflow checks out the tag ref, leaving HEAD detached.
  `version.Compute` now special-cases `Detached && LatestTag != "" && CommitsSinceTag == 0` and emits the tag's version exactly (preserving prerelease and build metadata; appending `.dirty` if dirty).
  Other detached states (random SHA, not at a tag) still get the honest `<base>-detached.<n>` fallback.
  **Why no flag.** Every other GHA trigger has a real branch; the tag-push case has a tag at HEAD; nothing else needed the override.

- **D-003 — Branch sanitisation rule.**
  Lowercase, replace runs of non-alphanumerics with a single `-`, trim leading / trailing `-`, empty fallback `"branch"`.
  Implemented in `version.sanitizeBranch`.
  Mirrors GitVersion well enough for tag-portable pre-release labels.

- **D-004 — Refuse on shallow clones. No opt-out flag, and no opt-out config key.**
  `git rev-list --count` is wrong on shallow, so any computed version would be wrong; "warn but continue" was the worst of both options.
  `cmd/resolve.go` guards every command path with `ErrShallow` if `info.Shallow` is true.
  Error message points to `fetch-depth: 0` (CI) or `git fetch --unshallow` (local).
  The `.hanko.yaml` sketch once proposed `on-shallow: refuse|warn|ignore`; it was parsed and validated but never consulted, so `warn` silently still refused.
  It was removed rather than honoured: `warn` and `ignore` would only add ways to ship a miscounted version.
  A leftover `on-shallow:` key is now an unknown-key error, so nobody believes they opted out.

- **D-005 — Empty repo / no commits.**
  `gitinfo.Read` returns `ErrNoCommits` when a git repo exists but has no commits.
  Caller surfaces this via cobra error path.

- **D-006 — `--format gha` field names match cicd contract.**
  `full`, `major`, `minor`, `patch`, `major-minor`, `short-sha`, `is-prerelease`, `branch`.
  Lowercase-dashed for GHA; internal `Version` keeps `CamelCase`.
  **Frozen** — changing these breaks the cicd swap.

- **D-007 — No env auto-detection.**
  `--format gha` is the only path that emits GHA-shaped output.
  CLI behavior stays independent of environment.

- **D-008 — Tag fan-out lives in hanko.**
  `version docker tags` owns the `<full> / <major>.<minor> / <major> / :latest` policy.
  Resolved in M3; cicd's `compute-image-tags` composite becomes deletable.

- **D-020 — `:latest` on a tag-push is opt-in via `--latest-on-release-tag`; `--semver-tags=false` keeps only the branch-sha ref.**
  Surfaced by kestrel's docker publish (`docs/notes-kestrel-docker.md`): a `push: tags:` release job checks out a detached HEAD, so the D-001 path emits the right *version* but `BranchName` is the `"detached"` sentinel, and `--latest-on-default-branch` (D-009: main/master only) can never move `:latest` — the one place you most want it.
  Fix: `Version.AtReleaseTag` (set in the D-001 path) records "HEAD is a release tag". `version docker tags --latest-on-release-tag` (default **false**) makes such a build `:latest`-eligible, still guarded by non-prerelease.
  **Why opt-in, not automatic.** Matches the emitters' "build script says exactly what it injects" stance (D-018) and avoids the maintenance-branch footgun (tagging an old `v1.x` after `v2.0` shipped would clobber `:latest`). We deliberately did **not** gate on `git merge-base --is-ancestor` reachability — that would force the pure-function emitter to take a git dependency; an explicit per-job flag is the simpler contract. Reachability-gating stays parked if a concrete need shows up.
  **Why a separate flag, not broadening `--latest-on-default-branch`.** Two independent triggers (mainline HEAD vs. a release tag) stay independently controllable, and existing callers see no behaviour change.
  Also added `--semver-tags` (default true): `--semver-tags=false` suppresses the `<full>/<major.minor>/<major>/:latest` fan-out and keeps only `<branch>-<sha>` (plus `--extra`s) — the natural shape for non-release "edge" publishing (`main-abc1234` on every mainline commit, semver refs only on release tags), the inverse of the existing `--branch-sha-tag=false`.

- **D-021 — Nix-built images can't consume `version docker labels`; bake labels from the sealed `version` instead.**
  `dockerTools.buildLayeredImage` has no `docker build` step to receive `--label` args, and the nix sandbox can't run hanko anyway.
  Not a code change — a documented caveat (README emitter notes) so the next nix consumer doesn't hunt for a stamp target that can't exist. Flagged by kestrel, which bakes OCI labels into the flake from the hanko-sealed `version` variable.

- **D-022 — Docker semver refs only for releases; `:latest` decoupled from `--semver-tags` and off by default.**
  Surfaced by taiga-backend's CI: after `v0.1.0`, every master push published `:0.1.1` / `:0.2.0`, moved `:0.2` / `:0`, and moved `:latest` — none of those versions released.
  Root cause: mainline (`label: ""`) computes the *next* version release-shaped (no pre-release suffix), and `computeDockerTags` only checked `IsPreRelease`, so a release-shaped version was treated as a published one.
  Fix: the `<full>` / `<major>.<minor>` / `<major>` fan-out requires `AtReleaseTag`; an untagged mainline build gets only `<branch>-<sha>`. Prereleases keep their unique `<full>` ref.
  `:latest` moved out of the `if semverTags` block (resolves the socq parking-lot entry: edge = `--semver-tags=false --latest-on-default-branch`, no `--extra latest`), still guarded by non-prerelease.
  `--latest-on-default-branch` now defaults to **false** — with it on, `--latest-on-release-tag` could never mean "release-only `:latest`". Both triggers are opt-in, per D-020's "build script says what it injects".
  `hanko version` is unchanged: seal relies on mainline computing the release-shaped next version (`seal.refuse-prerelease`); only the emitter stopped treating it as already published.
  No opt-in for the old "mainline is always the next release" publishing; add one if a caller turns out to want it.
  **Breaking:** callers relying on the default mainline `:latest` must pass `--latest-on-default-branch`.

- **D-023 — `tag --push` and `seal` (with a push remote) fetch remote tags before computing.**
  A tagless CI checkout or a stale clone computes a version someone already released, and would try to tag and push it.
  Fetch uses a non-forced `refs/tags/*:refs/tags/*` refspec: a local tag that disagrees with the remote's fails the release instead of being moved. Seal re-reads git info after the fetch so the version and tag-exists checks see the new tags.
  Runs on `--dry-run` too, so the plan names the tag a real run would create. Local-only `hanko tag` (no `--push`) and `hanko version` don't touch the network.

- **D-024 — Re-running `seal` after a failed push finishes the push.**
  A push failure left the release commit and tag local; the re-run computed the same tag, took the "no release needed" exit, and returned 0 with nothing published.
  Now, when the computed tag is at HEAD and `git ls-remote` shows any of the remote's push URLs doesn't have it (push URLs, not the fetch URL: they can differ, and a multi-`pushurl` push can land on some and not others), seal runs the same `git push --atomic <remote> <branch> <tag>` as a normal run (`--dry-run` only reports it).
  `push-remote: ""` and a remote that already has the tag stay a no-op.
  Originally only the tag-at-HEAD case; D-025 extends it to a tag behind HEAD.
  A tag made by a local-only `hanko tag` and then sealed takes this path too; pushing it is what `push-remote:` asks for.

- **D-025 — `seal` publishes the latest release tag whenever the push remote lacks it, not only when it sits at HEAD.**
  D-024 left a gap: after a failed push, one more commit moves HEAD off the tag.
  If that commit calls for no release, seal said "no release needed" and exited 0; if it does, seal pushed the new tag and the previous release stayed local for good (`git push` carries the commits, never the tag).
  Now seal asks every push URL of `push-remote:` for the latest reachable release tag (the base the version is computed from) on every run.
  If any lacks it: on the no-release path seal runs `git push --atomic <remote> <branch> <tag>` instead of reporting "no release needed"; on the release path the tag joins the new release's atomic push.
  `--dry-run` reports either, and a rejected push is a non-zero exit, so an unpublished release is never a silent success.
  **Push rather than refuse**: the tag is reachable from the branch seal pushes anyway, D-023's fetch has already ruled out a conflicting remote tag of that name, and a refusal would only tell the user to type the push seal can do.
  That includes a base tag that was never pushed on purpose (local `hanko tag`, a remote added later): `push-remote:` means releases live there, and a version computed from a tag the remote can't see is the inconsistency worth fixing.
  Costs one `git ls-remote` per push URL per run.
  **Not covered**: only the latest reachable tag is checked, so an unpublished tag older than that stays local; `push-remote: ""` checks nothing.

- **D-027 — Keep shelling out to `git` for v1; no go-git.**
  ROADMAP M1 deferred this until ~10 git calls per invocation. `hanko version` is there now: one `gitinfo.Read` pass spawns exactly 10 git processes (`rev-parse` ×5, `describe`, `rev-list --count`, `status --porcelain`, `log -1`, `log <tag>..HEAD`), and nothing else in the command calls git.
  Cost: `just bench` on the 10k-commit synthetic repo gives 46–51ms median and 52–83ms p95 per whole run, spawns included (range of per-pass values over nine 200-run passes, AMD Ryzen 7 8840HS under WSL2, 2026-12-19; see ROADMAP M7). The median is about half the < 100ms M7 budget, and even the worst p95 tail stays under it.
  **Why not go-git.** It would add a large dependency tree to a tool with three direct dependencies (cobra, yaml.v3, xdg), plus a second git implementation whose behaviour on shallow clones, linked worktrees and in-progress operations would need re-verifying against real git. That buys nothing measurable at these numbers.
  Already cached in-process: `Read` collects the `<tag>..HEAD` commits for the bump strategy in the same pass, so no caller re-runs git for them.
  Revisit only if `just bench` shows the budget at risk.

- **D-028 — `dockerfile-labels` is a build-time stamp target; `seal` skips it.**
  The engine writes `revision` (HEAD's SHA) and `created` (HEAD's commit date) alongside `version`.
  Under seal, HEAD at stamp time is the release commit's parent, so a committed Dockerfile would name the wrong commit — and no commit can contain its own SHA.
  Stamping only `version` under seal was rejected: it leaves `revision` / `created` stale next to a fresh version, a quieter lie.
  Refusing a config with such a target was rejected too: the target has to live in `stamp-targets:` for `hanko stamp dockerfile-labels` to find it.
  So `stamper.FormatRecordsCommit` marks the format, seal skips those targets with a note on stderr (and in `--dry-run`), and the build job runs `hanko stamp dockerfile-labels` before `docker build`.
  The engine edits, never inserts: a missing label is an error, since where to add one (which stage, which `LABEL`) is a guess.
  It also refuses a value that references a build variable, because the user wired that label to `--build-arg` and a literal would silently cut that wire.
  To carry more than one value, `stamper.Stamp` takes a `Target` (format, keys, static labels) and `Values` (version, revision, created) instead of a single version string.

- **D-009 — Hardcode main/master as the only mainline branches. No `--default-branch` flag.**
  Org policy: `main` is the canonical name; `master` is kept for legacy.
  Anything else (`develop`, `trunk`, …) is outside hanko's convention and gets feature-branch treatment.
  Repos that disagree should rename, or wait for `.hanko.yaml` to grow a `mainline-branches` key.

- **D-011 — `hanko tag` refuses computed pre-release versions. One narrow escape hatch: `--initial <version>` for the first release.**
  Pre-release versions live on feature / hotfix branches; the canonical release tag happens after merge to mainline.
  Refusing computed pre-releases eliminates the non-idempotent re-tag case (the second run would compute a different tag based on the first run's tag).
  **The exception**: a fresh repo with no tag has nowhere to bootstrap from — every commit computes a pre-release and `hanko tag` would loop on its own rule.
  `--initial <version>` resolves this: it takes the value **verbatim** (caller picks `v0.1.0` vs `0.1.0`, sidestepping D-002 for the bootstrap case), refuses if any semver-shaped tag already exists, and otherwise creates the tag and optionally pushes.
  After the bootstrap tag exists, normal computation takes over — `--initial` is unusable a second time.
  Anyone with a hard need to mark a hotfix iteration still uses `git tag` by hand.

- **D-002 — Tag prefix policy: follow the existing repo's convention.**
  Read side accepts both `v1.2.3` and `1.2.3` (via `v?` in the tag regex).
  Write side (`hanko tag`) detects the prefix from `info.LatestTag` and mirrors it: latest tag starts with `v` → new tag uses `v`; bare → bare.
  Bootstrap is handled by `--initial <version>` taking the value verbatim (see D-011).
  Mixed-shape repos get latest-wins, which is "weird but predictable" — mixed-shape repos should pick one shape.
  More exotic prefixes (`release-1.2.3`, `<pkg>-v1.2.3`) are out of scope until `.hanko.yaml` lands.

- **D-014 — Conventional Commits parsing lives inside hanko.**
  Hanko owns the bump *direction*, not just the magnitude (D-013).
  The natural input to that decision is the commit subjects between the latest tag and HEAD, which hanko already has access to via its `gitinfo` package.
  Delegating to `git-cliff` / `release-please` / `semantic-release` was considered and rejected: those tools generate changelogs and ship PRs (different jobs), each opinionated about its own templating, and forcing hanko users to run two tools to answer one identity query ("what does this commit call itself") is poor ergonomics.
  The parser is small (~50 LOC, one regex), well-defined by the Conventional Commits spec, and inlines into the same `Compute` call path that handles the rest of the version computation.
  Out of scope for v1: changelog generation, commit-message linting, scope-based bump overrides — all defer to specialised tools downstream of hanko.
  Manual override: `hanko version --bump <direction>` short-circuits the strategy for the case "I broke the API but my commits don't say so."

- **D-013 — Mainline bumps patch by 1, not by commit count.**
  GitVersion's `mode: ContinuousDeployment` heritage was `patch = base.patch + commits-since-tag`.
  Killed for several reasons:
  (1) the number is content-free — `1.2.3 → 1.2.8` doesn't mean "5 fixes shipped," it means "5 commits happened" (some likely refactors, docs, or features that should have been minor);
  (2) it contradicts SemVer's PATCH-is-for-bug-fixes contract;
  (3) the commit count already lives in build metadata (`+5.abc1234`), so `patch += n` is a redundant restatement;
  (4) it makes `hanko version` a state-machine step (version drifts forward as commits land) rather than the identity query we've designed for elsewhere;
  (5) forgetting to tag balloons the patch number to absurd values.
  Replaced with a one-time bump per `increment` rule (`patch` → +1), gated on `n > 0` for mainline so commits at the tag emit the tag verbatim.
  Pre-release branches were already bumping +1 — no change there.
  Counter remains visible in `FullSemVer`'s build metadata.
  Side effect: `mode: continuous-delivery` config key is removed; it had no effect, since the +n behaviour it named is gone.
  Future bump strategies (conventional commits, manual override) will choose the *direction* of the +1 bump, not its magnitude.

- **D-017 — Refuse on long-running git operations in progress.**
  `merge`, `rebase`, `cherry-pick`, `revert`, `bisect` mid-flight all leave HEAD in a transient state that doesn't represent a real release candidate.
  Continuing through any of them produces a confusing version — same bug class D-004 prevents for shallow clones.
  Detection is path-based: `MERGE_HEAD` / `rebase-merge/` / `rebase-apply/` / `CHERRY_PICK_HEAD` / `REVERT_HEAD` / `BISECT_LOG` inside the `.git` dir (worktree-aware via `git rev-parse --git-dir`).
  No config knob — refusing is the only honest answer.
  If a user genuinely needs to compute a version mid-operation, the right answer is `git <op> --abort` (or `--continue`), not a `--force` flag.

- **D-016 — Conventional Commits is the default `bump-strategy`.**
  Repos that follow the spec get free bump-direction hints; repos that don't see no behaviour change.
  The parser returns `bump.None` on non-conforming commit subjects, and that falls through to the branch policy's declared `increment` — so a repo whose `<latest-tag>..HEAD` is all "fix typo", "wip", or other free-form messages computes exactly what it computed before (mainline → `patch+=1`, etc.).
  The new default flips the value-add for users who already write `feat:` / `fix:` / `feat!:` commits — they don't need to set anything in `.hanko.yaml`.
  Opt out per repo with `bump-strategy: fixed`, or per branch with `branches[].bump-strategy: fixed` (useful for hotfix branches that should always bump patch regardless of commit-message hints).

- **D-015 — the `nix` engine rewrites every `version = "X";` line sharing the current value.**
  Surfaced by kestrel (first real consumer): its `flake.nix` exposes both `kest` and `kestci` derivations, each a `buildGoApplication` with its own `version = "..."`.
  First-match-wins silently left the second derivation on the previous release's version.
  **Rule chosen**:
  - Find every `version = "X";` line in the file.
  - If all share the same value → rewrite all of them.
  - If any diverge → refuse, with an error pointing at the shared-`let` pattern.
  No nix AST parsing — the rule is purely line-based, matched on the current value.
  This handles both shapes naturally: hoisted-via-`let` (one match, the binding; the `inherit version` references need no rewriting) and per-derivation-inline (N matches with one value).
  **Known false-positive surface**: a genuinely unrelated `version = "X";` line (e.g., a vendored dependency override that happens to be pinned at the same version) gets rewritten too.
  Documented as an assumption in `docs/hanko-yaml.md`; the divergence-refusal protects against the obvious bad shape.
  Independent-versions case (one flake, distinct products) deferred — reopen when a second consumer needs it; config-driven `nix.version-attrs` is the obvious shape if/when that demand surfaces.

- **D-012 — `git describe` filters to semver-shaped tags via `--match` patterns.**
  Two patterns passed: `v[0-9]*.[0-9]*.[0-9]*` and `[0-9]*.[0-9]*.[0-9]*`.
  Non-semver marker tags like `release-frozen` are skipped at the source.
  If no semver-shaped tag is reachable, describe returns empty and hanko's existing "no-tag fallback" fires correctly.

## M3 implicit decisions worth flagging

- **D-018 — Build-time emitters live under `version`; release-time edits live under `stamp`.**
  `version go-ldflags`, `version docker tags`, `version docker labels` are pure functions of the computed version that print to stdout for splicing into build commands.
  `stamp` is the file-mutating verb, driven exclusively by `stamp-targets:` in `.hanko.yaml`; `stamp <format>` is a positional filter on those targets.
  No config layer for the emitters — flags-with-defaults only, so build scripts say at the call site exactly what they inject.
  Removed in this split: `stamp go-ldflags`, `stamp docker tags`, `stamp docker labels` (now `version …`), the standalone `stamp helm <chart-dir>` and `stamp nix [flake-file]` modes (now require a `stamp-targets:` entry), and `stamp docker labels --output=file --file=PATH` (was generate-shaped, not patch-shaped; user redirects `hanko version docker labels` instead).
- **D-019 — `helm` is its own stamper engine, not a configuration of `yaml`.**
  `format: helm` is shorthand for "Chart.yaml shape: fixed top-level `version` + `appVersion`, `appVersion` rewritten quoted even if it was bare." The generic `yaml` engine is still available for callers who want explicit `keys:` and don't want the appVersion quoting policy.
- **Helm Chart.yaml edit is line-based, not yaml-roundtripped.**
  Mirror comments, key order, and incidental whitespace verbatim.
  Trade-off: `version` and `appVersion` must be top-level scalars on their own lines (Helm's canonical shape).
  Anything more elaborate gets a clear refusal rather than a guess.
  yaml.v3 was added to go.mod but the editor doesn't use it; we kept the dep because the helm subcommand may grow more checks.
  _Reconsider whether to drop yaml.v3 if it stays unused through M4._
- **`version docker labels --source` and `--title` are caller-supplied**, not auto-derived.
  We don't know the project's source URL or human-friendly title from git alone, and guessing produces garbage (`origin/.../...` vs `github.com/...` etc.).
  Callers either pass them or accept their absence in the labels.
- **`version go-ldflags` stamps three fixed vars** (`version`, `commit`, `date`) on a configurable package.
- **D-026 — `go-ldflags --var name=value` is validated, quoted, and order-independent.**
  Extras land on the same `--package` as the built-ins; `name` must be a Go identifier (not a keyword), since `-X` silently ignores a symbol that doesn't exist and a typo'd name would ship an unstamped binary without complaint.
  No qualified `pkg.name` form: one package per invocation keeps "where did this land" answerable, and nothing needs cross-package stamping yet.
  Duplicates are an error, including reuse of a built-in (`--var version=…`): the linker takes the last `-X` for a symbol, so a repeat is always either a mistake or a silent override of hanko's computed value.
  Values are literal (everything after the first `=`, so `a=b` stays intact); no `{semver}`-style template expansion — the shell already composes values at the call site, which D-018 wants visible anyway.
  Quoting targets the go command's `-ldflags` splitter (`cmd/internal/quoted.Split`), not a shell: `$(…)` inside double quotes is not re-split by the shell, so what matters is that go splits the line back into `-X` / `pkg.name=value` pairs.
  That splitter has no escapes — a field that *starts* with `'` or `"` runs to the matching quote — so a field with spaces or tabs is wrapped in whichever quote it doesn't contain, and one containing whitespace plus both quote kinds (or any control character, newline included) is refused rather than emitted mangled.
  The flag is `StringArray`, not `StringSlice`, so commas in values survive.
  Output: built-ins in fixed order, then extras sorted by name, so the same set of flags gives byte-identical ldflags whatever order a build script lists them in.
  `hanko.lib.mkGoLdflags` (nix) is unchanged — it returns a list, so it has no quoting problem of its own, and no consumer has asked for extras there.
- **Recurring test trap (worth its own callout):** `git describe` and `git rev-list --count <tag>..HEAD` are *reachable*-only.
  A feature branch sees its parent's commits in the count.
  Don't write test expectations that imagine branch-local commit counts; verify with `git rev-list --count` against the same setup.

## M2 implicit decisions worth flagging

- **Idempotency wins over dirty-refusal.**
  If the requested tag is already on HEAD, `hanko tag` exits 0 even with a dirty worktree.
  Rationale: the desired side effect already exists; refusing serves no one.
  Surfaced by the smoke tests (then `test/smoke/smoke.sh`) early — left in deliberately.
- **`--push` on a tag already at HEAD still pushes it if the remote lacks it.**
  "Already at HEAD" means there is nothing to create, not that there is nothing to push: an earlier `tag --push` whose push failed, or a plain `hanko tag`, leaves the tag local.
  The re-run asks every push URL of `--remote` (same check as D-024) and pushes the tag when any lacks it; `--dry-run` only reports it.
  Without `--push`, or once the remote has the tag, the re-run just echoes the tag as before.
- **`--push` pushes only the computed tag**, not all tags.
  cicd's `tag.yml` uses `git push --tags` (push everything) for simplicity.
  Hanko's scoped push is strictly safer; flag this as a behaviour diff when migrating that workflow.
- **Annotated tags, not lightweight.**
  cicd's `tag.yml` uses `git tag $NEW` (lightweight) for historical reasons.
  Annotated tags carry author / date / message — strictly better for release artifacts.
  Migration users will see a one-time difference if they query tag metadata.

## M1 implicit decisions worth flagging

- **No-tag base is always a pre-release**, even on mainline.
  Rationale: surface "you forgot to tag" loudly.
  Output: `0.1.0-main.<n>+...`.
  Open to reversing if the noise is unwanted.
- **Hotfix policy bumps patch by 1 unconditionally**, ignoring commit count.
  ROADMAP wording was `<major>.<minor>.<patch+1>-hotfix.<n>` so `<n>` is the pre-release counter, not the patch bump.
  Confirm matches intent.
- **Dirty appends to build-metadata** (`+0.abc1234.dirty`) rather than pre-release.
  Build metadata doesn't affect semver ordering — feels right.

## Open

### Workflow shape on ephemeral self-hosted runners

- **D-010 — Re-derive in each job, don't thread outputs across jobs.**
  GitVersion's typical pattern is "compute once, pipe `outputs.semver` through `needs.*` to every downstream job", because invocation is expensive (.NET startup + tool install per job).
  Hanko inverts this: invocation is ~10ms, so every job that needs the version just runs `hanko version` again from its own checkout.
  Benefits:
  (a) no string-quoting hazards across job boundaries,
  (b) each job is independently reproducible from git state,
  (c) the runner can be wiped between jobs and nothing is lost.
  Where job-splitting is still appropriate: **by permission boundary**, not by intermediate value.
  Document in `examples/migrations/`.
  _Not strictly a "decision" — more an articulated principle that future workflow design should respect._

### Future / parking lot

- **Stamp-without-pre-existing-tag — revisit.**
  User flagged discomfort with the helm engine happily writing a prerelease version (e.g. `1.0.0-feature-foo.3`) to Chart.yaml when no tag has been created for that version.
  Today this is intentional: the CI flow is stamp-first then tag-last, so stamp can't require a pre-existing tag.
  But there may be a future "release pipeline" mode where stamp commands opt into requiring HEAD to be at a release tag.
  Park here; revisit if a concrete use case shows up.

### Edge cases worth covering in flows / smoke

- Branch name with slashes, uppercase, underscores. *(covered: S4 sanitisation cases)*
- Tag with extra suffix (`v1.2.3-rc.1`). *(covered: S5 prerelease tag-push)*
- Tag with build metadata (`v1.2.3+something`). *(parser handles it; no flow case yet)*
- Multiple tags on same commit. *(no case yet)*
- Tag with no `v` prefix (`1.2.3`). *(covered: S4 mixed formats)*
