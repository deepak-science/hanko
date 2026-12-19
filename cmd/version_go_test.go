package cmd

import (
	"strings"
	"testing"

	"github.com/dmallubhotla/hanko/internal/version"
)

func TestGoLdflags(t *testing.T) {
	v := version.Version{SemVer: "1.2.3", Sha: "abc123", CommitDate: "2026-01-01T00:00:00Z"}
	const base = "-X main.version=1.2.3 -X main.commit=abc123 -X main.date=2026-01-01T00:00:00Z"

	cases := []struct {
		name    string
		pkg     string
		vars    []string
		want    string
		wantErr string
	}{
		{name: "built-ins only", pkg: "main", want: base},
		{
			name: "custom package applies to extras too",
			pkg:  "example.com/foo/internal/build",
			vars: []string{"builtBy=ci"},
			want: "-X example.com/foo/internal/build.version=1.2.3 -X example.com/foo/internal/build.commit=abc123 " +
				"-X example.com/foo/internal/build.date=2026-01-01T00:00:00Z -X example.com/foo/internal/build.builtBy=ci",
		},
		{
			name: "extras sorted by name after built-ins, regardless of flag order",
			pkg:  "main",
			vars: []string{"zeta=z", "Alpha=a", "mid=m"},
			want: base + " -X main.Alpha=a -X main.mid=m -X main.zeta=z",
		},
		{name: "empty value", pkg: "main", vars: []string{"tag="}, want: base + " -X main.tag="},
		{name: "value keeps later equals signs", pkg: "main", vars: []string{"kv=a=b=c"}, want: base + " -X main.kv=a=b=c"},
		{name: "commas are not split", pkg: "main", vars: []string{"list=a,b"}, want: base + " -X main.list=a,b"},
		{name: "unicode identifier", pkg: "main", vars: []string{"größe=1"}, want: base + " -X main.größe=1"},
		{name: "underscore identifier", pkg: "main", vars: []string{"_x1=1"}, want: base + " -X main._x1=1"},
		{name: "space is single-quoted", pkg: "main", vars: []string{"msg=hello world"}, want: base + " -X 'main.msg=hello world'"},
		{name: "tab is quoted", pkg: "main", vars: []string{"msg=a\tb"}, want: base + " -X 'main.msg=a\tb'"},
		{name: "mid-field quotes without whitespace stay bare", pkg: "main", vars: []string{`q=it's"x"`}, want: base + ` -X main.q=it's"x"`},
		{name: "value starting with a quote stays bare: the field starts with the package", pkg: "main", vars: []string{`q='x'`}, want: base + ` -X main.q='x'`},
		{name: "space plus single quote uses double quotes", pkg: "main", vars: []string{"msg=it's here"}, want: base + ` -X "main.msg=it's here"`},
		{name: "space plus double quote uses single quotes", pkg: "main", vars: []string{`msg=say "hi"`}, want: base + ` -X 'main.msg=say "hi"'`},

		{name: "missing equals", pkg: "main", vars: []string{"novalue"}, wantErr: "want name=value"},
		{name: "empty name", pkg: "main", vars: []string{"=x"}, wantErr: "not a Go identifier"},
		{name: "name with dot", pkg: "main", vars: []string{"pkg.x=1"}, wantErr: "not a Go identifier"},
		{name: "name with dash", pkg: "main", vars: []string{"built-by=ci"}, wantErr: "not a Go identifier"},
		{name: "name starting with digit", pkg: "main", vars: []string{"1x=1"}, wantErr: "not a Go identifier"},
		{name: "keyword name", pkg: "main", vars: []string{"func=1"}, wantErr: "not a Go identifier"},
		{name: "built-in collision", pkg: "main", vars: []string{"version=9.9.9"}, wantErr: "stamped by default"},
		{name: "duplicate name", pkg: "main", vars: []string{"a=1", "b=2", "a=3"}, wantErr: `"a" given more than once`},
		{name: "duplicate with same value still errors", pkg: "main", vars: []string{"a=1", "a=1"}, wantErr: "more than once"},
		{name: "newline in value", pkg: "main", vars: []string{"msg=a\nb"}, wantErr: "control character"},
		{name: "NUL in value", pkg: "main", vars: []string{"msg=a\x00b"}, wantErr: "control character"},
		{name: "unquotable value", pkg: "main", vars: []string{`msg=it's "both"`}, wantErr: "can't express"},
		{name: "empty package", pkg: "", wantErr: "--package must not be empty"},
		{name: "package with space", pkg: "my pkg", wantErr: "not allowed in an import path"},
		{name: "package with equals", pkg: "a=b", wantErr: "not allowed in an import path"},
		{name: "package with quote", pkg: "'main", wantErr: "not allowed in an import path"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := goLdflags(v, tc.pkg, tc.vars)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("want error containing %q, got output %q", tc.wantErr, got)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %q", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("\n  want: %q\n  got:  %q", tc.want, got)
			}
		})
	}
}

// splitLdflags mirrors the go command's -ldflags splitting
// (cmd/internal/quoted.Split), which is internal to the toolchain.
func splitLdflags(s string) []string {
	var f []string
	for {
		s = strings.TrimLeft(s, " \t\n\r")
		if s == "" {
			return f
		}
		if q := s[0]; q == '\'' || q == '"' {
			i := strings.IndexByte(s[1:], q)
			if i < 0 {
				return append(f, "<unterminated>")
			}
			f = append(f, s[1:i+1])
			s = s[i+2:]
			continue
		}
		i := strings.IndexAny(s, " \t\n\r")
		if i < 0 {
			i = len(s)
		}
		f = append(f, s[:i])
		s = s[i:]
	}
}

// Whatever goLdflags accepts must split back into exactly -X <pkg.name=value> pairs.
func TestGoLdflagsRoundTrip(t *testing.T) {
	v := version.Version{SemVer: "1.0.0-feature-x.3+0.abc.dirty", Sha: "deadbeef", CommitDate: "2026-01-01T00:00:00+05:30"}
	values := []string{
		"", "plain", "hello world", "  leading", "trailing  ", "a\tb", "it's", `"quoted"`, `'single'`,
		"it's here", `say "hi"`, "a=b", "$HOME", "`tick`", `back\slash`, "x  y  z", "ünï cødé",
	}
	for _, val := range values {
		out, err := goLdflags(v, "main", []string{"extra=" + val})
		if err != nil {
			t.Errorf("value %q: unexpected error: %v", val, err)
			continue
		}
		got := splitLdflags(out)
		want := []string{
			"-X", "main.version=" + v.SemVer, "-X", "main.commit=" + v.Sha, "-X", "main.date=" + v.CommitDate,
			"-X", "main.extra=" + val,
		}
		if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Errorf("value %q: output %q splits to %q, want %q", val, out, got, want)
		}
	}
}
