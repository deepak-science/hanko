package perf

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dmallubhotla/hanko/cmd"
)

const reexecEnv = "HANKO_PERF_REEXEC"

// hankoBin is the executable the benchmarks invoke as hanko.
var hankoBin string

func TestMain(m *testing.M) {
	if os.Getenv(reexecEnv) == "1" {
		cmd.Execute()
		os.Exit(0)
	}
	home, err := setup()
	if err != nil {
		fmt.Fprintln(os.Stderr, "perf setup:", err)
		os.Exit(2)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

// setup mirrors test/smoke: pick the hanko binary and isolate git and hanko's log dir from the developer's home.
func setup() (string, error) {
	if bin := os.Getenv("HANKO"); bin != "" {
		// go test runs in the package dir, so a relative HANKO is read from the module root, where it was typed.
		if !filepath.IsAbs(bin) {
			bin = filepath.Join("..", "..", bin)
		}
		abs, err := filepath.Abs(bin)
		if err != nil {
			return "", err
		}
		hankoBin = abs
	} else {
		self, err := os.Executable()
		if err != nil {
			return "", err
		}
		hankoBin = self
		if err := os.Setenv(reexecEnv, "1"); err != nil {
			return "", err
		}
	}
	home, err := os.MkdirTemp("", "hanko-perf-home-")
	if err != nil {
		return "", err
	}
	for k, v := range map[string]string{
		"HOME":                home,
		"XDG_CACHE_HOME":      filepath.Join(home, ".cache"),
		"GIT_CONFIG_NOSYSTEM": "1",
	} {
		if err := os.Setenv(k, v); err != nil {
			return home, err
		}
	}
	return home, nil
}

const (
	numCommits = 10_000
	// Last tag is 1000 commits behind HEAD, so the bump strategy has a real range of conventional commits to scan.
	wantVersion = "1.3.0"
)

var tags = map[int]string{1: "v0.1.0", 2_500: "v1.0.0", 6_000: "v1.1.0", 9_000: "v1.2.0"}

// buildRepo writes a linear numCommits-commit history on main via one `git fast-import`, which takes seconds where 10k `git commit` calls take minutes.
func buildRepo(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	git := func(stdin []byte, args ...string) {
		b.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Stdin = bytes.NewReader(stdin)
		if out, err := c.CombinedOutput(); err != nil {
			b.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	git(nil, "init", "-q", "--initial-branch=main")

	var s []byte
	data := func(d string) { s = fmt.Appendf(s, "data %d\n%s\n", len(d), d) }
	const epoch = 1_700_000_000
	for i := 1; i <= numCommits; i++ {
		s = fmt.Appendf(s, "commit refs/heads/main\nmark :%d\n", i)
		s = fmt.Appendf(s, "committer test <test@example.invalid> %d +0000\n", epoch+i*60)
		kind := "fix"
		if i%10 == 0 {
			kind = "feat"
		}
		data(fmt.Sprintf("%s: change %d\n\nBody line for commit %d.", kind, i, i))
		if i > 1 {
			s = fmt.Appendf(s, "from :%d\n", i-1)
		}
		// Touch a rotating set of files so the tree is non-trivial without making the import slow.
		s = fmt.Appendf(s, "M 644 inline src/file%03d.txt\n", i%200)
		data(fmt.Sprintf("content %d", i))
		if tag, ok := tags[i]; ok {
			s = fmt.Appendf(s, "reset refs/tags/%s\nfrom :%d\n", tag, i)
		}
	}
	git(s, "fast-import", "--quiet")
	// fast-import leaves the index empty; check out HEAD so `git status` sees a clean tree.
	git(nil, "reset", "-q", "--hard")
	// Pack like a real clone would be, so timings aren't dominated by loose-object lookups.
	git(nil, "gc", "-q")
	return dir
}

// BenchmarkVersionColdStart times end-to-end `hanko version` processes on a 10k-commit repo.
// It reports median-ms and p95-ms alongside ns/op, since cold-start tails matter more than the mean.
func BenchmarkVersionColdStart(b *testing.B) {
	dir := buildRepo(b)
	run := func() string {
		out, err := exec.Command(hankoBin, "--repo", dir, "version").CombinedOutput()
		if err != nil {
			b.Fatalf("hanko version: %v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run(); got != wantVersion {
		b.Fatalf("hanko version on the synthetic repo: want %q, got %q", wantVersion, got)
	}

	var samples []time.Duration
	for b.Loop() {
		start := time.Now()
		run()
		samples = append(samples, time.Since(start))
	}
	slices.Sort(samples)
	pct := func(p float64) float64 {
		return float64(samples[int(p*float64(len(samples)-1))].Microseconds()) / 1000
	}
	b.ReportMetric(pct(0.50), "median-ms")
	b.ReportMetric(pct(0.95), "p95-ms")
}
