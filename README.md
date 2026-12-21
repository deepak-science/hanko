# hanko

> 判子 — the stamp you press onto a finished thing.

`hanko` is a small Go CLI that computes a version from your git history and stamps it onto build artifacts: container images, helm charts, Go binaries, OS packages, archives.
It is intended as a more specific, single-static-binary replacement for [GitVersion](https://github.com/GitTools/GitVersion).
Coming from GitVersion? [`docs/migrating.md`](./docs/migrating.md) maps its config keys and output variables to hanko's and lists where the computed versions differ.

## Quickstart

In any git repo with full history (no shallow clone), no config file needed:

```sh
curl -fsSL https://github.com/dmallubhotla/hanko/releases/latest/download/install.sh | bash

hanko version                    # 1.2.4 (latest tag v1.2.3, three fix: commits on main)
hanko version --format full      # 1.2.4+3.abc1234
hanko version --format json      # all fields, camelCase keys
hanko tag --dry-run              # what `hanko tag --push` would create
```

No semver tag yet? `hanko tag --initial v0.1.0` creates the first one.
In GitHub Actions, check out with `fetch-depth: 0` and run `hanko version --format gha >> "$GITHUB_OUTPUT"`, then read `steps.<id>.outputs.full`.

## hanko vs. GitVersion

|                          | GitVersion                                                    | hanko                                                                         |
| ------------------------ | ------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| Runtime                  | .NET tool, Docker image or GitHub Action                       | One static Go binary that shells out to `git`                                 |
| Config                   | `GitVersion.yml`; behaviour depends on `mode` / `deployment-mode`, whose meaning changed between v5 and v6 | Optional `.hanko.yaml`; no modes; an ordered `branches:` list, first match wins (defaults: mainline, `release/X.Y`, `hotfix/*`, everything else) |
| Base version             | Merge-history walk, version strategies, `next-version`         | Nearest reachable tag (`git describe`), nothing else                          |
| Bump direction           | `+semver: minor` commit messages, branch `increment`           | Conventional Commits (`feat:`, `fix:`, `feat!:`) by default, or the branch `increment` with `bump-strategy: fixed` |
| Commits since tag        | In the pre-release number or build metadata, depending on mode | Build metadata (`1.2.4+5.abc1234`); on labelled branches also the pre-release number (`1.2.3-feature-foo.5+5.abc1234`) |
| CI detection             | Reads build-server variables                                   | None: the branch comes from `git` alone (D-007)                               |
| GitHub Actions outputs   | camelCase outputs (`semVer`, `fullSemVer`, …)                  | `--format gha`: frozen dashed names (`full`, `major-minor`, `short-sha`, …)    |
| Creates tags             | No                                                            | `hanko tag [--push]`                                                          |
| Stamps files             | .NET assembly info and project files                           | `pyproject.toml`, `package.json`, `Cargo.toml`, `Chart.yaml`, `flake.nix`, `VERSION` (`hanko stamp`) |
| Docker / Go build args   | No                                                            | `version docker tags`, `version docker labels`, `version go-ldflags`          |
| Release commit + tag     | No                                                            | `hanko seal`                                                                  |

The output-variable and config-key mapping, and the cases where the two compute different versions, are in [`docs/migrating.md`](./docs/migrating.md).

## Output stability

The JSON keys of `hanko version --format json` and the field names of `--format gha` (D-006) are frozen: new fields may be added, but renaming or removing one needs a new major version.
`TestOutputFieldNamesFrozen` in `internal/version` and the `format gha` smoke test fail if either set changes.

## Philosophy

Hanko has **three primitives** and **one ritual** that composes them:

- **`hanko version`** — *identity query*.
  Read-only, idempotent.
  Same `(commit, branch, dirty, tag-history)` → same answer.
  Re-run it freely; every CI job that needs a label computes from its own checkout.
- **`hanko stamp …`** — *apply identity to an artifact*.
  Two output shapes (see below).
  Set version in an app, or apply version to a docker image
- **`hanko tag`** — *promote identity to a permanent git ref*.
  The only command that creates a release artifact in git; everything else is preparation.

These are wired together into:
- **`hanko seal`** — *the release rite*.
  Sugar over the primitives: stamp the declared targets, run `pre-commit:` hooks, single commit, tag, push.
  One invocation, one release commit, atomic push.

## Install

Prebuilt binaries for `linux-amd64`, `linux-arm64` and `darwin-arm64` are attached to every tagged release.
The install script fetches the binary for your platform, verifies it against the published `checksums.txt`, and drops it into `$HOME/.local/bin` (override with `-d` or `HANKO_INSTALL_DIR`):

```sh
curl -fsSL https://github.com/dmallubhotla/hanko/releases/latest/download/install.sh | bash
```

Pin a specific release with `-V`:

```sh
curl -fsSL https://github.com/dmallubhotla/hanko/releases/latest/download/install.sh | bash -s -- -V v0.2.4
```

Or skip the script and grab `hanko-<target>` + `checksums.txt` from the [releases page](https://github.com/dmallubhotla/hanko/releases) directly.
Nix users can `nix run github:dmallubhotla/hanko -- version` or add this flake as an input.

### Homebrew (Apple silicon)

```sh
brew install deepak-science/tap/hanko
```

Installs `hanko` with shell completions. The release workflow updates the formula.

### Stamp shapes

Stamp commands come in two flavors, sorted by what they touch:

- **Build-time emitters (stdout).** Under `hanko version`.
  `version go-ldflags` prints `-X main.version=…` for splicing into `go build`.
  Repeatable `--var name=value` stamps extra string vars on the same package (`--var builtBy="$USER"`): names must be Go identifiers and may not repeat or reuse `version`/`commit`/`date`; values are literal and quoted for `-ldflags` when they hold spaces; extras follow the built-ins sorted by name.
  `version docker tags <image>` prints the image-ref fan-out — `<full>` / `<major>.<minor>` / `<major>` only when HEAD is a release tag (an untagged mainline build gets just `<branch>-<sha>`), plus `:latest` when you opt in with `--latest-on-release-tag` (release-only) or `--latest-on-default-branch` (edge, tracks mainline).
  `version docker labels` emits `--label org.opencontainers.image.*` args.
  These run on every build, don't touch the repo, and any dirtied worktree from a build directory is discarded with it. No config file is consulted — pass flags explicitly so your build script tells the whole story at the call site.
  (Nix-built images via `dockerTools.buildLayeredImage` have no `docker build` step to consume `version docker labels`, and the build sandbox can't run hanko anyway — bake OCI labels into the flake from the hanko-sealed `version` variable instead.)
- **Release-time file edits.** Under `hanko stamp`.
  `stamp` (no args) reads `stamp-targets:` from `.hanko.yaml` and applies every declared target in one pass — works across `pyproject.toml`, `package.json`, `Cargo.toml`, `Chart.yaml`, `flake.nix`, plain `VERSION` files.
  `stamp <format>` (e.g. `stamp helm`, `stamp nix`, `stamp plain`) is a positional filter: same config, only the targets whose `format:` matches. Useful as a build-step that touches one kind of file.
  These mutate source files that record the project's version; they're release-time operations, not build-time.
  The exception is `format: dockerfile-labels`, which rewrites existing `LABEL org.opencontainers.image.*` values in a Dockerfile (version, revision, created, plus `source` / `title` from config) for builders that only read the Dockerfile.
  It records HEAD's SHA, so it is a build-time step: run `hanko stamp dockerfile-labels` before the build and discard the edit; `hanko seal` skips it.

### Release rite (`hanko seal`)

`hanko seal` is the bundled release flow.
It effectively does `hanko stamp -> git commit -> hanko tag --push`.

1. **Pre-flight.** Refuse a dirty worktree (so the release commit only contains what seal produced) or a detached HEAD. Refuse pre-release versions unless `seal.refuse-prerelease: false`.
2. **Stamp targets.** Apply every `stamp-targets:` entry to the computed version, except build-time `dockerfile-labels` targets. Failures abort the seal before any file is written.
3. **Pre-commit hooks.** Run `seal.pre-commit:` commands in order — changelog generation, lockfile regeneration, anything that produces files that should be in the release commit. Templated args (`{semver}`, `{full}`, `{major}`, etc.) expand to fields of the computed version.
4. **Commit.** A single release commit with everything the previous steps produced, using `seal.commit-message:` (default `Release {semver}`).
5. **Tag.** Annotated tag matching `hanko tag` semantics.
6. **Push.** `git push --atomic` for commit + tag, to `seal.push-remote:` (default `origin`).

If the push fails, the release commit and tag stay in the local repo.
Fix the cause and re-run `hanko seal`: it sees the latest release tag is missing from the remote and pushes branch + tag, without re-stamping or committing again.
This holds after further commits too: seal never reports "no release needed" while that tag is unpublished, and a new release's push carries it along.

`hanko seal --dry-run` walks the same pipeline without mutating, printing each step.

Anyone who prefers a hand-rolled recipe can still call the primitives directly — seal exists for ergonomics, not as a gatekeeper.

## Commands

| Command                              | Purpose                                                                |
| ------------------------------------ | ---------------------------------------------------------------------- |
| `hanko version`                      | Compute the current version. `--format <semver\|full\|json\|env\|dotenv\|gha>` (`dotenv` is the `env` field set as sorted, `source`-safe lines). `--bump <patch\|minor\|major\|none>` short-circuits the bump strategy for one invocation. |
| `hanko tag [--push]`                 | Create (and optionally push) an annotated git tag for that version. Re-running `--push` on an already-tagged HEAD pushes the tag if the remote lacks it. |
| `hanko seal [--dry-run]`             | Run the release rite: stamp targets → run hooks → commit → tag → push  |
| `hanko stamp [format]`               | Apply declared `stamp-targets:`. With `[format]`, only targets whose `format:` matches (`hanko stamp helm`, `hanko stamp nix`, …). |
| `hanko version go-ldflags`           | Emit `-X main.version=… -X main.commit=… -X main.date=…` for `go build`; `--package` retargets, repeatable `--var name=value` adds extras |
| `hanko version docker tags <image>`  | Fan version out into `<image>:<full>`, `:<major.minor>`, `:<major>`, `:latest`, `:<branch>-<sha>` |
| `hanko version docker labels`        | Emit `org.opencontainers.image.*` labels as `--label` args              |
| `hanko config show`                  | Print the resolved (merged-with-defaults) `.hanko.yaml`                |

## Config

Hanko is opinionated: no `.hanko.yaml` means **production-quality defaults**, not "no behaviour."
A repo with no config file is treated as if it had this:

```yaml
# Equivalent to running with no .hanko.yaml — print live via `hanko config show`.

tag-prefix: "^v?(.+)$"           # regex applied to existing tags to extract a semver; write-side follows the repo's existing tag shape
dirty-suffix: true               # dirty worktree appends `.dirty` to build metadata
initial-version: "0.1.0"         # base used when no semver tag is reachable
bump-strategy: conventional-commits  # conventional-commits | fixed. conventional-commits parses commit subjects (`feat:` / `fix:` / `feat!:`) for bump direction and falls back to the branch's `increment` when no commit contributes a signal; fixed skips the parser entirely.

tag-match:                       # globs that decide which tags are eligible for discovery (`git describe --match`)
  - "v[0-9]*.[0-9]*.[0-9]*"
  - "[0-9]*.[0-9]*.[0-9]*"

branches:                        # evaluated in order, first regex match wins
  # `increment` (patch | minor | major | none) names the direction of a one-time
  # bump past the latest tag (D-013). `label` controls the pre-release suffix:
  # empty = release-shaped, non-empty = pre-release. Both fields accept
  # `{branch}` and `{N}` (Nth regex capture group) template variables.
  # Each branch may also set `bump-strategy: fixed | conventional-commits` to
  # override the top-level strategy (e.g. "mainline reads commits, hotfix always
  # bumps patch").
  - name: mainline
    regex: ^(main|master)$
    is-mainline: true
    increment: patch
    label: ""
  - name: release
    regex: ^release/(\d+)\.(\d+)$
    is-mainline: true
    increment: patch
    label: ""
    major-from: 1                # major/minor bind to capture groups
    minor-from: 2
  - name: hotfix
    regex: ^hotfix/.*$
    increment: patch
    label: hotfix                # → 1.2.4-hotfix.N
  - name: feature
    regex: .*
    increment: none
    label: "{branch}"            # → 1.2.3-feature-foo.N

seal:                            # hanko seal — the release rite
  commit-message: "chore: Release {semver}"  # `chore:` keeps the release commit classified as no-bump under conventional-commits
  push-remote: origin            # `git push --atomic <remote> <branch> <tag>`; set to "" to disable push
  refuse-prerelease: true        # mirror D-011; set to false to seal pre-release versions
```

The commit count past the latest tag lives **only in build metadata** (`+N.short-sha`), not in the SemVer core.
A repo where v1.2.3 is the latest tag computes:

| State                        | SemVer      | FullSemVer                  |
| ---------------------------- | ----------- | --------------------------- |
| at v1.2.3                    | `1.2.3`     | `1.2.3+0.abc1234`           |
| 1 commit past on main        | `1.2.4`     | `1.2.4+1.abc1234`           |
| 47 commits past on main      | `1.2.4`     | `1.2.4+47.abc1234`          |
| on a hotfix branch (n=2)     | `1.2.4-hotfix.2`     | `1.2.4-hotfix.2+2.abc1234`     |
| on `feature/foo` (n=3)       | `1.2.3-feature-foo.3` | `1.2.3-feature-foo.3+3.abc1234`|

The "next" patch is decided when `hanko tag` runs, not by how many commits have accumulated.
That keeps the SemVer slot honest — it names a release, doesn't count commits.

To override any of these, create `.hanko.yaml` at the repo root with just the keys you want to change — the rest fall back to defaults.
See [`docs/hanko-yaml.md`](./docs/hanko-yaml.md) for the full schema reference.

### `--repo` scope

`--repo <path>` operates **only on the named repo**:

- **Linked git worktrees** (`git worktree add …`) are supported: hanko reads the worktree's own branch / dirty / in-progress state.
  The shared `.git` dir is resolved via `git rev-parse --git-dir` so per-worktree markers (MERGE_HEAD, rebase-merge/, etc.) work correctly.
- **Nested git repos / submodules are not traversed.**
  Tags, commits, and dirty state from inside a submodule are not visible to `hanko --repo <parent>`.
  Point `--repo` at the submodule directly to compute *its* version standalone.

## Build & develop

This repo uses Nix + `gomod2nix`.
Common tasks live in the `justfile`:

- `just build` — build the binary via `nix build`
- `just test` — run Go unit tests
- `just smoke` — CLI smoke tests on minimal repos (verifies command shape, flag handling, exit codes); `HANKO=./result/bin/hanko just smoke` runs them against a built binary
- `just flows` — CLI flow tests on mock repos with realistic tag histories (verifies outcomes on hotfix / release-branch / multi-tag / push-to-remote scenarios)
- `just check-cli` — both `smoke` and `flows`
- `just bench` — `hanko version` cold-start benchmark on a synthetic 10k-commit repo (median/p95); `just build && just bench ./result/bin/hanko` (or `HANKO=./result/bin/hanko just bench`) times the real build
- `just check` — `nix flake check`
- `just fmt` — format files via treefmt
- `just fixtures` — (re)build dev fixtures under `./fixtures/` (gitignored)
- `just chores` — `go mod tidy` + regenerate `gomod2nix.toml`

