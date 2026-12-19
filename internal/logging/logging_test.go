package logging

import (
	"bufio"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/adrg/xdg"
)

// setCacheHome points xdg.CacheHome at dir for the duration of the test and restores slog.Default afterwards.
func setCacheHome(t *testing.T, dir string) {
	t.Helper()
	prev := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(prev)
	})
	// xdg caches paths at package init, so re-read the environment now and again after t.Setenv restores it.
	// Registered before t.Setenv because cleanups run LIFO.
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_CACHE_HOME", dir)
	xdg.Reload()
}

func logPath(cache string) string {
	return filepath.Join(cache, "hanko", "logs", "hanko.log")
}

// readMessages returns the "msg" field of every JSON line in path.
func readMessages(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open log: %v", err)
	}
	defer func() { _ = f.Close() }()

	var msgs []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var rec map[string]any
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatalf("log line %q is not JSON: %v", sc.Text(), err)
		}
		msg, _ := rec["msg"].(string)
		msgs = append(msgs, msg)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan log: %v", err)
	}
	return msgs
}

func TestInitWritesJSONAtDebug(t *testing.T) {
	cache := t.TempDir()
	setCacheHome(t, cache)

	cleanup, err := Init()
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	slog.Debug("hello from test", "k", "v")
	cleanup()

	data, err := os.ReadFile(logPath(cache))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var rec map[string]any
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatalf("log is not a single JSON line: %v\n%s", err, data)
	}
	if rec["msg"] != "hello from test" {
		t.Errorf("msg = %v, want %q", rec["msg"], "hello from test")
	}
	if rec["level"] != "DEBUG" {
		t.Errorf("level = %v, want DEBUG", rec["level"])
	}
	if rec["k"] != "v" {
		t.Errorf("k = %v, want %q", rec["k"], "v")
	}
}

func TestInitAppends(t *testing.T) {
	cache := t.TempDir()
	setCacheHome(t, cache)

	for _, msg := range []string{"first", "second"} {
		cleanup, err := Init()
		if err != nil {
			t.Fatalf("Init: %v", err)
		}
		slog.Info(msg)
		cleanup()
	}

	got := readMessages(t, logPath(cache))
	if len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Errorf("messages = %q, want [first second]", got)
	}
}

func TestInitErrors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T) string // returns XDG_CACHE_HOME
	}{
		{
			// MkdirAll fails because a path component is a regular file.
			name: "logs dir under a regular file",
			setup: func(t *testing.T) string {
				file := filepath.Join(t.TempDir(), "not-a-dir")
				if err := os.WriteFile(file, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				return filepath.Join(file, "cache")
			},
		},
		{
			// OpenFile fails because hanko.log is a directory.
			name: "log file is a directory",
			setup: func(t *testing.T) string {
				cache := t.TempDir()
				if err := os.MkdirAll(logPath(cache), 0o755); err != nil {
					t.Fatal(err)
				}
				return cache
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setCacheHome(t, tt.setup(t))
			before := slog.Default()

			cleanup, err := Init()
			if err == nil {
				t.Fatal("Init succeeded, want error")
			}
			if cleanup == nil {
				t.Fatal("cleanup is nil, want no-op func")
			}
			cleanup()
			if slog.Default() != before {
				t.Error("Init replaced slog.Default on error")
			}
		})
	}
}
