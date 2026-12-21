package stamper

import (
	"strings"
	"testing"
)

var dockerVals = Values{Version: "1.2.3", Revision: "abc123", Created: "2026-01-02T03:04:05Z"}

func stampDocker(t *testing.T, in string, labels map[string]string) (string, string) {
	t.Helper()
	out, desc, err := Stamp(Target{Format: "dockerfile-labels", Labels: labels}, []byte(in), dockerVals)
	if err != nil {
		t.Fatal(err)
	}
	return string(out), desc
}

func stampDockerErr(t *testing.T, in string, labels map[string]string, wantInErr ...string) {
	t.Helper()
	_, _, err := Stamp(Target{Format: "dockerfile-labels", Labels: labels}, []byte(in), dockerVals)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, w := range wantInErr {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q should mention %q", err, w)
		}
	}
}

func TestDockerfile_singleLinePreservesQuoteStyles(t *testing.T) {
	in := `# syntax=docker/dockerfile:1
FROM alpine:3.20
# release metadata
LABEL org.opencontainers.image.version="0.0.0" org.opencontainers.image.revision='none' org.opencontainers.image.created=never
CMD ["true"]
`
	out, desc := stampDocker(t, in, nil)
	want := `# syntax=docker/dockerfile:1
FROM alpine:3.20
# release metadata
LABEL org.opencontainers.image.version="1.2.3" org.opencontainers.image.revision='abc123' org.opencontainers.image.created=2026-01-02T03:04:05Z
CMD ["true"]
`
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	for _, w := range []string{"version: 0.0.0 → 1.2.3", "revision: none → abc123", "created: never → 2026-01-02T03:04:05Z"} {
		if !strings.Contains(desc, w) {
			t.Errorf("desc %q missing %q", desc, w)
		}
	}
}

func TestDockerfile_multiLineContinuation(t *testing.T) {
	in := "FROM scratch\n" +
		"LABEL org.opencontainers.image.title=\"demo\" \\\n" +
		"      # version is stamped by hanko\n" +
		"      org.opencontainers.image.version=\"0.0.0\" \\\n" +
		"\n" +
		"      org.opencontainers.image.revision=unset   \\\n" +
		"      org.opencontainers.image.created=\"unset\"\n" +
		"COPY app /app\n"
	out, _ := stampDocker(t, in, map[string]string{"title": "Demo App"})
	want := "FROM scratch\n" +
		"LABEL org.opencontainers.image.title=\"Demo App\" \\\n" +
		"      # version is stamped by hanko\n" +
		"      org.opencontainers.image.version=\"1.2.3\" \\\n" +
		"\n" +
		"      org.opencontainers.image.revision=abc123   \\\n" +
		"      org.opencontainers.image.created=\"2026-01-02T03:04:05Z\"\n" +
		"COPY app /app\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestDockerfile_staticLabels(t *testing.T) {
	in := "FROM scratch\nLABEL org.opencontainers.image.version=0 org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n" +
		"LABEL org.opencontainers.image.source=old org.opencontainers.image.title=old org.opencontainers.image.description=\"keep me\"\n"
	out, desc := stampDocker(t, in, map[string]string{"source": "https://example.com/demo", "title": "demo app"})
	if !strings.Contains(out, `org.opencontainers.image.source=https://example.com/demo `) {
		t.Errorf("source not stamped bare:\n%s", out)
	}
	if !strings.Contains(out, `org.opencontainers.image.title="demo app" `) {
		t.Errorf("bare title with a space must become quoted:\n%s", out)
	}
	if !strings.Contains(out, `org.opencontainers.image.description="keep me"`) {
		t.Errorf("unrelated label changed:\n%s", out)
	}
	if !strings.Contains(desc, "source: old → https://example.com/demo") || !strings.Contains(desc, "title: old → demo app") {
		t.Errorf("desc = %q", desc)
	}
}

// Without source/title configured, existing labels for them are left alone.
func TestDockerfile_unconfiguredStaticLabelsUntouched(t *testing.T) {
	in := "LABEL org.opencontainers.image.version=0 org.opencontainers.image.revision=0 org.opencontainers.image.created=0 org.opencontainers.image.source=keep\n"
	out, _ := stampDocker(t, in, nil)
	if !strings.Contains(out, "org.opencontainers.image.source=keep") {
		t.Errorf("source changed:\n%s", out)
	}
}

func TestDockerfile_missingLabelsAreNamed(t *testing.T) {
	in := "FROM scratch\nLABEL org.opencontainers.image.version=0.0.0\n"
	stampDockerErr(t, in, nil, "org.opencontainers.image.revision", "org.opencontainers.image.created", "placeholder")
	in = "FROM scratch\nLABEL org.opencontainers.image.version=0 org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	stampDockerErr(t, in, map[string]string{"source": "x"}, "org.opencontainers.image.source")
}

// A key that merely starts with a wanted one is not a match.
func TestDockerfile_noPrefixMatch(t *testing.T) {
	in := "LABEL org.opencontainers.image.versionx=0 org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	stampDockerErr(t, in, nil, "org.opencontainers.image.version")
}

func TestDockerfile_lowercaseInstructionAndQuotedKey(t *testing.T) {
	in := `label "org.opencontainers.image.version"="0" org.opencontainers.image.revision=0 org.opencontainers.image.created=0` + "\n"
	out, _ := stampDocker(t, in, nil)
	if !strings.HasPrefix(out, `label "org.opencontainers.image.version"="1.2.3" `) {
		t.Errorf("got %q", out)
	}
}

func TestDockerfile_emptyValueFilled(t *testing.T) {
	in := "LABEL org.opencontainers.image.version= org.opencontainers.image.revision=\"\" org.opencontainers.image.created=0\n"
	out, _ := stampDocker(t, in, nil)
	if !strings.HasPrefix(out, `LABEL org.opencontainers.image.version=1.2.3 org.opencontainers.image.revision="abc123" `) {
		t.Errorf("got %q", out)
	}
}

// D-015 across stages: agreeing duplicates are all rewritten, divergent ones refused.
func TestDockerfile_duplicateLabels(t *testing.T) {
	base := "LABEL org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	in := "FROM alpine AS build\nLABEL org.opencontainers.image.version=0.1.0\n" + base +
		"FROM scratch\nLABEL org.opencontainers.image.version=0.1.0\n"
	out, _ := stampDocker(t, in, nil)
	if strings.Count(out, "org.opencontainers.image.version=1.2.3") != 2 {
		t.Errorf("both stages should be stamped:\n%s", out)
	}
	in = "FROM alpine AS build\nLABEL org.opencontainers.image.version=0.1.0\n" + base +
		"FROM scratch\nLABEL org.opencontainers.image.version=0.2.0\n"
	stampDockerErr(t, in, nil, "different values", "lines 2 and 5")
}

func TestDockerfile_refusesVariableReference(t *testing.T) {
	in := "ARG VERSION\nLABEL org.opencontainers.image.version=\"${VERSION}\" org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	stampDockerErr(t, in, nil, "line 2", "build variable", "${VERSION}")
	// Escaped or single-quoted `$` is literal, not a reference.
	in = "LABEL org.opencontainers.image.version=\"\\$0\" org.opencontainers.image.revision='$0' org.opencontainers.image.created=0\n"
	out, desc := stampDocker(t, in, nil)
	if !strings.Contains(out, `version="1.2.3"`) || !strings.Contains(desc, "version: $0 → 1.2.3") {
		t.Errorf("out %q desc %q", out, desc)
	}
}

func TestDockerfile_refusesLegacyForm(t *testing.T) {
	in := "LABEL org.opencontainers.image.version 0.0.0\nLABEL org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	stampDockerErr(t, in, nil, "line 1", "legacy")
}

func TestDockerfile_refusesValueSpanningLines(t *testing.T) {
	in := "LABEL org.opencontainers.image.version=\"0.\\\n0.0\" org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	stampDockerErr(t, in, nil, "across lines")
}

func TestDockerfile_backtickEscapeDirective(t *testing.T) {
	in := "# escape=`\nFROM mcr.microsoft.com/windows/nanoserver\n" +
		"LABEL org.opencontainers.image.version=\"0\" `\n" +
		"      org.opencontainers.image.revision=0 `\n" +
		"      org.opencontainers.image.created=0\n" +
		"COPY . C:\\app\\\n"
	out, _ := stampDocker(t, in, map[string]string{})
	want := "# escape=`\nFROM mcr.microsoft.com/windows/nanoserver\n" +
		"LABEL org.opencontainers.image.version=\"1.2.3\" `\n" +
		"      org.opencontainers.image.revision=abc123 `\n" +
		"      org.opencontainers.image.created=2026-01-02T03:04:05Z\n" +
		"COPY . C:\\app\\\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// LABEL-looking lines inside a heredoc body are file content, not instructions.
func TestDockerfile_skipsHeredocBodies(t *testing.T) {
	in := "FROM alpine\nRUN <<EOF\ncat > /notes <<'X'\nLABEL org.opencontainers.image.version=9.9.9\nEOF\n" +
		"LABEL org.opencontainers.image.version=0 org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	out, _ := stampDocker(t, in, nil)
	if !strings.Contains(out, "\nLABEL org.opencontainers.image.version=9.9.9\nEOF\n") {
		t.Errorf("heredoc body was edited:\n%s", out)
	}
	if !strings.Contains(out, "LABEL org.opencontainers.image.version=1.2.3 ") {
		t.Errorf("real label not stamped:\n%s", out)
	}
}

const allLabels = "LABEL org.opencontainers.image.version=OLD org.opencontainers.image.revision=x org.opencontainers.image.created=y\n"

// `<<WORD` inside quotes or arithmetic isn't a heredoc opener; mistaking it for one used to hide every later LABEL.
func TestDockerfile_notHeredocs(t *testing.T) {
	for name, run := range map[string]string{
		"single-quoted": `RUN sed -i 's/<<VERSION>>/1/' f`,
		"double-quoted": `RUN echo "<<EOF"`,
		"arithmetic":    `RUN echo $((1<<SHIFT))`,
		"glued":         `RUN cat<<EOF`,
	} {
		t.Run(name, func(t *testing.T) {
			out, _ := stampDocker(t, "FROM a\n"+run+"\n"+allLabels, nil)
			if !strings.Contains(out, "version=1.2.3") {
				t.Errorf("LABEL after %q not stamped:\n%s", run, out)
			}
		})
	}
}

// The reviewer's probe: a false heredoc between stages left the final stage stale with no error.
func TestDockerfile_falseHeredocBetweenStages(t *testing.T) {
	in := "FROM a\n" + strings.Replace(allLabels, "OLD", "1", 1) + "RUN sed -i 's/<<VERSION>>/1/' f\nFROM b\n" + allLabels
	stampDockerErr(t, in, nil, "different values", "lines 2 and 5")
	in = "FROM a\n" + allLabels + "RUN sed -i 's/<<VERSION>>/1/' f\nFROM b\n" + allLabels
	out, _ := stampDocker(t, in, nil)
	if strings.Count(out, "version=1.2.3") != 2 {
		t.Errorf("both stages should be stamped:\n%s", out)
	}
}

func TestDockerfile_quotedAndDashHeredocs(t *testing.T) {
	in := "FROM a\nCOPY <<\"CONF\" /etc/x\nLABEL org.opencontainers.image.version=9\nCONF\n" +
		"RUN <<-EOF\n\tLABEL org.opencontainers.image.version=9\n\tEOF\n" +
		"RUN cat 3<<EOF\nLABEL org.opencontainers.image.version=9\nEOF\n" + allLabels
	out, _ := stampDocker(t, in, nil)
	if strings.Count(out, "version=9") != 3 || !strings.Contains(out, "version=1.2.3") {
		t.Errorf("heredoc bodies must be skipped and the real LABEL stamped:\n%s", out)
	}
}

func TestDockerfile_unterminatedHeredoc(t *testing.T) {
	stampDockerErr(t, "FROM a\n"+allLabels+"RUN <<EOF\necho hi\n", nil, "line 3", "unterminated heredoc <<EOF")
}

// ONBUILD LABEL copies join the duplicate check rather than being left stale.
func TestDockerfile_onbuildLabel(t *testing.T) {
	in := "FROM a\n" + allLabels + "onbuild LABEL org.opencontainers.image.version=OLD\n"
	out, _ := stampDocker(t, in, nil)
	if !strings.Contains(out, "onbuild LABEL org.opencontainers.image.version=1.2.3\n") {
		t.Errorf("ONBUILD LABEL not stamped:\n%s", out)
	}
	stampDockerErr(t, "FROM a\n"+allLabels+"ONBUILD LABEL org.opencontainers.image.version=OTHER\n", nil, "different values", "lines 2 and 3")
}

// A RUN continuation line starting with "label" is part of the RUN, not an instruction.
func TestDockerfile_continuationOfOtherInstruction(t *testing.T) {
	in := "RUN echo \\\n  label org.opencontainers.image.version=9\n" +
		"LABEL org.opencontainers.image.version=0 org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	out, _ := stampDocker(t, in, nil)
	if !strings.Contains(out, "  label org.opencontainers.image.version=9\n") {
		t.Errorf("RUN continuation was edited:\n%s", out)
	}
}

func TestDockerfile_preservesCRLF(t *testing.T) {
	in := "FROM scratch\r\nLABEL org.opencontainers.image.version=0 \\\r\n  org.opencontainers.image.revision=0 org.opencontainers.image.created=0\r\n"
	out, _ := stampDocker(t, in, nil)
	want := "FROM scratch\r\nLABEL org.opencontainers.image.version=1.2.3 \\\r\n  org.opencontainers.image.revision=abc123 org.opencontainers.image.created=2026-01-02T03:04:05Z\r\n"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
}

func TestDockerfile_valueEncoding(t *testing.T) {
	for _, tc := range []struct{ val, old, want string }{
		{"1.2.3", "0", "1.2.3"},
		{"a b", "0", `"a b"`},
		{`say "hi" $x \`, `"0"`, `"say \"hi\" \$x \\"`},
		{"it's", "'0'", `"it's"`},
		{"plain", "'0'", "'plain'"},
	} {
		if got := encodeLabelValue(tc.val, tc.old, '\\'); got != tc.want {
			t.Errorf("encode(%q, old %q) = %s, want %s", tc.val, tc.old, got, tc.want)
		}
		if got, _ := decodeWord(encodeLabelValue(tc.val, tc.old, '\\'), '\\'); got != tc.val {
			t.Errorf("round trip of %q gave %q", tc.val, got)
		}
	}
}

func TestDockerfile_rejectsUnknownStaticLabel(t *testing.T) {
	in := "LABEL org.opencontainers.image.version=0 org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	stampDockerErr(t, in, map[string]string{"vendor": "acme"}, "vendor")
}

func TestDockerfile_requiresComputedValues(t *testing.T) {
	in := "LABEL org.opencontainers.image.version=0 org.opencontainers.image.revision=0 org.opencontainers.image.created=0\n"
	_, _, err := Stamp(Target{Format: "dockerfile-labels"}, []byte(in), Values{Version: "1.0.0"})
	if err == nil || !strings.Contains(err.Error(), "revision") {
		t.Errorf("err = %v", err)
	}
}

func TestFormatRecordsCommit(t *testing.T) {
	if !FormatRecordsCommit("dockerfile-labels") || FormatRecordsCommit("helm") {
		t.Error("only dockerfile-labels records the commit")
	}
	if !FormatHasFixedKeys("dockerfile-labels") || !KnownFormat("dockerfile-labels") {
		t.Error("dockerfile-labels is a known fixed-key format")
	}
}
