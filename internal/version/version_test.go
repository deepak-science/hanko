package version

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dmallubhotla/hanko/internal/config"
	"github.com/dmallubhotla/hanko/internal/gitinfo"
)

func TestCompute(t *testing.T) {
	cases := []struct {
		name       string
		info       gitinfo.Info
		wantSemVer string
		wantFull   string
		wantPre    bool
		wantAtTag  bool
	}{
		{
			name: "mainline no commits since tag",
			info: gitinfo.Info{
				Branch: "main", LatestTag: "v1.2.3",
				CommitsSinceTag: 0, ShortSha: "abc1234",
			},
			wantSemVer: "1.2.3",
			wantFull:   "1.2.3+0.abc1234",
		},
		{
			// D-013: mainline past a tag bumps patch by 1 — once — regardless
			// of how many commits have piled up. The commit count carries
			// only in build metadata.
			name: "mainline with commits since tag bumps patch once",
			info: gitinfo.Info{
				Branch: "main", LatestTag: "v1.2.3",
				CommitsSinceTag: 5, ShortSha: "abc1234",
			},
			wantSemVer: "1.2.4",
			wantFull:   "1.2.4+5.abc1234",
		},
		{
			name: "master is mainline too",
			info: gitinfo.Info{
				Branch: "master", LatestTag: "v0.5.0",
				CommitsSinceTag: 2, ShortSha: "abc1234",
			},
			wantSemVer: "0.5.1",
			wantFull:   "0.5.1+2.abc1234",
		},
		{
			name: "release branch x.y bumps patch",
			info: gitinfo.Info{
				Branch: "release/2.3", LatestTag: "v2.3.0",
				CommitsSinceTag: 4, ShortSha: "abc1234",
			},
			wantSemVer: "2.3.1",
			wantFull:   "2.3.1+4.abc1234",
		},
		{
			name: "hotfix branch is pre-release of next patch",
			info: gitinfo.Info{
				Branch: "hotfix/urgent", LatestTag: "v1.2.3",
				CommitsSinceTag: 2, ShortSha: "abc1234",
			},
			wantSemVer: "1.2.4-hotfix.2",
			wantFull:   "1.2.4-hotfix.2+2.abc1234",
			wantPre:    true,
		},
		{
			name: "feature branch is pre-release at base",
			info: gitinfo.Info{
				Branch: "feature/foo", LatestTag: "v1.2.3",
				CommitsSinceTag: 3, ShortSha: "abc1234",
			},
			wantSemVer: "1.2.3-feature-foo.3",
			wantFull:   "1.2.3-feature-foo.3+3.abc1234",
			wantPre:    true,
		},
		{
			name: "ticket branch sanitised",
			info: gitinfo.Info{
				Branch: "HHENG-568", LatestTag: "v1.0.0",
				CommitsSinceTag: 1, ShortSha: "abc1234",
			},
			wantSemVer: "1.0.0-hheng-568.1",
			wantFull:   "1.0.0-hheng-568.1+1.abc1234",
			wantPre:    true,
		},
		{
			name: "no tag in repo gives 0.1.0 prerelease",
			info: gitinfo.Info{
				Branch: "main", LatestTag: "",
				CommitsSinceTag: 2, ShortSha: "abc1234",
			},
			wantSemVer: "0.1.0-main.2",
			wantFull:   "0.1.0-main.2+2.abc1234",
			wantPre:    true,
		},
		{
			name: "dirty appends to build metadata",
			info: gitinfo.Info{
				Branch: "main", LatestTag: "v1.0.0",
				CommitsSinceTag: 0, ShortSha: "abc1234", Dirty: true,
			},
			wantSemVer: "1.0.0",
			wantFull:   "1.0.0+0.abc1234.dirty",
		},
		{
			name: "bare semver tag without v prefix",
			info: gitinfo.Info{
				Branch: "main", LatestTag: "1.2.3",
				CommitsSinceTag: 0, ShortSha: "abc1234",
			},
			wantSemVer: "1.2.3",
			wantFull:   "1.2.3+0.abc1234",
		},
		{
			name: "detached HEAD with no branch falls back to sentinel",
			info: gitinfo.Info{
				Branch: "", Detached: true, LatestTag: "v1.0.0",
				CommitsSinceTag: 1, ShortSha: "abc1234",
			},
			wantSemVer: "1.0.0-detached.1",
			wantFull:   "1.0.0-detached.1+1.abc1234",
			wantPre:    true,
		},
		{
			name: "detached HEAD AT a release tag → emit tag verbatim (D-001)",
			info: gitinfo.Info{
				Branch: "", Detached: true, LatestTag: "v1.2.3",
				CommitsSinceTag: 0, ShortSha: "abc1234", CommitDate: "2026-01-01T00:00:00Z",
			},
			wantSemVer: "1.2.3",
			wantFull:   "1.2.3",
			wantAtTag:  true,
		},
		{
			name: "detached HEAD at a prerelease tag → emit prerelease verbatim (D-001)",
			info: gitinfo.Info{
				Branch: "", Detached: true, LatestTag: "v1.2.3-rc.1",
				CommitsSinceTag: 0, ShortSha: "abc1234",
			},
			wantSemVer: "1.2.3-rc.1",
			wantFull:   "1.2.3-rc.1",
			wantPre:    true,
			wantAtTag:  true,
		},
		{
			name: "detached HEAD at a dirty tag → emit tag + dirty suffix (D-001)",
			info: gitinfo.Info{
				Branch: "", Detached: true, LatestTag: "v1.2.3",
				CommitsSinceTag: 0, ShortSha: "abc1234", Dirty: true,
			},
			wantSemVer: "1.2.3",
			wantFull:   "1.2.3+dirty",
			wantAtTag:  true,
		},
		{
			name: "non-detached at a tag (mainline policy) → plain release",
			info: gitinfo.Info{
				Branch: "main", LatestTag: "v1.2.3",
				CommitsSinceTag: 0, ShortSha: "abc1234",
			},
			wantSemVer: "1.2.3",
			wantFull:   "1.2.3+0.abc1234",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := Compute(tc.info, config.Defaults(), "")
			if err != nil {
				t.Fatal(err)
			}
			if v.SemVer != tc.wantSemVer {
				t.Errorf("SemVer = %q, want %q", v.SemVer, tc.wantSemVer)
			}
			if v.FullSemVer != tc.wantFull {
				t.Errorf("FullSemVer = %q, want %q", v.FullSemVer, tc.wantFull)
			}
			if v.IsPreRelease != tc.wantPre {
				t.Errorf("IsPreRelease = %v, want %v", v.IsPreRelease, tc.wantPre)
			}
			if v.AtReleaseTag != tc.wantAtTag {
				t.Errorf("AtReleaseTag = %v, want %v", v.AtReleaseTag, tc.wantAtTag)
			}
		})
	}
}

func TestCompute_perBranchBumpStrategyOverride(t *testing.T) {
	// Global strategy reads conventional commits; one branch policy overrides
	// to `fixed`, which should ignore feat: signals on that branch.
	cfg := config.Defaults()
	for i, b := range cfg.Branches {
		if b.Name == "hotfix" {
			cfg.Branches[i].BumpStrategy = "fixed"
		}
	}

	featCommit := gitinfo.Commit{Subject: "feat: shiny new thing"}

	// Main with a feat: → minor bump (global strategy applies).
	mainInfo := gitinfo.Info{
		Branch: "main", LatestTag: "v1.2.3",
		CommitsSinceTag: 1, ShortSha: "abc1234",
		Commits: []gitinfo.Commit{featCommit},
	}
	got, err := Compute(mainInfo, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.SemVer != "1.3.0" {
		t.Errorf("main: SemVer = %q, want 1.3.0 (feat → minor)", got.SemVer)
	}

	// Hotfix with the same feat: → patch bump (per-branch fixed override).
	hotfixInfo := gitinfo.Info{
		Branch: "hotfix/urgent", LatestTag: "v1.2.3",
		CommitsSinceTag: 1, ShortSha: "abc1234",
		Commits: []gitinfo.Commit{featCommit},
	}
	got, err = Compute(hotfixInfo, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.SemVer != "1.2.4-hotfix.1" {
		t.Errorf("hotfix: SemVer = %q, want 1.2.4-hotfix.1 (override ignored feat)", got.SemVer)
	}
}

func TestCompute_defaultStrategyIsConventionalCommits(t *testing.T) {
	// D-016: with bare Defaults() and a feat: commit, mainline emits a minor bump.
	info := gitinfo.Info{
		Branch: "main", LatestTag: "v1.0.0",
		CommitsSinceTag: 1, ShortSha: "abc1234",
		Commits: []gitinfo.Commit{{Subject: "feat: new"}},
	}
	got, err := Compute(info, config.Defaults(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got.SemVer != "1.1.0" {
		t.Errorf("SemVer = %q, want 1.1.0 (conventional-commits default)", got.SemVer)
	}
}

func TestSanitizeBranch(t *testing.T) {
	cases := map[string]string{
		"feature/foo":     "feature-foo",
		"feature/FOO_bar": "feature-foo-bar",
		"HHENG-568":       "hheng-568",
		"main":            "main",
		"---weird---":     "weird",
		"":                "branch",
	}
	for in, want := range cases {
		if got := sanitizeBranch(in); got != want {
			t.Errorf("sanitizeBranch(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAsDotenv(t *testing.T) {
	v := Version{
		SemVer: "1.2.3-feat.4", FullSemVer: "1.2.3-feat.4+4.abc1234",
		Major: 1, Minor: 2, Patch: 3,
		BranchName: `feat/it's-$(touch pwned)`, Sha: "abc1234def", ShortSha: "abc1234",
		IsPreRelease: true,
	}
	want := `HANKO_BRANCH='feat/it'\''s-$(touch pwned)'
HANKO_FULL_SEMVER=1.2.3-feat.4+4.abc1234
HANKO_IS_PRERELEASE=true
HANKO_MAJOR=1
HANKO_MINOR=2
HANKO_PATCH=3
HANKO_SEMVER=1.2.3-feat.4
HANKO_SHA=abc1234def
HANKO_SHORT_SHA=abc1234
`
	if got := v.AsDotenv(); got != want {
		t.Errorf("AsDotenv() =\n%s\nwant\n%s", got, want)
	}
}

// Sourcing the output must yield each value byte-for-byte, with no command substitution.
func TestAsDotenv_sourceRoundTrip(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh on PATH")
	}
	dir := t.TempDir()
	branches := []string{
		`feat/it's-$(touch pwned)`,
		"a`touch pwned`b",
		`x"y\z;&|<>*?~ #`,
		"",
	}
	for _, branch := range branches {
		v := Version{SemVer: "1.0.0", BranchName: branch}
		if err := os.WriteFile(filepath.Join(dir, "hanko.env"), []byte(v.AsDotenv()), 0o644); err != nil {
			t.Fatal(err)
		}
		c := exec.Command(sh, "-c", `. ./hanko.env && printf %s "$HANKO_BRANCH"`)
		c.Dir = dir
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("branch %q: sourcing failed: %v\n%s", branch, err, out)
		}
		if string(out) != branch {
			t.Errorf("branch %q: sourced HANKO_BRANCH = %q", branch, out)
		}
		if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
			t.Fatalf("branch %q: sourcing executed embedded command", branch)
		}
	}
}

// Field names of `--format json` and `--format gha` are a frozen output contract (D-006, ROADMAP M7).
// Adding a field means appending it here; renaming or removing one needs a v2.
func TestOutputFieldNamesFrozen(t *testing.T) {
	v := Version{
		Major: 1, Minor: 2, Patch: 3, PreRelease: "rc.1", BuildMetadata: "4.abc1234",
		SemVer: "1.2.3-rc.1", FullSemVer: "1.2.3-rc.1+4.abc1234",
		BranchName: "main", Sha: "abc1234def", ShortSha: "abc1234", CommitDate: "2026-12-19T00:00:00Z",
		IsPreRelease: true, AtReleaseTag: true,
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	wantJSON := []string{
		"branchName", "buildMetadata", "commitDate", "fullSemVer", "isPreRelease",
		"major", "minor", "patch", "preRelease", "semVer", "sha", "shortSha",
	}
	if got := slices.Sorted(maps.Keys(obj)); !slices.Equal(got, wantJSON) {
		t.Errorf("--format json keys = %v, want %v", got, wantJSON)
	}

	wantGHA := []string{"branch", "full", "is-prerelease", "major", "major-minor", "minor", "patch", "short-sha"}
	if got := slices.Sorted(maps.Keys(v.AsGHA())); !slices.Equal(got, wantGHA) {
		t.Errorf("--format gha keys = %v, want %v", got, wantGHA)
	}
}
