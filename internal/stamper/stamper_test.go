package stamper

import (
	"strings"
	"testing"
)

// stampV drives Stamp for the engines that only write the version.
func stampV(format string, content []byte, keys []string, version string) ([]byte, string, error) {
	return Stamp(Target{Format: format, Keys: keys}, content, Values{Version: version})
}

func TestStamp_nixSingleKey(t *testing.T) {
	in := `{
  packages.default = mkDerivation {
    version = "0.1.0";
  };
}
`
	out, desc, err := stampV("nix", []byte(in), []string{"version"}, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `version = "1.0.0";`) {
		t.Errorf("not rewritten:\n%s", out)
	}
	if !strings.Contains(desc, "version: 0.1.0 → 1.0.0") {
		t.Errorf("desc = %q", desc)
	}
}

func TestStamp_yamlMultipleKeys(t *testing.T) {
	in := `apiVersion: v2
name: demo
version: 0.5.0
appVersion: "0.5.0"
`
	out, desc, err := stampV("yaml", []byte(in), []string{"version", "appVersion"}, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, "version: 1.2.3\n") {
		t.Errorf("bare version not rewritten:\n%s", s)
	}
	if !strings.Contains(s, `appVersion: "1.2.3"`) {
		t.Errorf("quoted appVersion not rewritten:\n%s", s)
	}
	if !strings.Contains(desc, "version:") || !strings.Contains(desc, "appVersion:") {
		t.Errorf("desc = %q", desc)
	}
}

func TestStamp_yamlRefusesMissingKey(t *testing.T) {
	in := "apiVersion: v2\nname: demo\nversion: 0.5.0\n"
	_, _, err := stampV("yaml", []byte(in), []string{"version", "appVersion"}, "1.2.3")
	if err == nil {
		t.Fatal("expected error for missing appVersion")
	}
	if !strings.Contains(err.Error(), "appVersion") {
		t.Errorf("error should name the missing key: %s", err)
	}
}

func TestStamp_tomlNestedKey(t *testing.T) {
	in := `[project]
name = "demo"
version = "0.1.0"
description = "test"

[project.urls]
home = "https://example.invalid"
`
	out, desc, err := stampV("toml", []byte(in), []string{"project.version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `version = "9.9.9"`) {
		t.Errorf("project.version not rewritten:\n%s", s)
	}
	if !strings.Contains(s, `home = "https://example.invalid"`) {
		t.Errorf("unrelated url key was touched:\n%s", s)
	}
	if !strings.Contains(desc, "project.version: 0.1.0 → 9.9.9") {
		t.Errorf("desc = %q", desc)
	}
}

func TestStamp_tomlIgnoresKeyInOtherSection(t *testing.T) {
	// A `version` key in [tool.poetry] shouldn't be touched when we asked
	// for [project] section.
	in := `[project]
name = "demo"
version = "0.1.0"

[tool.poetry]
version = "0.2.0"
`
	out, _, err := stampV("toml", []byte(in), []string{"project.version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `version = "9.9.9"`) {
		t.Errorf("project.version not rewritten:\n%s", s)
	}
	if !strings.Contains(s, `version = "0.2.0"`) {
		t.Errorf("tool.poetry.version was wrongly touched:\n%s", s)
	}
}

func TestStamp_tomlTopLevelKey(t *testing.T) {
	// Cargo.toml has its version inside [package]; but some configs put
	// the version at the top before any section. Confirm top-level lookup
	// works when section is empty.
	in := `version = "0.1.0"
edition = "2021"
`
	out, _, err := stampV("toml", []byte(in), []string{"version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `version = "9.9.9"`) {
		t.Errorf("top-level version not rewritten:\n%s", out)
	}
}

func TestStamp_jsonSingleKey(t *testing.T) {
	in := `{
  "name": "demo",
  "version": "0.1.0",
  "description": "test"
}
`
	out, desc, err := stampV("json", []byte(in), []string{"version"}, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"version": "1.0.0"`) {
		t.Errorf("not rewritten:\n%s", out)
	}
	if !strings.Contains(desc, "version: 0.1.0 → 1.0.0") {
		t.Errorf("desc = %q", desc)
	}
}

func TestStamp_jsonRefusesMissingKey(t *testing.T) {
	in := `{
  "name": "demo"
}
`
	_, _, err := stampV("json", []byte(in), []string{"version"}, "1.0.0")
	if err == nil {
		t.Fatal("expected error for missing version key")
	}
}

func TestStamp_plainOverwritesEntireFile(t *testing.T) {
	in := "0.1.0\n"
	out, desc, err := stampV("plain", []byte(in), nil, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "1.2.3\n" {
		t.Errorf("plain output = %q, want %q", string(out), "1.2.3\n")
	}
	if !strings.Contains(desc, "0.1.0 → 1.2.3") {
		t.Errorf("desc = %q", desc)
	}
}

func TestStamp_plainHandlesMissingNewline(t *testing.T) {
	in := "0.1.0"
	out, _, err := stampV("plain", []byte(in), nil, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "1.2.3\n" {
		t.Errorf("plain output = %q, want trailing newline", string(out))
	}
}

func TestStamp_unknownFormat(t *testing.T) {
	_, _, err := stampV("xml", []byte("<v>0.1.0</v>"), []string{"v"}, "1.0.0")
	if err == nil {
		t.Fatal("expected error for unknown format")
	}
	if !strings.Contains(err.Error(), "unknown stamp format") {
		t.Errorf("error message: %s", err)
	}
}

func TestStamp_nixDivergentValuesRefused(t *testing.T) {
	// D-015: same multi-derivation refusal logic as cmd/stamp_nix.
	in := `{
  a = mkDerivation { version = "0.1.0"; };
  b = mkDerivation { version = "0.2.0"; };
}
`
	_, _, err := stampV("nix", []byte(in), []string{"version"}, "9.9.9")
	if err == nil {
		t.Fatal("expected error for divergent versions")
	}
}

func TestStamp_helmRewritesBothKeys(t *testing.T) {
	in := `apiVersion: v2
name: demo
version: 0.0.0
appVersion: "0.0.0"
`
	out, desc, err := stampV("helm", []byte(in), nil, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	want := `apiVersion: v2
name: demo
version: 1.2.3
appVersion: "1.2.3"
`
	if string(out) != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
	if !strings.Contains(desc, "version:") || !strings.Contains(desc, "appVersion:") {
		t.Errorf("desc = %q", desc)
	}
}

func TestStamp_helmForcesQuotedAppVersionWhenBare(t *testing.T) {
	// Helm convention: appVersion is a string. If the file declared it bare,
	// rewrite it quoted to keep YAML parsers from misreading numeric-looking
	// values.
	in := `apiVersion: v2
name: demo
version: 0.0.0
appVersion: 0.0.0
`
	out, _, err := stampV("helm", []byte(in), nil, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `appVersion: "1.2.3"`) {
		t.Errorf("expected appVersion to come back quoted:\n%s", s)
	}
	if !strings.Contains(s, "version: 1.2.3\n") {
		t.Errorf("expected version to stay bare:\n%s", s)
	}
}

func TestStamp_helmPreservesCommentsAndOrder(t *testing.T) {
	in := `# top comment
apiVersion: v2
appVersion: "0.5.0"   # bumped by hanko
name: demo
version: 0.5.0  # also bumped
type: application
`
	out, _, err := stampV("helm", []byte(in), nil, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `# top comment`) {
		t.Errorf("top comment lost:\n%s", s)
	}
	if !strings.Contains(s, `# bumped by hanko`) {
		t.Errorf("trailing comment lost:\n%s", s)
	}
	if !strings.Contains(s, `appVersion: "9.9.9"`) || !strings.Contains(s, `version: 9.9.9`) {
		t.Errorf("keys not rewritten:\n%s", s)
	}
}

func TestStamp_helmIdempotent(t *testing.T) {
	in := "apiVersion: v2\nversion: 1.2.3\nappVersion: \"1.2.3\"\n"
	out, _, err := stampV("helm", []byte(in), nil, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Errorf("expected no-op when version unchanged:\nin:  %q\nout: %q", in, out)
	}
}

func TestStamp_helmRefusesMissingKey(t *testing.T) {
	cases := map[string]string{
		"missing version":    "apiVersion: v2\nname: demo\nappVersion: \"0.0.0\"\n",
		"missing appVersion": "apiVersion: v2\nname: demo\nversion: 0.0.0\n",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := stampV("helm", []byte(in), nil, "1.0.0")
			if err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

func TestFormatHasFixedKeys(t *testing.T) {
	for _, f := range []string{"helm", "plain", "text"} {
		if !FormatHasFixedKeys(f) {
			t.Errorf("FormatHasFixedKeys(%q) = false, want true", f)
		}
	}
	for _, f := range []string{"yaml", "yml", "toml", "json", "nix", "go", "bogus"} {
		if FormatHasFixedKeys(f) {
			t.Errorf("FormatHasFixedKeys(%q) = true, want false", f)
		}
	}
}

// --- go engine --------------------------------------------------------------

func TestStamp_goConstBasic(t *testing.T) {
	in := `package common

const Version = "0.1.0"
`
	out, desc, err := stampV("go", []byte(in), []string{"Version"}, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `const Version = "1.2.3"`) {
		t.Errorf("not rewritten:\n%s", out)
	}
	if desc != "Version: 0.1.0 → 1.2.3" {
		t.Errorf("desc = %q", desc)
	}
}

func TestStamp_goVarDeclaration(t *testing.T) {
	in := `package main

var Version = "0.1.0"
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `var Version = "2.0.0"`) {
		t.Errorf("var declaration not rewritten:\n%s", out)
	}
}

func TestStamp_goTypedConst(t *testing.T) {
	in := `package common

const Version string = "0.1.0"
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "3.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `const Version string = "3.0.0"`) {
		t.Errorf("typed const not rewritten:\n%s", out)
	}
}

func TestStamp_goTypedVar(t *testing.T) {
	in := `package main

var Version string = "0.1.0"
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "3.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `var Version string = "3.0.0"`) {
		t.Errorf("typed var not rewritten:\n%s", out)
	}
}

func TestStamp_goHubcapStyle(t *testing.T) {
	// Mirrors internal/common/version.go in hubcap — the real-world target.
	in := `package common

// Canonical version number.
// Advertised as the MCP server's Implementation.Version.
const Version = "0.1.0"
`
	out, desc, err := stampV("go", []byte(in), []string{"Version"}, "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `const Version = "0.2.0"`) {
		t.Errorf("version not rewritten:\n%s", s)
	}
	if strings.Contains(s, `"0.1.0"`) {
		t.Errorf("old value still present:\n%s", s)
	}
	if !strings.Contains(s, "// Canonical version number.") {
		t.Errorf("comment above declaration was lost:\n%s", s)
	}
	if desc != "Version: 0.1.0 → 0.2.0" {
		t.Errorf("desc = %q", desc)
	}
}

func TestStamp_goPreservesTrailingComment(t *testing.T) {
	in := `package main

const Version = "0.1.0" // set by hanko stamp
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `const Version = "9.9.9" // set by hanko stamp`) {
		t.Errorf("trailing comment lost or value not rewritten:\n%s", s)
	}
}

func TestStamp_goIdempotent(t *testing.T) {
	in := `package common

const Version = "1.2.3"
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Errorf("expected no-op when version unchanged:\nin:  %q\nout: %q", in, string(out))
	}
}

func TestStamp_goRefusesMissingKey(t *testing.T) {
	in := `package common

const AppVersion = "0.1.0"
`
	_, _, err := stampV("go", []byte(in), []string{"Version"}, "1.0.0")
	if err == nil {
		t.Fatal("expected error for missing Version declaration")
	}
	if !strings.Contains(err.Error(), "Version") {
		t.Errorf("error should name the missing key: %s", err)
	}
}

func TestStamp_goDifferentKeyNotTouched(t *testing.T) {
	// AppVersion and Version are distinct identifiers.
	in := `package main

const AppVersion = "0.1.0"
const Version = "0.1.0"
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `const AppVersion = "0.1.0"`) {
		t.Errorf("AppVersion was incorrectly rewritten:\n%s", s)
	}
	if !strings.Contains(s, `const Version = "9.9.9"`) {
		t.Errorf("Version was not rewritten:\n%s", s)
	}
}

func TestStamp_goSuffixedNameNotTouched(t *testing.T) {
	// VersionBeta must not match when the key is "Version" (word boundary).
	in := `package main

const VersionBeta = "0.1.0-beta"
const Version = "0.1.0"
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `const VersionBeta = "0.1.0-beta"`) {
		t.Errorf("VersionBeta was incorrectly rewritten:\n%s", s)
	}
	if !strings.Contains(s, `const Version = "9.9.9"`) {
		t.Errorf("Version was not rewritten:\n%s", s)
	}
}

func TestStamp_goCommentedOutDeclarationNotTouched(t *testing.T) {
	// A commented-out declaration must not be matched.
	in := `package main

// const Version = "0.0.0"
const Version = "0.1.0"
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `// const Version = "0.0.0"`) {
		t.Errorf("commented declaration was altered:\n%s", s)
	}
	if !strings.Contains(s, `const Version = "9.9.9"`) {
		t.Errorf("live declaration not rewritten:\n%s", s)
	}
}

func TestStamp_goMultipleDeclsSameValueAllRewritten(t *testing.T) {
	// Two identical declarations (unusual, but possible in generated files)
	// should both be rewritten when they share the same current value.
	in := `package main

const Version = "0.1.0"

// second copy in generated block
const Version = "0.1.0"
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if got := strings.Count(s, `const Version = "9.9.9"`); got != 2 {
		t.Errorf("expected 2 lines rewritten, got %d:\n%s", got, s)
	}
	if strings.Contains(s, `"0.1.0"`) {
		t.Errorf("old value still present:\n%s", s)
	}
}

func TestStamp_goDivergentDuplicatesRefused(t *testing.T) {
	// Two declarations with different values are ambiguous — refuse rather
	// than guess which one the user intended to update.
	in := `package main

const Version = "0.1.0"
const Version = "0.2.0"
`
	_, _, err := stampV("go", []byte(in), []string{"Version"}, "9.9.9")
	if err == nil {
		t.Fatal("expected error for divergent duplicate declarations")
	}
	if !strings.Contains(err.Error(), "Version") {
		t.Errorf("error should name the conflicting key: %s", err)
	}
	if !strings.Contains(err.Error(), "0.1.0") || !strings.Contains(err.Error(), "0.2.0") {
		t.Errorf("error should show both conflicting values: %s", err)
	}
}

func TestStamp_goMultipleKeys(t *testing.T) {
	// Multiple keys in a single file each get stamped.
	in := `package main

const Version = "0.1.0"
const BuildDate = "2024-01-01"
`
	out, desc, err := stampV("go", []byte(in), []string{"Version", "BuildDate"}, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `const Version = "1.0.0"`) {
		t.Errorf("Version not rewritten:\n%s", s)
	}
	if !strings.Contains(s, `const BuildDate = "1.0.0"`) {
		t.Errorf("BuildDate not rewritten:\n%s", s)
	}
	if !strings.Contains(desc, "Version:") || !strings.Contains(desc, "BuildDate:") {
		t.Errorf("desc missing keys: %q", desc)
	}
}

func TestStamp_goStringLiteralInCodeNotTouched(t *testing.T) {
	// A string containing the pattern inside a function body is not a
	// top-level declaration and must not be matched.
	in := `package main

const Version = "0.1.0"

func describe() string {
	return "const Version = \"old\""
}
`
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `const Version = "9.9.9"`) {
		t.Errorf("declaration not rewritten:\n%s", s)
	}
	// The string inside describe() uses escaped quotes so it won't match the
	// regex anyway, but verify the function body is intact.
	if !strings.Contains(s, "func describe()") {
		t.Errorf("function body was altered:\n%s", s)
	}
}

func TestStamp_goViaStampDispatch(t *testing.T) {
	// Verify the "go" case is wired in Stamp().
	in := "package main\n\nconst Version = \"0.0.1\"\n"
	out, _, err := stampV("go", []byte(in), []string{"Version"}, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `const Version = "1.0.0"`) {
		t.Errorf("dispatch did not reach go engine:\n%s", out)
	}
}

func TestStamp_nixMultipleKeysIndependently(t *testing.T) {
	// User explicitly asks for two different keys; each gets its own
	// match-and-update pass.
	in := `{
  version = "0.1.0";
  appVersion = "0.1.0";
}
`
	out, _, err := stampV("nix", []byte(in), []string{"version", "appVersion"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `version = "9.9.9";`) || !strings.Contains(s, `appVersion = "9.9.9";`) {
		t.Errorf("expected both keys rewritten:\n%s", s)
	}
}

func TestStamp_nixPreservesCommentsAndOrder(t *testing.T) {
	in := `{
  # top-level comment
  outputs = _: {
    pkg = mkDerivation {
      version = "0.5.0"; # bumped by hanko
      pname = "demo";
    };
  };
}
`
	out, _, err := stampV("nix", []byte(in), []string{"version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, "# top-level comment") {
		t.Errorf("top comment lost:\n%s", s)
	}
	if !strings.Contains(s, "# bumped by hanko") {
		t.Errorf("trailing comment lost:\n%s", s)
	}
	if !strings.Contains(s, `version = "9.9.9";`) {
		t.Errorf("version not rewritten:\n%s", s)
	}
}

func TestStamp_nixMultipleMatchingValuesAllReplaced(t *testing.T) {
	// D-015: when a flake has multiple derivations sharing the same value
	// for a key, every matching line is rewritten.
	in := `{
  packages.first = mkDerivation {
    pname = "first";
    version = "0.1.0";
  };
  packages.second = mkDerivation {
    pname = "second";
    version = "0.1.0";
  };
}
`
	out, _, err := stampV("nix", []byte(in), []string{"version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if got := strings.Count(s, `version = "9.9.9";`); got != 2 {
		t.Errorf("expected 2 lines rewritten, got %d:\n%s", got, s)
	}
	if strings.Contains(s, `version = "0.1.0";`) {
		t.Errorf("no version lines should remain at the old value:\n%s", s)
	}
}

func TestStamp_nixIdempotent(t *testing.T) {
	in := `{
  version = "1.2.3";
}
`
	out, _, err := stampV("nix", []byte(in), []string{"version"}, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Errorf("expected no-op when value unchanged:\nin:  %q\nout: %q", in, out)
	}
}

func TestStamp_nixErrorsIfMissing(t *testing.T) {
	in := `{
  pname = "demo";
}
`
	_, _, err := stampV("nix", []byte(in), []string{"version"}, "1.0.0")
	if err == nil {
		t.Error("expected error when key is absent, got nil")
	}
}

func TestStamp_nixSkipsNonStringValueLines(t *testing.T) {
	// A `version` attr whose value isn't a string literal (function call,
	// path, let-binding ref) shouldn't match the engine — the regex
	// requires `"..."`. The string-valued sibling still gets rewritten.
	in := `{
  version = pkgs.lib.fileContents ./VERSION;
  package = mkDerivation {
    version = "0.1.0";
  };
}
`
	out, _, err := stampV("nix", []byte(in), []string{"version"}, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `version = pkgs.lib.fileContents`) {
		t.Errorf("function-valued version was altered:\n%s", s)
	}
	if !strings.Contains(s, `version = "9.9.9";`) {
		t.Errorf("string-valued version not rewritten:\n%s", s)
	}
}
