package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dmallubhotla/hanko/internal/config"
	"github.com/dmallubhotla/hanko/internal/stamper"
	"github.com/dmallubhotla/hanko/internal/version"
	"github.com/spf13/cobra"
)

var stampDryRun bool

var stampCmd = &cobra.Command{
	Use:     "stamp [format]",
	Short:   "Apply declared stamp-targets, optionally filtered by format",
	GroupID: "stamp",
	Long: `Reads ` + "`stamp-targets:`" + ` from ` + "`.hanko.yaml`" + ` and updates each declared file to the current computed version.

With a positional ` + "`[format]`" + ` argument, only targets whose ` + "`format:`" + ` matches are stamped — useful as a build-step that touches only one kind of file (` + "`hanko stamp helm`" + `, ` + "`hanko stamp nix`" + `, etc.). If no targets match the filter, hanko errors rather than silently no-op.

For build-time emitters that print to stdout (Go ldflags, container tags, OCI labels), see ` + "`hanko version go-ldflags`" + ` and ` + "`hanko version docker tags|labels`" + `.

` + "`--dry-run`" + ` prints each target's summary and a unified diff of the lines it would change, without writing.

` + "`format: dockerfile-labels`" + ` rewrites existing ` + "`LABEL org.opencontainers.image.*`" + ` values (version, revision, created, plus any ` + "`labels:`" + ` from config). It records HEAD's identity, so run it at build time; ` + "`hanko seal`" + ` skips it.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		filter := ""
		if len(args) == 1 {
			filter = args[0]
		}
		return runStampTargets(filter)
	},
}

func runStampTargets(filter string) error {
	cfg, err := config.Load(repoPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if len(cfg.StampTargets) == 0 {
		return fmt.Errorf("no `stamp-targets:` declared in %s — add targets to .hanko.yaml", configSourceOrDefault(cfg))
	}
	targets := cfg.StampTargets
	if filter != "" {
		targets = filterTargetsByFormat(cfg.StampTargets, filter)
		if len(targets) == 0 {
			return fmt.Errorf("no `stamp-targets:` with format %q in %s", filter, configSourceOrDefault(cfg))
		}
	}
	v, err := resolveVersion("")
	if err != nil {
		return err
	}
	return applyStampTargets(targets, v, stampDryRun)
}

// filterTargetsByFormat returns the subset of targets whose Format matches
// the given filter exactly. No alias collapsing (e.g. yaml/yml are distinct
// here, matching whatever the user wrote in `.hanko.yaml`).
func filterTargetsByFormat(targets []config.StampTarget, format string) []config.StampTarget {
	var out []config.StampTarget
	for _, t := range targets {
		if t.Format == format {
			out = append(out, t)
		}
	}
	return out
}

// applyStampTargets stamps every target, or with dryRun prints each one's summary and diff.
// All engines run before any file is written, so a target the engine refuses leaves every file untouched.
func applyStampTargets(targets []config.StampTarget, v version.Version, dryRun bool) error {
	vals := stamper.Values{Version: v.SemVer, Revision: v.Sha, Created: v.CommitDate}
	type result struct {
		t             config.StampTarget
		abs, desc     string
		orig, updated []byte
	}
	var results []result
	for _, t := range targets {
		eng := t.Engine()
		// Some engines (plain, helm, dockerfile-labels) determine their own keys.
		if !stamper.FormatHasFixedKeys(t.Format) && len(eng.Keys) == 0 {
			return fmt.Errorf("stamp-target %q (%s): `key` or `keys` required", t.Path, t.Format)
		}
		abs := t.Path
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(repoPath, t.Path)
		}
		orig, err := os.ReadFile(abs)
		if err != nil {
			return fmt.Errorf("read %s: %w", t.Path, err)
		}
		updated, desc, err := stamper.Stamp(eng, orig, vals)
		if err != nil {
			return fmt.Errorf("%s: %w", t.Path, err)
		}
		results = append(results, result{t, abs, desc, orig, updated})
	}
	for _, r := range results {
		if dryRun {
			fmt.Printf("%s (%s): %s\n", r.t.Path, r.t.Format, r.desc)
			fmt.Print(lineDiff(r.t.Path, r.orig, r.updated))
			continue
		}
		if !bytes.Equal(r.orig, r.updated) {
			if err := os.WriteFile(r.abs, r.updated, 0o644); err != nil {
				return fmt.Errorf("write %s: %w", r.t.Path, err)
			}
		}
		fmt.Printf("%s: %s\n", r.t.Path, r.desc)
	}
	return nil
}

// lineDiff renders a zero-context unified diff of a stamp.
// The engines rewrite lines in place, so equal line counts pair up line by line; otherwise (plain) the whole file is one hunk.
func lineDiff(path string, before, after []byte) string {
	if bytes.Equal(before, after) {
		return "  (no change)\n"
	}
	a, b := diffLines(before), diffLines(after)
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- a/%s\n+++ b/%s\n", path, path)
	hunk := func(start int, old, new []string) {
		fmt.Fprintf(&sb, "@@ -%s +%s @@\n", hunkRange(start, len(old)), hunkRange(start, len(new)))
		for _, l := range old {
			sb.WriteString("-" + l + "\n")
		}
		for _, l := range new {
			sb.WriteString("+" + l + "\n")
		}
	}
	if len(a) != len(b) {
		hunk(1, a, b)
		return sb.String()
	}
	for i := 0; i < len(a); {
		if a[i] == b[i] {
			i++
			continue
		}
		j := i
		for j < len(a) && a[j] != b[j] {
			j++
		}
		hunk(i+1, a[i:j], b[i:j])
		i = j
	}
	return sb.String()
}

// diffLines splits content into lines, dropping the empty element after a trailing newline.
func diffLines(content []byte) []string {
	s := strings.TrimSuffix(string(content), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func hunkRange(start, n int) string {
	switch n {
	case 1:
		return fmt.Sprint(start)
	case 0:
		return fmt.Sprintf("%d,0", start-1)
	}
	return fmt.Sprintf("%d,%d", start, n)
}

func configSourceOrDefault(cfg *config.Config) string {
	if cfg.Source != "" {
		return cfg.Source
	}
	return "(no .hanko.yaml; using defaults)"
}

func init() {
	stampCmd.Flags().BoolVar(&stampDryRun, "dry-run", false, "print per-target changes without writing")
	rootCmd.AddCommand(stampCmd)
}
