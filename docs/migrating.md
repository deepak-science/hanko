# Migrating from GitVersion

How to replace a GitVersion step with hanko: which output to read instead of which variable, which `.hanko.yaml` key replaces which `GitVersion.yml` key, and where the computed versions will differ.
Workflow-level before/after examples (cicd's `build-package.yml`, `autotag.yml`) live in [`examples/migrations/`](../examples/migrations/README.md); this page is the reference they lean on.

GitVersion names below are GitVersion 5 and 6 names.
GitVersion's own [BREAKING_CHANGES.md](https://github.com/GitTools/GitVersion/blob/main/BREAKING_CHANGES.md) lists what moved between its majors (and what its unreleased v7 renames again).

## Quick swap

GitVersion on GitHub Actions:

```yaml
- uses: actions/checkout@v4
  with: { fetch-depth: 0 }
- uses: gittools/actions/gitversion/setup@v1
- id: gitversion
  uses: gittools/actions/gitversion/execute@v1
- run: echo "${{ steps.gitversion.outputs.semVer }}"
```

hanko (the binary is expected on `PATH`, e.g. baked into the runner image):

```yaml
- uses: actions/checkout@v4
  with: { fetch-depth: 0 }      # still required: hanko refuses shallow clones
- id: version
  run: hanko version --format gha >> "$GITHUB_OUTPUT"
- run: echo "${{ steps.version.outputs.full }}"
```

Note the name: hanko's GHA output `full` is the **SemVer** (`1.2.4-rc.1`), not the FullSemVer.
The `--format gha` names (`full`, `major`, `minor`, `patch`, `major-minor`, `short-sha`, `is-prerelease`, `branch`) are frozen to match cicd's `resolve-version` contract (D-006), not GitVersion's.
For anything else, write the output yourself, e.g. `echo "full-semver=$(hanko version --format full)" >> "$GITHUB_OUTPUT"`.

Re-run `hanko version` in each job that needs the version instead of threading outputs through `needs.*` (D-010); it takes milliseconds.

## Output variables

hanko has four machine-readable shapes: `--format semver` / `--format full` (one string), `--format json` (camelCase keys), `--format env` (`HANKO_*` lines), and `--format gha` (cicd's dashed names).
`hanko seal` templates (`commit-message:`, `pre-commit:`) take the `{placeholder}` set listed in [hanko-yaml.md](./hanko-yaml.md#template-variables).

| GitVersion | hanko | Notes |
| ---------- | ----- | ----- |
| `Major`, `Minor`, `Patch` | json `major` / `minor` / `patch`; env `HANKO_MAJOR` …; gha `major` / `minor` / `patch`; `{major}` … | Same meaning. |
| `MajorMinorPatch` | none as one field | Compose it: `{major}.{minor}.{patch}`, or `jq -r '"\(.major).\(.minor).\(.patch)"'`. It equals `semVer` whenever the version is not a pre-release. |
| `SemVer` | `--format semver` (the default); json `semVer`; `HANKO_SEMVER`; gha `full`; `{semver}` | |
| `FullSemVer` | `--format full`; json `fullSemVer`; `HANKO_FULL_SEMVER`; `{full}` | No gha output. Build metadata is `<commits>.<short-sha>`, not just the commit count: see [build metadata](#build-metadata). |
| `InformationalVersion` | none | `fullSemVer` is the closest; append `.Branch.…Sha.…` yourself if a consumer parses GitVersion's shape. |
| `PreReleaseTag` | json `preRelease` | Omitted from the JSON when empty, so use `jq -r '.preRelease // ""'`. |
| `PreReleaseTagWithDash` | none | `-` + `preRelease`, when non-empty. |
| `PreReleaseLabel`, `PreReleaseNumber` | none | Split `preRelease` at its last `.`: `feature-foo.3` → `feature-foo`, `3`. Not true of a pre-release taken verbatim from a tag (`rc.1` is fine, `beta` has no number). |
| `BuildMetaData` | none as a number | The first dot-separated segment of json `buildMetadata` is the commit count, except at a tag-push checkout, where `buildMetadata` is whatever the tag carried (usually nothing). |
| `CommitsSinceVersionSource` | same as above | Counted from the latest reachable tag; hanko has no other "version source". |
| `FullBuildMetaData` | json `buildMetadata` | Different contents; see [build metadata](#build-metadata). |
| `BranchName` | json `branchName`; `HANKO_BRANCH` | Raw branch name, or `detached`. |
| `EscapedBranchName` | gha `branch`; `{branch}` | hanko lowercases as well as replacing non-alphanumerics with `-` (D-003), so mixed-case branch names differ. |
| `Sha` | json `sha`; `HANKO_SHA` | |
| `ShortSha` | json `shortSha`; `HANKO_SHORT_SHA`; gha `short-sha`; `{short-sha}` | `git rev-parse --short`: 7 characters in most repos, more when git needs them to stay unique. GitVersion always cuts 7. |
| `CommitDate` | json `commitDate` | Full ISO 8601 with offset (`2026-12-11T22:37:37-06:00`), not GitVersion's `yyyy-MM-dd`. |
| `UncommittedChanges` | none as a count | A dirty worktree appends `.dirty` to build metadata (`dirty-suffix:`). |
| — | json `isPreRelease`; `HANKO_IS_PRERELEASE`; gha `is-prerelease`; `{is-prerelease}` | No GitVersion equivalent; `true` iff `preRelease` is non-empty. |
| `AssemblySemVer`, `AssemblySemFileVer`, `NuGetVersion*`, `LegacySemVer*`, `WeightedPreReleaseNumber`, `VersionSourceSha` | none | Out of scope. For Go binaries use `hanko version go-ldflags`; for images, `hanko version docker tags` / `labels`. |

GitVersion's `/output json` uses PascalCase keys (`.SemVer`); hanko's JSON is camelCase (`.semVer`), so `jq` filters need the case changed too.

## `GitVersion.yml` → `.hanko.yaml`

hanko's defaults are listed in the [README](../README.md#config) and printed by `hanko config show`.
`.hanko.yaml` is parsed strictly: a key hanko doesn't know (such as `mode:`) is an error, not a warning, so a GitVersion config can't be copied over and trimmed later.

| GitVersion key | hanko | Notes |
| -------------- | ----- | ----- |
| `mode` / `deployment-mode` (root or per branch) | none | Removed in D-013; see [the `mode` section](#mode-continuousdelivery-and-friends). |
| `workflow` (v6) | none | hanko has one built-in policy set: mainline, `release/X.Y`, `hotfix/*`, everything else. |
| `tag-prefix` | `tag-prefix` | Different syntax: GitVersion's is a prefix pattern (`[vV]?`); hanko's is a whole-tag regex whose first capture group is the version (`^v?(.+)$`). Change `tag-match` with it, see [tag discovery](#tag-discovery). |
| `semantic-version-format` | `tag-match` (roughly) | `tag-match` globs decide which tags `git describe` may find; only `MAJOR.MINOR.PATCH` is read from the found tag. |
| `next-version` | none | `initial-version` applies only while the repo has no semver tag at all. To jump a version, tag it (`hanko tag --initial` on a tagless repo, `git tag` otherwise) or pass `hanko version --bump major` for one run. |
| `increment` (root) | none | Set `increment` on each branch policy. |
| `commit-message-incrementing`, `major-version-bump-message`, `minor-version-bump-message`, `patch-version-bump-message`, `no-bump-message` | `bump-strategy` | hanko reads Conventional Commits (`feat:`, `fix:`, `feat!:`, `BREAKING CHANGE:`), not `+semver:` messages. `bump-strategy: fixed` ≈ `commit-message-incrementing: Disabled`. Per branch: `branches[].bump-strategy`. |
| `branches` (a map keyed by name) | `branches` (an ordered list) | First matching `regex` wins. Declaring `branches:` replaces the whole default list; there is no per-key merge and no inheritance between policies. A branch no policy matches gets `increment: none`, `label: "{branch}"`. |
| `branches.*.regex` | `branches[].regex` | Matched against the short branch name (`feature/foo`), or `detached`. |
| `branches.*.tag` (v5) / `label` (v6) | `branches[].label` | `{BranchName}` / `useBranchName` → `{branch}`; capture groups are `{1}`, `{2}`, … (numbered, not named). `""` means a release-shaped version, as GitVersion's `null` does, not v6's empty pre-release. |
| `branches.*.increment` | `branches[].increment` | `patch`, `minor`, `major`, `none` (lowercase). No `Inherit`. |
| `branches.*.is-mainline` (v5) / `is-main-branch` (v6) | `branches[].is-mainline` | In hanko it only means "at the tag itself, don't bump". The docker emitter's `--latest-on-default-branch` still means `main`/`master` only (D-009). |
| `branches.*.is-release-branch`, `version-in-branch-pattern` | `branches[].major-from` / `minor-from` | Bind major/minor to capture groups of the branch regex (default: `release/1.2`). The patch is not read from the branch name. |
| `source-branches`, `is-source-branch-for`, `tracks-release-branches`, `track-merge-target`, `track-merge-message`, `prevent-increment*`, `pre-release-weight`, `tag-pre-release-weight`, `label-number-pattern`, `strategies`, `merge-message-formats` | none | hanko doesn't walk merge history; the base is always the latest reachable tag. |
| `ignore` (`sha`, `commits-before`) | none | |
| `assembly-*`, `update-build-number` | none | |
| — | `dirty-suffix` | Whether a dirty worktree appends `.dirty`. |
| — | `on-shallow` | Removed; hanko always refuses shallow clones, and a leftover key is an unknown-key error (D-004). |
| — | `stamp-targets`, `seal` | Release-time file stamping and the release commit/tag/push rite; GitVersion has no counterpart. |

## `mode: ContinuousDelivery` and friends

hanko has no `mode` key, and you can't find one that reproduces a GitVersion mode, because the meaning of the GitVersion modes is itself versioned.
GitVersion 6 renamed them ([BREAKING_CHANGES.md, v6.0.0](https://github.com/GitTools/GitVersion/blob/main/BREAKING_CHANGES.md#v600)):

| GitVersion 5 | GitVersion 6 |
| ------------ | ------------ |
| `ContinuousDelivery` | `ManualDeployment` |
| `ContinuousDeployment` | `ContinuousDelivery` |
| `Mainline` (a mode) | `Mainline` (a version strategy) + `ContinuousDeployment` |

So first find out which GitVersion the pipeline really runs (the setup action's `versionSpec`), then read `mode: ContinuousDelivery` as the right one of these.

How hanko's fixed behaviour lines up, for a repo whose latest tag is `v1.2.3`:

- **Mainline commits.**
  hanko bumps once past the tag (`1.2.4`) however many commits follow, and the commit count goes to build metadata (`1.2.4+5.abc1234`).
  That is GitVersion 5's `ContinuousDelivery` shape on `main` (`1.2.4+5`), and GitVersion 6 with `label: null` on `main`.
  It is **not** GitVersion 6's default (`label: ""` on `main` gives the pre-release `1.2.4-5`), nor v5 `ContinuousDeployment` / v6 `ContinuousDelivery` (the count moves into the pre-release number), nor `Mainline` (every commit or merge bumps the patch again).
  hanko had a `mode: continuous-delivery` key once; it is gone because it no longer changed anything (D-013).
- **Pre-release counters.**
  On a labelled branch the pre-release number is the commit count since the latest reachable tag: `1.2.3-feature-foo.3`.
  GitVersion's `ContinuousDelivery` (v5) / `ManualDeployment` (v6) instead keeps the pre-release number fixed until you tag it, with the count in build metadata (`…-foo.1+3`).
  Byte-for-byte equal pre-release strings are not reachable through configuration.
- **What `main` publishes.**
  Because mainline is release-shaped between tags, `1.2.4` on an untagged `main` is the *next* release, not a published one.
  `hanko version docker tags` only fans out `:1.2.4` / `:1.2` / `:1` when HEAD is the release tag (D-022), and `hanko tag` / `hanko seal` are what make `v1.2.4` real.

## Behavioural differences

### Bump direction reads Conventional Commits by default

`bump-strategy` defaults to `conventional-commits` (D-016): a `feat:` commit since the tag makes the next version `1.3.0`, `feat!:` or a `BREAKING CHANGE:` footer makes it `2.0.0`.
GitVersion's `+semver: minor` messages are not understood.
A repo whose history already contains `feat:` subjects will therefore compute a different version from the GitVersion it replaces.
For a migration with no consumer-visible diff, start with `bump-strategy: fixed` and switch later on purpose.

### Feature branches don't bump by default

The default feature policy is `increment: none`, so a branch off `v1.2.3` computes `1.2.3-feature-foo.1`, which sorts *below* the already-released `1.2.3`.
GitVersion's default feature config inherits an increment, so it typically gives `1.2.4-feature-foo.1`.
With `conventional-commits`, any `feat:`/`fix:` in `<tag>..HEAD` still bumps (including mainline commits the branch contains, since the range is reachability-based).
If sort order matters to a consumer, override the policy with `increment: patch`.

### Tag discovery

The base version is the nearest tag `git describe --tags --abbrev=0 --match <tag-match>…` finds, not the highest version among all tags.
The default globs are `v[0-9]*.[0-9]*.[0-9]*` and `[0-9]*.[0-9]*.[0-9]*`.
If you change `tag-prefix` (e.g. `^release-(.+)$` for `release-1.2.3` tags), also set `tag-match` (`["release-[0-9]*"]`): with only `tag-prefix` set, no tag is found and every build falls back to `initial-version`.
Both keys are read-side only: `hanko tag` and `hanko seal` still write `v1.2.4` or `1.2.4` (D-002), so a repo with another prefix tags by hand for now.

Pre-release and build metadata on the found tag are dropped when it is used as a base.
So with `v1.2.4-rc.1` as the latest tag, `main` sitting on that commit computes `1.2.4`, and the next commit computes `1.2.5`, not `1.2.4`.
Only a detached checkout of the tag itself (next section) reports `1.2.4-rc.1`.

### Detached HEAD and pull requests

hanko reads the branch from `git rev-parse --abbrev-ref HEAD` and never from `GITHUB_REF` or other CI variables (D-007), where GitVersion consults the build server.

- Detached exactly at a tag (a `push: tags:` checkout): the tag is emitted verbatim, e.g. `1.2.3` with no `+0.<sha>` (D-001).
- Detached anywhere else: `<base>-detached.<n>`.
  That includes `actions/checkout`'s default for `pull_request` events, which checks out the detached merge commit.
  Check out the head branch instead (`with: { ref: "${{ github.head_ref }}", fetch-depth: 0 }`) to get the branch's version; for PRs from forks the branch lives in the fork, so this needs `repository:` set too.
- A policy regex like `^(refs/)?pull/(\d+)/` never matches, since the branch name hanko sees is never a ref path.

### No tag yet

With no reachable semver tag, every branch (mainline included) gets a pre-release: `0.1.0-main.<total commits>`.
`initial-version` sets the `0.1.0`; it is never bumped.
Bootstrap with `hanko tag --initial v0.1.0` (D-011).

### Build metadata

FullSemVer build metadata is `<commits-since-tag>.<short-sha>`, plus `.dirty` for a dirty worktree: `1.2.4+5.abc1234`.
At the tag on a branch it is `1.2.3+0.abc1234`, where GitVersion gives plain `1.2.3`; at a detached tag checkout it is the tag verbatim.
Anything that compares FullSemVer strings across tools will see this.

### Shallow clones and in-progress operations

hanko exits non-zero on a shallow clone (D-004) and while a merge, rebase, cherry-pick, revert or bisect is in progress (D-017).
Keep `fetch-depth: 0`.

### Tagging

`hanko tag` creates an annotated tag, mirrors the prefix of the latest tag (`v` or bare, D-002), refuses pre-release versions (D-011), and pushes only that tag with `--push`.
`hanko tag --push` and `hanko seal` fetch remote tags first (D-023), so a stale checkout won't re-release an existing version.

## Checklist for a no-diff swap

1. Pin which GitVersion major the pipeline runs, and read its `mode` with the table above.
2. Compare outputs on the same commits: run GitVersion and `hanko version --format json` side by side on `main`, at a release tag, and on a feature branch, before deleting the GitVersion step.
3. Start with `bump-strategy: fixed` unless the old config already bumped from commit messages.
4. Port custom `branches:` as one ordered list ending in a catch-all, and port `tag-prefix` together with `tag-match`.
5. Rename consumers: `outputs.semVer` → `outputs.full`; `FullSemVer` and `MajorMinorPatch` need their own `echo … >> "$GITHUB_OUTPUT"` line.
6. Keep `fetch-depth: 0`, and on `pull_request` events check out `github.head_ref`.
