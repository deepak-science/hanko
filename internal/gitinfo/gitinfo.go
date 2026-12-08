// Package gitinfo extracts the bits of git state the version engine needs.
//
// Skeleton: shells out to `git`. A future milestone may switch to go-git for
// in-process operation; see ROADMAP.md M1.
package gitinfo

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Info is a snapshot of the relevant repo state at invocation time.
type Info struct {
	Branch          string
	Sha             string
	ShortSha        string
	LatestTag       string
	CommitsSinceTag int
	Dirty           bool
	Shallow         bool
	Detached        bool
	// CommitDate is HEAD's committer date in RFC 3339 form (e.g.
	// "2026-01-01T00:00:00Z"). Used as `org.opencontainers.image.created`
	// and for `-X main.date=...` ldflags. Deterministic per HEAD.
	CommitDate string
	// Commits enumerated in <LatestTag>..HEAD (newest first). Populated by
	// Read so the conventional-commits bump strategy can read subject lines
	// without a second gitinfo pass.
	Commits []Commit
	// InProgress names a long-running git operation if one is mid-flight:
	// "merge" / "rebase" / "cherry-pick" / "revert" / "bisect". Empty when
	// the repo is in a normal state. Honest reporting; callers refuse.
	InProgress string
}

// ErrNoCommits indicates the repo has been initialised but has no commits.
// There is no meaningful version to compute in that state.
var ErrNoCommits = errors.New("repository has no commits")

// Read collects the git info for the repo rooted at path.
//
// `tagMatchGlobs` filters which tags are eligible to be returned by
// `git describe --match`. Pass `config.Defaults().TagMatch` for the
// canonical `v`-prefix-or-bare set, or `nil` to skip filtering entirely.
//
// Errors are returned only when git itself is broken or the repo has no
// commits; "absent but expected" states (no tags, detached HEAD) are
// surfaced as empty fields or booleans, not errors.
// HEAD on an unborn branch (fresh repo, `checkout --orphan`) has no commit to describe and is ErrNoCommits.
// No field is defaulted when its git call fails.
// A defaulted commit count or dirty flag is a wrong version, and a defaulted Shallow or InProgress skips a refusal.
func Read(path string, tagMatchGlobs []string) (Info, error) {
	info := Info{}

	// HEAD must resolve, or there's nothing to do. Distinguish "no commits"
	// from "git is broken" so callers can decide how to react.
	sha, err := run(path, "rev-parse", "HEAD")
	if err != nil {
		if _, e := run(path, "rev-parse", "--is-inside-work-tree"); e == nil {
			return info, ErrNoCommits
		}
		return info, fmt.Errorf("rev-parse HEAD: %w", err)
	}
	info.Sha = sha

	if info.ShortSha, err = run(path, "rev-parse", "--short", "HEAD"); err != nil {
		return info, fmt.Errorf("resolve short sha: %w", err)
	}

	// Branch resolution: --abbrev-ref exits 0 and prints "HEAD" when detached.
	// Treat that as Detached + empty Branch; let the version engine fall back.
	// An unborn branch (the one state where it fails by design) already returned ErrNoCommits above, so a failure here is a real one.
	branch, err := run(path, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return info, fmt.Errorf("resolve branch: %w", err)
	}
	if branch == "HEAD" {
		info.Detached = true
	} else {
		info.Branch = branch
	}

	// Latest reachable tag matching a semver shape.
	// `tagMatchGlobs` are passed through to `describe --match` so we skip
	// marker tags (e.g. `release-frozen`) at the source.
	// `describe` errors if no matching tag is reachable; that's a normal
	// state, not a failure (D-012).
	describeArgs := []string{"describe", "--tags", "--abbrev=0"}
	for _, g := range tagMatchGlobs {
		describeArgs = append(describeArgs, "--match", g)
	}
	if out, err := run(path, describeArgs...); err == nil {
		info.LatestTag = out
	}

	// Commit count since the latest tag, or total commits from root if no tag.
	var revRange string
	if info.LatestTag != "" {
		revRange = info.LatestTag + "..HEAD"
	} else {
		revRange = "HEAD"
	}
	out, err := run(path, "rev-list", "--count", revRange)
	if err != nil {
		return info, fmt.Errorf("count commits in %s: %w", revRange, err)
	}
	if info.CommitsSinceTag, err = strconv.Atoi(out); err != nil {
		return info, fmt.Errorf("count commits in %s: unexpected rev-list output %q", revRange, out)
	}

	if out, err = run(path, "status", "--porcelain"); err != nil {
		return info, fmt.Errorf("read worktree status: %w", err)
	}
	info.Dirty = out != ""

	// Shallow defaulting to false would wave a miscounting clone past the D-004 refusal.
	// A git too old to know the flag echoes it back and exits 0, so anything but true/false is an error too.
	if out, err = run(path, "rev-parse", "--is-shallow-repository"); err != nil {
		return info, fmt.Errorf("check for shallow repository: %w", err)
	}
	switch out {
	case "true":
		info.Shallow = true
	case "false":
	default:
		return info, fmt.Errorf("check for shallow repository: unexpected rev-parse output %q", out)
	}

	if info.CommitDate, err = run(path, "log", "-1", "--format=%cI", "HEAD"); err != nil {
		return info, fmt.Errorf("read HEAD commit date: %w", err)
	}

	// Enumerate commits in <LatestTag>..HEAD so the bump strategy can read
	// them without re-shelling-out. Cost is one extra git log; negligible for
	// normal repos.
	if info.Commits, err = CommitsSince(path, info.LatestTag); err != nil {
		return info, err
	}

	// Detect long-running git operations in progress. `git rev-parse
	// --git-dir` returns the correct path for both regular checkouts and
	// linked worktrees.
	// Without the git dir an in-progress merge or rebase would go unnoticed (D-017).
	gd, err := run(path, "rev-parse", "--git-dir")
	if err != nil {
		return info, fmt.Errorf("locate git dir: %w", err)
	}
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(path, gd)
	}
	info.InProgress = detectInProgress(gd)

	return info, nil
}

// detectInProgress returns the name of any git operation mid-flight, by
// looking for the well-known marker paths git creates. Empty string when the
// repo is in a normal state.
func detectInProgress(gitDir string) string {
	checks := []struct {
		path, name string
	}{
		// Order: most user-visible first.
		{"MERGE_HEAD", "merge"},
		{"rebase-merge", "rebase"},
		{"rebase-apply", "rebase"},
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"REVERT_HEAD", "revert"},
		{"BISECT_LOG", "bisect"},
	}
	for _, c := range checks {
		if _, err := os.Stat(filepath.Join(gitDir, c.path)); err == nil {
			return c.name
		}
	}
	return ""
}

// Commit is one entry from `git log <range>` — subject + body.
// Body is empty for single-line commits.
type Commit struct {
	Subject string
	Body    string
}

// CommitsSince returns the commits in `<tag>..HEAD`, newest first.
// If `tag` is empty, returns every commit reachable from HEAD.
// Each commit gets its subject and body separately so the conventional-commits
// parser can distinguish a `BREAKING CHANGE:` footer from a subject-line marker.
func CommitsSince(repo, tag string) ([]Commit, error) {
	revRange := "HEAD"
	if tag != "" {
		revRange = tag + "..HEAD"
	}
	// `%s` = subject, `%b` = body, `%x00` = NUL separator. Use a record
	// separator that can't appear in subjects/bodies so we can split robustly.
	const recordSep = "\x1e" // ASCII Record Separator
	const fieldSep = "\x1f"  // ASCII Unit Separator
	format := "--format=" + fieldSep + "%s" + fieldSep + "%b" + recordSep
	out, err := run(repo, "log", revRange, format)
	if err != nil {
		// An empty range exits 0, so a failure here is a real one (bad ref, missing objects).
		return nil, fmt.Errorf("list commits in %s: %w", revRange, err)
	}
	var commits []Commit
	for _, rec := range strings.Split(out, recordSep) {
		rec = strings.TrimLeft(rec, "\n")
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, fieldSep, 3)
		if len(parts) < 3 {
			continue
		}
		commits = append(commits, Commit{
			Subject: parts[1],
			Body:    strings.TrimSpace(parts[2]),
		})
	}
	return commits, nil
}

func run(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if msg := strings.TrimSpace(string(exitErr.Stderr)); msg != "" {
				return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
			}
		}
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}
