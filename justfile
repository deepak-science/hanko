# executes default, set to listing commands
default:
    just --list

# build the hanko binary via nix
build:
    nix build

# run go tests via nix develop
test:
    nix flake check
    # go test ./...

# end-to-end CLI smoke tests (verifies command shape on minimal repos)
smoke:
    nix develop --command go test -count=1 ./test/smoke/...

# end-to-end flow tests (mocks realistic tag histories, multi-branch scenarios, push-to-remote, end-to-end stamping)
flows:
    nix develop --command bash test/flows/flows.sh

# cold-start benchmark: `hanko version` on a synthetic 10k-commit repo (`just build && just bench ./result/bin/hanko`, or HANKO=./result/bin/hanko, times the real build)
bench hanko=env_var_or_default("HANKO", ""):
    HANKO={{ hanko }} nix develop --command go test -run '^$' -bench . -benchtime 200x -count 3 ./test/perf/...

# run smoke + flows
check-cli: smoke flows

# (re)build dev fixtures under ./fixtures (gitignored)
fixtures:
    bash test/fixtures/init.sh

# run nix flake check
check:
    nix flake check

# format files
fmt:
    nix fmt

# update flake inputs
update:
    nix flake update

# regenerate gomod2nix.toml and tidy go modules
chores:
    nix develop --command go mod tidy
    nix develop --command gomod2nix

# release: hanko-on-hanko self-dogfood via `hanko seal`.
# Reads .hanko.yaml for stamp-targets + seal config (commit, tag, push).
# Preview with `just release-plan` before running for real.
release:
    nix develop --command hanko seal

# release-plan: print what `just release` would do without mutating anything.
release-plan:
    nix develop --command hanko seal --dry-run
