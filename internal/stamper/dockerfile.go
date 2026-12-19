package stamper

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// OCILabelPrefix is the annotation namespace written by the dockerfile-labels engine and `hanko version docker labels`.
const OCILabelPrefix = "org.opencontainers.image."

// StaticOCILabels are the labels a dockerfile-labels target may set from `.hanko.yaml` (`labels:`), matching the emitter's --source/--title.
// version, revision and created are always computed, never configured.
var StaticOCILabels = []string{"source", "title"}

// IsStaticOCILabel reports whether name may appear under a target's `labels:`.
func IsStaticOCILabel(name string) bool {
	for _, n := range StaticOCILabels {
		if n == name {
			return true
		}
	}
	return false
}

// stampDockerfileLabels rewrites the values of existing `LABEL org.opencontainers.image.*` pairs in place.
// version, revision and created always come from v; source and title only when set in `static`.
// Every label it writes must already exist — the engine edits, it never inserts — so a missing one is an error naming it.
//
// Line-based like the other engines, but the LABEL tokenizer follows Dockerfile syntax closely enough to edit safely:
// continuation lines (and comment lines inside them), the `# escape=` directive, quoted keys and values, and heredoc bodies (skipped).
// Shapes it can't rewrite without guessing are refused: the legacy `LABEL key value` form, a value that references a build variable, and a value that spans lines.
// A label repeated across instructions or stages follows D-015: all rewritten if they agree, refused if they diverge.
func stampDockerfileLabels(content []byte, static map[string]string, v Values) ([]byte, string, error) {
	type want struct{ name, val string }
	wants := []want{{"version", v.Version}, {"revision", v.Revision}, {"created", v.Created}}
	for _, name := range StaticOCILabels {
		if val, ok := static[name]; ok {
			wants = append(wants, want{name, val})
		}
	}
	for name := range static {
		if !IsStaticOCILabel(name) {
			return nil, "", fmt.Errorf("dockerfile-labels engine: label %q can't be configured (want one of %s)", name, strings.Join(StaticOCILabels, ", "))
		}
	}
	for _, w := range wants {
		if w.val == "" {
			return nil, "", fmt.Errorf("dockerfile-labels engine: no value for %s%s", OCILabelPrefix, w.name)
		}
	}

	lines := strings.Split(string(content), "\n")
	esc := dockerfileEscape(lines)
	pairs, err := scanDockerfileLabels(lines, esc)
	if err != nil {
		return nil, "", err
	}

	var missing, changes []string
	var edits []labelEdit
	for _, w := range wants {
		key := OCILabelPrefix + w.name
		var hits []labelPair
		for _, p := range pairs {
			if p.key == key {
				hits = append(hits, p)
			}
		}
		if len(hits) == 0 {
			missing = append(missing, key)
			continue
		}
		for _, h := range hits {
			if h.problem != "" {
				return nil, "", fmt.Errorf("dockerfile-labels engine: line %d: %s: %s", h.line+1, key, h.problem)
			}
		}
		for _, h := range hits[1:] {
			if h.val != hits[0].val {
				return nil, "", fmt.Errorf("dockerfile-labels engine: %s set to different values on lines %d and %d (%q vs %q); keep one", key, hits[0].line+1, h.line+1, hits[0].val, h.val)
			}
		}
		for _, h := range hits {
			edits = append(edits, labelEdit{h.line, h.start, h.end, encodeLabelValue(w.val, h.raw, esc)})
		}
		changes = append(changes, fmt.Sprintf("%s: %s → %s", w.name, hits[0].val, w.val))
	}
	if len(missing) > 0 {
		return nil, "", fmt.Errorf("dockerfile-labels engine: no LABEL for %s; the engine rewrites existing labels, so add a placeholder (e.g. `LABEL %s=unset`)", strings.Join(missing, ", "), missing[0])
	}

	// Right-to-left within a line so earlier columns stay valid.
	sort.Slice(edits, func(i, j int) bool {
		if edits[i].line != edits[j].line {
			return edits[i].line < edits[j].line
		}
		return edits[i].start > edits[j].start
	})
	for _, e := range edits {
		l := lines[e.line]
		lines[e.line] = l[:e.start] + e.text + l[e.end:]
	}
	return []byte(strings.Join(lines, "\n")), strings.Join(changes, ", "), nil
}

type labelEdit struct {
	line, start, end int
	text             string
}

// labelPair is one `key=value` found in a LABEL instruction.
type labelPair struct {
	key        string // decoded
	val        string // decoded
	raw        string // value as written, quotes included
	line       int    // physical line holding the value
	start, end int    // byte columns of raw in that line
	problem    string // non-empty: the pair can't be rewritten, and why
}

// directiveRE matches a parser directive; they're only honoured before any other line.
var directiveRE = regexp.MustCompile(`^#\s*([a-zA-Z][a-zA-Z0-9_-]*)\s*=\s*(\S+)\s*$`)

// dockerfileEscape returns the escape character set by a leading `# escape=` directive (default backslash).
func dockerfileEscape(lines []string) byte {
	for _, l := range lines {
		m := directiveRE.FindStringSubmatch(strings.TrimRight(l, "\r"))
		if m == nil {
			break
		}
		if strings.EqualFold(m[1], "escape") && m[2] == "`" {
			return '`'
		}
	}
	return '\\'
}

// heredocWordRE is BuildKit's heredoc-opener rule (parser.go reHeredoc), applied to one whole unquoted word (`<<EOF`, `<<-"EOF"`, `3<<EOF`).
var heredocWordRE = regexp.MustCompile(`^(\d*)<<(-?)\s*([^<]*)$`)

type textPos struct{ line, col int }

// scanDockerfileLabels walks the instructions and returns every key=value pair inside a LABEL (or ONBUILD LABEL).
func scanDockerfileLabels(lines []string, esc byte) ([]labelPair, error) {
	var pairs []labelPair
	for i := 0; i < len(lines); {
		trim := strings.TrimSpace(lines[i])
		if trim == "" || trim[0] == '#' {
			i++
			continue
		}

		// Join the instruction's physical lines the way Docker does: drop the trailing escape, and skip comment or blank lines inside the continuation.
		var text []byte
		var pos []textPos
		j := i
		for first := true; j < len(lines); first = false {
			l := lines[j]
			if t := strings.TrimSpace(l); !first && (t == "" || t[0] == '#') {
				j++
				continue
			}
			body := strings.TrimRight(l, " \t\r")
			cont := len(body) > 0 && body[len(body)-1] == esc
			if cont {
				body = body[:len(body)-1]
			}
			for c := 0; c < len(body); c++ {
				text = append(text, body[c])
				pos = append(pos, textPos{j, c})
			}
			j++
			if !cont {
				break
			}
		}

		words := splitWords(text, esc)
		// ONBUILD wraps another instruction; its LABEL copies join the same duplicate check as plain ones.
		if len(words) > 1 && strings.EqualFold(words[0].str(text), "ONBUILD") {
			words = words[1:]
		}
		if len(words) > 0 {
			switch strings.ToUpper(words[0].str(text)) {
			case "LABEL":
				pairs = append(pairs, labelPairs(text, pos, words[1:], esc)...)
			case "RUN", "COPY", "ADD":
				var err error
				if j, err = skipHeredocs(lines, j, text, pos, words[1:], esc); err != nil {
					return nil, err
				}
			}
		}
		i = j
	}
	return pairs, nil
}

// skipHeredocs returns the line after the bodies of the heredocs opened by the instruction's words, starting at line `from`.
// Like BuildKit, only an unquoted word starting with `<<` (after optional fd digits, as in `3<<EOF`) opens one, so `'s/<<X>>/y/'` or `$((1<<N))` don't.
func skipHeredocs(lines []string, from int, text []byte, pos []textPos, words []word, esc byte) (int, error) {
	for _, w := range words {
		m := heredocWordRE.FindStringSubmatch(w.str(text))
		if m == nil {
			continue
		}
		name, _ := decodeWord(m[3], esc)
		if name == "" {
			continue
		}
		found := false
		for from < len(lines) && !found {
			l := strings.TrimRight(lines[from], "\r")
			if m[2] == "-" {
				l = strings.TrimLeft(l, "\t")
			}
			from++
			found = l == name
		}
		if !found {
			return 0, fmt.Errorf("dockerfile-labels engine: line %d: unterminated heredoc <<%s", pos[w.start].line+1, name)
		}
	}
	return from, nil
}

// word is one whitespace-separated Dockerfile word, as byte offsets into the joined instruction text; eq is its first unquoted `=` (or -1).
type word struct{ start, end, eq int }

func (w word) str(text []byte) string { return string(text[w.start:w.end]) }

// splitWords splits an instruction's joined text on unquoted, unescaped whitespace.
func splitWords(text []byte, esc byte) []word {
	var words []word
	k := 0
	for k < len(text) {
		for k < len(text) && isBlank(text[k]) {
			k++
		}
		if k >= len(text) {
			break
		}
		w := word{start: k, eq: -1}
		var quote byte
	scan:
		for k < len(text) {
			c := text[k]
			switch {
			case quote == '\'':
				if c == '\'' {
					quote = 0
				}
			case c == esc:
				k++ // the escaped character is part of the word, whatever it is
			case quote == '"':
				if c == '"' {
					quote = 0
				}
			case c == '"' || c == '\'':
				quote = c
			case c == '=' && w.eq < 0:
				w.eq = k
			case isBlank(c):
				break scan
			}
			k++
		}
		if k > len(text) {
			k = len(text)
		}
		w.end = k
		words = append(words, w)
	}
	return words
}

// labelPairs turns a LABEL instruction's argument words into key=value pairs.
func labelPairs(text []byte, pos []textPos, words []word, esc byte) []labelPair {
	var pairs []labelPair
	for idx, w := range words {
		if w.eq < 0 {
			if idx == 0 {
				// Legacy `LABEL key value`: the rest of the line is the value, which hanko won't re-split.
				key, _ := decodeWord(string(text[w.start:w.end]), esc)
				pairs = append(pairs, labelPair{key: key, line: pos[w.start].line, problem: "legacy `LABEL key value` form; rewrite it as `key=value`"})
				return pairs
			}
			continue
		}
		key, _ := decodeWord(string(text[w.start:w.eq]), esc)
		raw := string(text[w.eq+1 : w.end])
		val, hasVar := decodeWord(raw, esc)
		p := labelPair{key: key, val: val, raw: raw}
		if w.end > w.eq+1 {
			first, last := pos[w.eq+1], pos[w.end-1]
			p.line, p.start, p.end = first.line, first.col, last.col+1
			if first.line != last.line {
				p.problem = "value continues across lines; put it on one line"
			}
		} else {
			at := pos[w.eq]
			p.line, p.start, p.end = at.line, at.col+1, at.col+1
		}
		if hasVar {
			p.problem = fmt.Sprintf("value %s references a build variable; hanko won't replace it with a literal (drop the variable, or set it with --build-arg instead of stamping)", raw)
		}
		pairs = append(pairs, p)
	}
	return pairs
}

// decodeWord unquotes a Dockerfile word and reports whether it expands a variable.
// Follows BuildKit's lexer: single quotes are literal; in double quotes the escape only escapes `"`, `$` and itself.
func decodeWord(raw string, esc byte) (string, bool) {
	var b strings.Builder
	hasVar := false
	var quote byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				b.WriteByte(c)
			}
		case c == esc && i+1 < len(raw):
			next := raw[i+1]
			if quote == '"' && next != '"' && next != '$' && next != esc {
				b.WriteByte(c)
				continue
			}
			b.WriteByte(next)
			i++
		case c == '"' && quote == '"':
			quote = 0
		case c == '"' || (c == '\'' && quote == 0):
			quote = c
		default:
			if c == '$' {
				hasVar = true
			}
			b.WriteByte(c)
		}
	}
	return b.String(), hasVar
}

// encodeLabelValue writes val in the quote style of the value it replaces, falling back to double quotes when that style can't hold it.
func encodeLabelValue(val, oldRaw string, esc byte) string {
	single := len(oldRaw) >= 2 && oldRaw[0] == '\'' && oldRaw[len(oldRaw)-1] == '\''
	double := len(oldRaw) >= 2 && oldRaw[0] == '"' && oldRaw[len(oldRaw)-1] == '"'
	switch {
	case single && !strings.Contains(val, "'"):
		return "'" + val + "'"
	case !single && !double && val != "" && !strings.ContainsAny(val, " \t\"'$"+string(esc)):
		return val
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(val); i++ {
		if c := val[i]; c == '"' || c == '$' || c == esc {
			b.WriteByte(esc)
		}
		b.WriteByte(val[i])
	}
	b.WriteByte('"')
	return b.String()
}

func isBlank(c byte) bool { return c == ' ' || c == '\t' }
