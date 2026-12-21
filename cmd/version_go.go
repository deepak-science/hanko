package cmd

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dmallubhotla/hanko/internal/version"
)

var (
	versionGoLdflagsPackage string
	versionGoLdflagsVars    []string
)

var versionGoLdflagsCmd = &cobra.Command{
	Use:   "go-ldflags",
	Short: "Emit -ldflags for stamping a Go binary at build time",
	Long: `Emit a single line of -X flags suitable for splicing into
` + "`go build -ldflags \"$(hanko version go-ldflags)\" ./...`" + `.

By default stamps three variables on package "main": version (full SemVer),
commit (full SHA), date (committer date of HEAD). Pass --package to stamp a
different import path.

` + "`--var name=value`" + ` stamps an extra string variable on the same package;
repeatable. The name must be a Go identifier and may not repeat, nor reuse
version, commit or date. The value is literal (everything after the first
"="); one containing spaces or tabs is quoted for the go command's -ldflags
parser. Extra vars follow the three built-ins, sorted by name, so the output
does not depend on flag order.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		v, err := resolveVersion("")
		if err != nil {
			return err
		}
		out, err := goLdflags(v, versionGoLdflagsPackage, versionGoLdflagsVars)
		if err != nil {
			return err
		}
		fmt.Println(out)
		return nil
	},
}

// builtinLdflagsVars are the variables every go-ldflags invocation stamps, in
// output order.
var builtinLdflagsVars = []string{"version", "commit", "date"}

// goLdflags renders the -X flags for v on pkg plus the caller's extra
// `name=value` vars. Built-ins come first in fixed order, extras after them
// sorted by name. Every input is validated before anything is rendered, so a
// bad --var fails the command instead of silently mis-stamping the binary.
func goLdflags(v version.Version, pkg string, extras []string) (string, error) {
	if err := validateLdflagsPackage(pkg); err != nil {
		return "", err
	}
	values := map[string]string{
		"version": v.SemVer,
		"commit":  v.Sha,
		"date":    v.CommitDate,
	}
	var names []string
	for _, raw := range extras {
		name, value, ok := strings.Cut(raw, "=")
		if !ok {
			return "", fmt.Errorf("--var %q: want name=value", raw)
		}
		if !isGoIdentifier(name) {
			return "", fmt.Errorf("--var %q: name %q is not a Go identifier", raw, name)
		}
		if isBuiltinLdflagsVar(name) {
			return "", fmt.Errorf("--var %q: %q is stamped by default (built-ins: %s)", raw, name, strings.Join(builtinLdflagsVars, ", "))
		}
		if _, dup := values[name]; dup {
			return "", fmt.Errorf("--var %q: %q given more than once", raw, name)
		}
		values[name] = value
		names = append(names, name)
	}
	sort.Strings(names)

	parts := make([]string, 0, 2*(len(builtinLdflagsVars)+len(names)))
	for _, name := range append(append([]string{}, builtinLdflagsVars...), names...) {
		field, err := quoteLdflagsField(pkg + "." + name + "=" + values[name])
		if err != nil {
			return "", fmt.Errorf("stamping %s.%s: %w", pkg, name, err)
		}
		parts = append(parts, "-X", field)
	}
	return strings.Join(parts, " "), nil
}

func isBuiltinLdflagsVar(name string) bool {
	for _, b := range builtinLdflagsVars {
		if b == name {
			return true
		}
	}
	return false
}

// isGoIdentifier reports whether s is a Go identifier (letter or underscore,
// then letters, digits, underscores). Keywords are rejected: they can't name
// a package-level variable.
func isGoIdentifier(s string) bool {
	if s == "" || goKeywords[s] {
		return false
	}
	for i, r := range s {
		if r == '_' || unicode.IsLetter(r) || (i > 0 && unicode.IsDigit(r)) {
			continue
		}
		return false
	}
	return true
}

var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true,
	"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
	"func": true, "go": true, "goto": true, "if": true, "import": true,
	"interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true,
}

// validateLdflagsPackage rejects package paths the linker's -X can't take or
// that would need quoting: -X splits at the first "=", and an import path
// never holds whitespace or quotes.
func validateLdflagsPackage(pkg string) error {
	if pkg == "" {
		return fmt.Errorf("--package must not be empty")
	}
	if i := strings.IndexFunc(pkg, func(r rune) bool {
		return r == '=' || r == '\'' || r == '"' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r)
	}); i >= 0 {
		r, _ := utf8.DecodeRuneInString(pkg[i:])
		return fmt.Errorf("--package %q: %q is not allowed in an import path", pkg, r)
	}
	return nil
}

// quoteLdflagsField makes field survive the go command's -ldflags splitting
// (cmd/internal/quoted.Split): fields are whitespace-separated, and a field
// that *starts* with ' or " runs to the next matching quote, with no escapes.
// So a field is emitted bare when it has no whitespace and doesn't start with
// a quote, else wrapped in whichever quote it doesn't contain. A field holding
// both quote kinds plus whitespace has no encoding and is an error, as is a
// newline or other control character (the output is one line by contract).
//
// The -X field always starts with the package path, which validation keeps
// free of quotes, so in practice only whitespace in a value triggers quoting.
func quoteLdflagsField(field string) (string, error) {
	if i := strings.IndexFunc(field, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }); i >= 0 {
		r, _ := utf8.DecodeRuneInString(field[i:])
		return "", fmt.Errorf("value contains control character %q; -ldflags output is a single line", r)
	}
	needs := strings.ContainsAny(field, " \t") || strings.HasPrefix(field, "'") || strings.HasPrefix(field, `"`)
	if !needs {
		return field, nil
	}
	switch {
	case !strings.Contains(field, "'"):
		return "'" + field + "'", nil
	case !strings.Contains(field, `"`):
		return `"` + field + `"`, nil
	default:
		return "", fmt.Errorf("value contains whitespace and both ' and \"; the go command's -ldflags quoting can't express that")
	}
}

func init() {
	versionGoLdflagsCmd.Flags().StringVar(&versionGoLdflagsPackage, "package", "main", "Go import path of the package whose variables get stamped")
	// StringArray, not StringSlice: a slice flag splits on commas, which would
	// cut values like "a,b" in two.
	versionGoLdflagsCmd.Flags().StringArrayVar(&versionGoLdflagsVars, "var", nil, "extra `name=value` string var to stamp on --package (repeatable)")
	versionCmd.AddCommand(versionGoLdflagsCmd)
}
