package testrepo

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const (
	shimRealEnv   = "HANKO_GIT_SHIM_REAL"
	shimMatchEnv  = "HANKO_GIT_SHIM_MATCH"
	shimStdoutEnv = "HANKO_GIT_SHIM_STDOUT"
	shimStderrEnv = "HANKO_GIT_SHIM_STDERR"
	shimExitEnv   = "HANKO_GIT_SHIM_EXIT"
)

// Shim is a canned answer for git calls whose space-joined arguments contain Match.
type Shim struct {
	Match          string
	Stdout, Stderr string
	Exit           int
}

// GitShim returns env entries that put a `git` ahead of the real one on PATH, answering with s when its arguments contain s.Match and running the real git otherwise.
// The shim is a copy of the running test binary rather than a shell script, so it is found on Windows too; the package's TestMain must call RunGitShimIfRequested first.
func GitShim(t *testing.T, s Shim) []string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if real, err = filepath.Abs(real); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	name := "git"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := copyExecutable(self, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	return []string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		shimRealEnv + "=" + real,
		shimMatchEnv + "=" + s.Match,
		shimStdoutEnv + "=" + s.Stdout,
		shimStderrEnv + "=" + s.Stderr,
		shimExitEnv + "=" + strconv.Itoa(s.Exit),
	}
}

// RunGitShimIfRequested acts as git and exits when this process was started as a GitShim; otherwise it returns.
func RunGitShimIfRequested() {
	real := os.Getenv(shimRealEnv)
	if real == "" {
		return
	}
	// The shim env also reaches processes that only call git, such as the smoke tests' re-exec'd hanko, so key off the copy's name too.
	self, err := os.Executable()
	if err != nil || strings.TrimSuffix(filepath.Base(self), ".exe") != "git" {
		return
	}
	if strings.Contains(strings.Join(os.Args[1:], " "), os.Getenv(shimMatchEnv)) {
		_, _ = fmt.Fprint(os.Stdout, os.Getenv(shimStdoutEnv))
		_, _ = fmt.Fprint(os.Stderr, os.Getenv(shimStderrEnv))
		code, _ := strconv.Atoi(os.Getenv(shimExitEnv))
		os.Exit(code)
	}
	c := exec.Command(real, os.Args[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			os.Exit(ee.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "git shim:", err)
		os.Exit(127)
	}
	os.Exit(0)
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
