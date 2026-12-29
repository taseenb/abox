package secret

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// The generator of rules.json (scripts/secret-rules.sh, fed Titus's rules as JSON in ABOX_SECRET_RULES_FROM). A rule is
// kept only when Go reads it, every example matches, and the runner's engine agrees on the vectors; both forms come
// from one syntax tree, so both engines run the same expression.

type titusRule struct {
	File         string        `json:"file"`
	Name         string        `json:"name"`
	ID           string        `json:"id"`
	Pattern      string        `json:"pattern"`
	Examples     []string      `json:"examples"`
	Negatives    []string      `json:"negatives"`
	Categories   []string      `json:"categories"`
	MinEntropy   float64       `json:"min_entropy"`
	Requirements *requirements `json:"requirements"`
	SecretGroup  string        `json:"secret_group"`
	Noisy        bool          `json:"noisy"`
	Visible      *bool         `json:"visible"`
}

// abox's own shapes (the runner masks them unfiltered too); vectors hand-written.
var aboxShapes = []struct{ id, pattern string }{
	{"abox.github-app", `ghs_[0-9]+_[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`},
	{"abox.github", `gh[pousr]_[A-Za-z0-9]{20,}`},
	{"abox.github-pat", `github_pat_[A-Za-z0-9_]{20,}`},
	// an API key, not inside a word (task-manager-frontend is a repository name); `_` is a word character
	{"abox.api-key", `(?:\b|_)(sk-[A-Za-z0-9_-]{16,})`},
	{"abox.aws", `AKIA[0-9A-Z]{16}`},
	{"abox.slack", `xox[abprs]-[A-Za-z0-9-]{10,}`},
	{"abox.google", `AIza[0-9A-Za-z_-]{35}`},
	{"abox.pem", `-----BEGIN [A-Z ]*PRIVATE KEY-----`},
}

var placeholderWords = []string{"example", "xxxx", "your-", "your_", "<", "redacted", "dummy", "fake", "changeme",
	"placeholder", "****", ":pass@", ":password@"}

var leftOut = []string{"generic", "fuzzy", "hashed", "encrypted", "informational", "pii"}

const reachCap = 4096

type genReport struct {
	kept, examples, negatives int
	dropped                   map[string][]string
	examplesDropped           int
	negativesDropped          int
}

func (r *genReport) drop(reason, id string) {
	r.dropped[reason] = append(r.dropped[reason], id)
}

type ruleVector struct {
	Rule   string   `json:"rule"`
	Secret bool     `json:"secret"`
	Parts  []string `json:"parts"`
	text   string
}

func TestGenerateTheRules(t *testing.T) {
	from := os.Getenv("ABOX_SECRET_RULES_FROM")
	if from == "" {
		t.Skip("scripts/secret-rules.sh runs the generator")
	}
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	var titus []titusRule
	if err := json.Unmarshal(data, &titus); err != nil {
		t.Fatal(err)
	}
	rep := &genReport{dropped: map[string][]string{}}
	var out []ruleData
	var vecs []ruleVector
	for _, s := range aboxShapes {
		d, err := ruleOf(s.id, s.pattern, "", 0, nil)
		if err != nil {
			t.Fatalf("%s: %v", s.id, err)
		}
		d.Shape = true
		out = append(out, d)
	}
	candidates := map[string][]ruleVector{}
	for _, tr := range titus {
		if reason := leftOutBecause(tr); reason != "" {
			rep.drop(reason, tr.ID)
			continue
		}
		d, err := ruleOf(tr.ID, normaliseTitus(tr.Pattern), tr.SecretGroup, tr.MinEntropy, tr.Requirements)
		if err != nil {
			rep.drop("not read by Go's RE2 or no secret group: "+firstLine(err.Error()), tr.ID)
			continue
		}
		raw := regexp.MustCompile(d.Go)
		if !everyMatches(raw, tr.Examples) {
			rep.drop("an example does not match (read differently than Titus's engine)", tr.ID)
			continue
		}
		out = append(out, d)
		for _, e := range tr.Examples {
			candidates[d.ID] = append(candidates[d.ID], ruleVector{Rule: d.ID, Secret: true, text: e})
		}
		for _, e := range tr.Negatives {
			candidates[d.ID] = append(candidates[d.ID], ruleVector{Rule: d.ID, Secret: false, text: e})
		}
	}
	set := mustCompile(t, out, placeholderWords)
	for _, d := range out {
		for _, v := range candidates[d.ID] {
			got, err := set.finds(d.ID, v.text)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case got == v.Secret:
				vecs = append(vecs, v)
			case v.Secret:
				rep.examplesDropped++
			default:
				rep.negativesDropped++
			}
		}
	}
	jsErrors, jsAnswers := runnerCheck(t, repo, out, vecs)
	disagree := map[string]bool{}
	for i, v := range vecs {
		if jsAnswers[i] != v.Secret {
			disagree[v.Rule] = true
		}
	}
	withExample := map[string]bool{}
	for _, v := range vecs {
		if v.Secret && !disagree[v.Rule] {
			withExample[v.Rule] = true
		}
	}
	var final []ruleData
	for _, d := range out {
		switch {
		case jsErrors[d.ID] != "":
			rep.drop("not read by JavaScript: "+jsErrors[d.ID], d.ID)
		case disagree[d.ID]:
			rep.drop("the runner answers a vector differently", d.ID)
		case !d.Shape && !withExample[d.ID]:
			rep.drop("no example left", d.ID)
		default:
			final = append(final, d)
		}
	}
	kept := map[string]bool{}
	for _, d := range final {
		kept[d.ID] = true
	}
	var finalVecs []ruleVector
	for _, v := range vecs {
		if kept[v.Rule] {
			v.Parts = splitParts(v.text)
			finalVecs = append(finalVecs, v)
		}
	}
	finalVecs = longestOfEach(finalVecs)
	rep.kept = len(final)
	for _, v := range finalVecs {
		if v.Secret {
			rep.examples++
		} else {
			rep.negatives++
		}
	}

	file := rulesFile{
		About: "The secret scan's rules: abox's own shapes (abox.*), then " +
			"rules from Titus (Praetorian; Apache-2.0, derived from Nosey Parker and Kingfisher: rules.LICENSE, rules.NOTICE). " +
			"Generated by scripts/secret-rules.sh: do not edit. go is the pattern for Go's regexp, js the same tree for a " +
			"JavaScript RegExp with the u flag; keywords (ASCII lower case) decide whether a rule runs; reach is how far " +
			"around a keyword a window extends (0: the whole text); group is the secret's capture group (0: the whole " +
			"match); entropy is the minimum Shannon entropy of the secret's bytes (a secret must have more); a secret " +
			"holding a placeholder word is dropped. cli/internal/secret/rules.json and runner/src/secret-rules.json are " +
			"the same file.",
		Source:       json.RawMessage(sourceJSON()),
		Placeholders: placeholderWords,
		Rules:        final,
	}
	body := encodeRules(t, file)
	for _, p := range []string{filepath.Join(repo, "cli", "internal", "secret", "rules.json"),
		filepath.Join(repo, "runner", "src", "secret-rules.json")} {
		if err := os.WriteFile(p, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	vpath := filepath.Join(repo, "cli", "testdata", "secret-vectors.json")
	if err := writeRuleVectors(vpath, finalVecs); err != nil {
		t.Fatal(err)
	}
	check := mustCompile(t, final, placeholderWords)
	for _, p := range []string{vpath, filepath.Join(repo, "cli", "internal", "secret", "rules.json")} {
		b, _ := os.ReadFile(p)
		if i, ok := check.find(string(b)); ok {
			t.Errorf("%s holds a secret at line %d", p, strings.Count(string(b[:i]), "\n")+1)
		}
	}
	t.Logf("kept %d rules (%d of abox's), %d examples and %d negatives; dropped %d examples and %d negatives "+
		"(a placeholder word, an entropy or a requirement Titus's engine reads otherwise)", rep.kept, len(aboxShapes),
		rep.examples, rep.negatives, rep.examplesDropped, rep.negativesDropped)
	reasons := make([]string, 0, len(rep.dropped))
	for r := range rep.dropped {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	for _, r := range reasons {
		t.Logf("dropped %d: %s: %s", len(rep.dropped[r]), r, strings.Join(rep.dropped[r], " "))
	}
}

func sourceJSON() string {
	v, c := os.Getenv("ABOX_SECRET_RULES_VERSION"), os.Getenv("ABOX_SECRET_RULES_COMMIT")
	b, _ := json.Marshal(map[string]string{"name": "Titus", "url": "https://github.com/praetorian-inc/titus",
		"version": v, "commit": c, "licence": "Apache-2.0"})
	return string(b)
}

func leftOutBecause(r titusRule) string {
	switch {
	case r.Visible != nil && !*r.Visible:
		return "a helper rule (visible: false)"
	case r.Noisy:
		return "noisy"
	}
	for _, c := range r.Categories {
		if slices.Contains(leftOut, c) {
			return "category " + c
		}
	}
	if slices.Contains(r.Categories, "identifier") && !slices.Contains(r.Categories, "secret") {
		return "an identifier, not a secret"
	}
	return ""
}

func everyMatches(re *regexp.Regexp, examples []string) bool {
	for _, e := range examples {
		if !re.MatchString(e) {
			return false
		}
	}
	return len(examples) > 0
}

func mustCompile(t *testing.T, rs []ruleData, placeholders []string) *ruleSet {
	t.Helper()
	b, err := json.Marshal(rulesFile{Placeholders: placeholders, Rules: rs})
	if err != nil {
		t.Fatal(err)
	}
	s, err := compileRules(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func runnerCheck(t *testing.T, repo string, rs []ruleData, vecs []ruleVector) (map[string]string, []bool) {
	t.Helper()
	dir := t.TempDir()
	rp, vp := filepath.Join(dir, "rules.json"), filepath.Join(dir, "vectors.json")
	b, _ := json.Marshal(rulesFile{Placeholders: placeholderWords, Rules: rs})
	if err := os.WriteFile(rp, b, 0o644); err != nil {
		t.Fatal(err)
	}
	type jv struct {
		Rule string `json:"rule"`
		Text string `json:"text"`
	}
	var list []jv
	for _, v := range vecs {
		list = append(list, jv{v.Rule, v.text})
	}
	b, _ = json.Marshal(list)
	if err := os.WriteFile(vp, b, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(repo, "runner", "node_modules", ".bin", "tsx"),
		filepath.Join(repo, "scripts", "secret-rules", "check.ts"), rp, vp)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	res, err := cmd.Output()
	if err != nil {
		t.Fatalf("the runner's check: %v: %s", err, stderr.String())
	}
	var answer struct {
		Errors  map[string]string `json:"errors"`
		Answers []bool            `json:"answers"`
	}
	if err := json.Unmarshal(res, &answer); err != nil {
		t.Fatal(err)
	}
	if len(answer.Answers) != len(vecs) {
		t.Fatalf("the runner answered %d vectors of %d", len(answer.Answers), len(vecs))
	}
	return answer.Errors, answer.Answers
}

func normaliseTitus(raw string) string {
	p := stripInlineComments(strings.TrimSpace(raw))
	lead := regexp.MustCompile(`^\(\?([a-zA-Z]+)\)`)
	if m := lead.FindStringSubmatch(p); m != nil && strings.Contains(m[1], "x") {
		rest := strings.ReplaceAll(m[1], "x", "")
		p = stripExtended(p[len(m[0]):])
		if rest != "" {
			p = "(?" + rest + ")" + p
		}
	}
	return p
}

func stripInlineComments(p string) string {
	var b strings.Builder
	inClass := false
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '\\' && i+1 < len(p):
			b.WriteByte(c)
			b.WriteByte(p[i+1])
			i++
		case inClass:
			if c == ']' {
				inClass = false
			}
			b.WriteByte(c)
		case c == '[':
			inClass = true
			b.WriteByte(c)
		case strings.HasPrefix(p[i:], "(?#"):
			j := strings.IndexByte(p[i:], ')')
			if j < 0 {
				return p // unclosed: let the parser refuse it
			}
			i += j
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func stripExtended(p string) string {
	var b strings.Builder
	inClass := false
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '\\' && i+1 < len(p):
			b.WriteByte(c)
			b.WriteByte(p[i+1])
			i++
		case inClass:
			if c == ']' {
				inClass = false
			}
			b.WriteByte(c)
		case c == '[':
			inClass = true
			b.WriteByte(c)
			if i+1 < len(p) && p[i+1] == '^' {
				b.WriteByte('^')
				i++
			}
			if i+1 < len(p) && p[i+1] == ']' {
				b.WriteByte(']')
				i++
			}
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
		case c == '#':
			for i < len(p) && p[i] != '\n' {
				i++
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func ruleOf(id, pattern, secretGroup string, minEntropy float64, req *requirements) (ruleData, error) {
	tree, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return ruleData{}, err
	}
	orig, err := regexp.Compile(pattern)
	if err != nil {
		return ruleData{}, err
	}
	goForm, err := emit(tree, false)
	if err != nil {
		return ruleData{}, err
	}
	jsForm, err := emit(tree, true)
	if err != nil {
		return ruleData{}, err
	}
	re, err := regexp.Compile(goForm)
	if err != nil {
		return ruleData{}, fmt.Errorf("the written form: %w", err)
	}
	if re.NumSubexp() != orig.NumSubexp() {
		return ruleData{}, fmt.Errorf("the written form has %d groups, not %d", re.NumSubexp(), orig.NumSubexp())
	}
	group, err := secretGroupOf(orig, secretGroup)
	if err != nil {
		return ruleData{}, err
	}
	d := ruleData{ID: id, Go: goForm, JS: jsForm, Group: group, Entropy: minEntropy, Requires: req}
	if kw := requiredOf(tree); kw != nil {
		d.Keywords = kw
		d.Reach = reachOf(tree)
	}
	return d, nil
}

func secretGroupOf(re *regexp.Regexp, name string) (int, error) {
	names := re.SubexpNames()
	if name != "" {
		if i := re.SubexpIndex(name); i > 0 {
			return i, nil
		}
		return 0, fmt.Errorf("no group named %s", name)
	}
	named := []int{}
	for i, n := range names {
		if strings.EqualFold(n, "token") {
			return i, nil
		}
		if n != "" {
			named = append(named, i)
		}
	}
	switch {
	case len(named) == 1:
		return named[0], nil
	case len(named) > 1:
		return 0, fmt.Errorf("several named groups and no secret_group")
	case re.NumSubexp() >= 1:
		return 1, nil
	}
	return 0, nil
}

type emitter struct {
	b  strings.Builder
	js bool
}

func emit(re *syntax.Regexp, js bool) (string, error) {
	e := &emitter{js: js}
	if err := e.node(re); err != nil {
		return "", err
	}
	return e.b.String(), nil
}

func (e *emitter) esc(r rune) string {
	if e.js {
		return fmt.Sprintf(`\u{%X}`, r)
	}
	return fmt.Sprintf(`\x{%X}`, r)
}

func plain(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_'
}

func (e *emitter) lit(r rune) {
	if plain(r) || r == '-' {
		e.b.WriteRune(r)
		return
	}
	e.b.WriteString(e.esc(r))
}

func (e *emitter) bound(r rune) {
	if plain(r) {
		e.b.WriteRune(r)
		return
	}
	e.b.WriteString(e.esc(r))
}

func (e *emitter) class(ranges []rune) {
	if len(ranges) == 0 {
		e.b.WriteString("[^" + e.esc(0) + "-" + e.esc(unicode.MaxRune) + "]")
		return
	}
	e.b.WriteByte('[')
	for i := 0; i+1 < len(ranges); i += 2 {
		e.bound(ranges[i])
		if ranges[i+1] != ranges[i] {
			e.b.WriteByte('-')
			e.bound(ranges[i+1])
		}
	}
	e.b.WriteByte(']')
}

func foldOrbit(r rune) []rune {
	out := []rune{r}
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		out = append(out, f)
	}
	slices.Sort(out)
	return out
}

func (e *emitter) node(re *syntax.Regexp) error {
	switch re.Op {
	case syntax.OpNoMatch:
		e.class(nil)
	case syntax.OpEmptyMatch:
		e.b.WriteString("(?:)")
	case syntax.OpLiteral:
		for _, r := range re.Rune {
			if re.Flags&syntax.FoldCase != 0 {
				if orbit := foldOrbit(r); len(orbit) > 1 {
					ranges := make([]rune, 0, 2*len(orbit))
					for _, x := range orbit {
						ranges = append(ranges, x, x)
					}
					e.class(ranges)
					continue
				}
			}
			e.lit(r)
		}
	case syntax.OpCharClass:
		e.class(re.Rune)
	case syntax.OpAnyCharNotNL:
		e.class([]rune{0, '\n' - 1, '\n' + 1, unicode.MaxRune})
	case syntax.OpAnyChar:
		e.class([]rune{0, unicode.MaxRune})
	case syntax.OpBeginLine:
		e.b.WriteString(map[bool]string{false: `(?m:^)`, true: `(?<![^\n])`}[e.js])
	case syntax.OpEndLine:
		e.b.WriteString(map[bool]string{false: `(?m:$)`, true: `(?![^\n])`}[e.js])
	case syntax.OpBeginText:
		e.b.WriteString(map[bool]string{false: `\A`, true: `^`}[e.js])
	case syntax.OpEndText:
		e.b.WriteString(map[bool]string{false: `\z`, true: `$`}[e.js])
	case syntax.OpWordBoundary:
		e.b.WriteString(`\b`)
	case syntax.OpNoWordBoundary:
		e.b.WriteString(`\B`)
	case syntax.OpCapture:
		e.b.WriteByte('(')
		if err := e.node(re.Sub[0]); err != nil {
			return err
		}
		e.b.WriteByte(')')
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		if err := e.atom(re.Sub[0]); err != nil {
			return err
		}
		switch re.Op {
		case syntax.OpStar:
			e.b.WriteByte('*')
		case syntax.OpPlus:
			e.b.WriteByte('+')
		case syntax.OpQuest:
			e.b.WriteByte('?')
		default:
			switch {
			case re.Max == -1:
				fmt.Fprintf(&e.b, "{%d,}", re.Min)
			case re.Max == re.Min:
				fmt.Fprintf(&e.b, "{%d}", re.Min)
			default:
				fmt.Fprintf(&e.b, "{%d,%d}", re.Min, re.Max)
			}
		}
		if re.Flags&syntax.NonGreedy != 0 {
			e.b.WriteByte('?')
		}
	case syntax.OpConcat:
		for _, s := range re.Sub {
			if s.Op == syntax.OpAlternate {
				if err := e.group(s); err != nil {
					return err
				}
				continue
			}
			if err := e.node(s); err != nil {
				return err
			}
		}
	case syntax.OpAlternate:
		for i, s := range re.Sub {
			if i > 0 {
				e.b.WriteByte('|')
			}
			if err := e.node(s); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("an operator this generator does not write: %v", re.Op)
	}
	return nil
}

func (e *emitter) group(re *syntax.Regexp) error {
	e.b.WriteString("(?:")
	if err := e.node(re); err != nil {
		return err
	}
	e.b.WriteByte(')')
	return nil
}

func (e *emitter) atom(re *syntax.Regexp) error {
	switch re.Op {
	case syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL, syntax.OpCapture:
		return e.node(re)
	case syntax.OpLiteral:
		if len(re.Rune) == 1 {
			return e.node(re)
		}
	}
	return e.group(re)
}

const maxSet = 64

func exactSet(re *syntax.Regexp) ([]string, bool) {
	switch re.Op {
	case syntax.OpEmptyMatch:
		return []string{""}, true
	case syntax.OpLiteral:
		var b strings.Builder
		for _, r := range re.Rune {
			if r >= utf8.RuneSelf {
				return nil, false
			}
			b.WriteByte(lowerByte(byte(r)))
		}
		return []string{b.String()}, true
	case syntax.OpCharClass:
		var set []string
		n := 0
		for i := 0; i+1 < len(re.Rune); i += 2 {
			n += int(re.Rune[i+1]-re.Rune[i]) + 1
			if n > 2*maxSet {
				return nil, false
			}
			for r := re.Rune[i]; r <= re.Rune[i+1]; r++ {
				if r < utf8.RuneSelf {
					set = append(set, string(lowerByte(byte(r))))
				}
			}
		}
		set = dedupe(set)
		return set, len(set) > 0 && len(set) <= 8
	case syntax.OpCapture:
		return exactSet(re.Sub[0])
	case syntax.OpConcat:
		cur := []string{""}
		for _, s := range re.Sub {
			x, ok := exactSet(s)
			if !ok {
				return nil, false
			}
			if cur = product(cur, x); cur == nil {
				return nil, false
			}
		}
		return cur, true
	case syntax.OpAlternate:
		var all []string
		for _, s := range re.Sub {
			x, ok := exactSet(s)
			if !ok {
				return nil, false
			}
			all = append(all, x...)
		}
		all = dedupe(all)
		return all, len(all) <= maxSet
	case syntax.OpRepeat:
		if re.Min == re.Max && re.Min <= 4 {
			x, ok := exactSet(re.Sub[0])
			if !ok {
				return nil, false
			}
			cur := []string{""}
			for i := 0; i < re.Min; i++ {
				if cur = product(cur, x); cur == nil {
					return nil, false
				}
			}
			return cur, true
		}
	}
	return nil, false
}

func product(a, b []string) []string {
	if len(a)*len(b) > maxSet {
		return nil
	}
	var out []string
	for _, x := range a {
		for _, y := range b {
			out = append(out, x+y)
		}
	}
	return dedupe(out)
}

func dedupe(s []string) []string {
	slices.Sort(s)
	return slices.Compact(s)
}

func minLen(s []string) int {
	m := -1
	for _, x := range s {
		if m < 0 || len(x) < m {
			m = len(x)
		}
	}
	return m
}

func better(x, than []string) bool {
	if x == nil || minLen(x) < 3 {
		return false
	}
	if than == nil {
		return true
	}
	if minLen(x) != minLen(than) {
		return minLen(x) > minLen(than)
	}
	return len(x) < len(than)
}

func requiredOf(re *syntax.Regexp) []string {
	switch re.Op {
	case syntax.OpLiteral:
		if s, ok := exactSet(re); ok {
			return s
		}
	case syntax.OpCapture, syntax.OpPlus:
		return requiredOf(re.Sub[0])
	case syntax.OpRepeat:
		if re.Min >= 1 {
			return requiredOf(re.Sub[0])
		}
	case syntax.OpConcat:
		var best []string
		for i := range re.Sub {
			if s, ok := exactSet(re.Sub[i]); ok {
				cur := s
				for j := i + 1; j < len(re.Sub); j++ {
					x, ok := exactSet(re.Sub[j])
					if !ok {
						break
					}
					next := product(cur, x)
					if next == nil {
						break
					}
					cur = next
				}
				if better(cur, best) {
					best = cur
				}
				continue
			}
			if s := requiredOf(re.Sub[i]); better(s, best) {
				best = s
			}
		}
		return best
	case syntax.OpAlternate:
		var all []string
		for _, s := range re.Sub {
			x := requiredOf(s)
			if x == nil || minLen(x) < 3 {
				return nil
			}
			all = append(all, x...)
		}
		return dedupe(all)
	}
	return nil
}

// reachOf is 0 (the whole text) when re anchors at the text's start or end: a window's edges are not the text's.
func reachOf(re *syntax.Regexp) int {
	if anchorsText(re) {
		return 0
	}
	n := maxLen(re)
	if n < 0 || n > reachCap {
		return reachCap
	}
	return n
}

func anchorsText(re *syntax.Regexp) bool {
	if re.Op == syntax.OpBeginText || re.Op == syntax.OpEndText {
		return true
	}
	for _, s := range re.Sub {
		if anchorsText(s) {
			return true
		}
	}
	return false
}

func maxLen(re *syntax.Regexp) int {
	switch re.Op {
	case syntax.OpLiteral:
		n := 0
		for _, r := range re.Rune {
			n += utf8.RuneLen(r)
		}
		return n
	case syntax.OpCharClass:
		if len(re.Rune) == 0 {
			return 0
		}
		return utf8.RuneLen(min(re.Rune[len(re.Rune)-1], unicode.MaxRune))
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return utf8.UTFMax
	case syntax.OpCapture:
		return maxLen(re.Sub[0])
	case syntax.OpStar, syntax.OpPlus:
		return -1
	case syntax.OpQuest:
		return maxLen(re.Sub[0])
	case syntax.OpRepeat:
		if re.Max < 0 {
			return -1
		}
		n := maxLen(re.Sub[0])
		if n < 0 {
			return -1
		}
		return n * re.Max
	case syntax.OpConcat:
		total := 0
		for _, s := range re.Sub {
			n := maxLen(s)
			if n < 0 {
				return -1
			}
			total += n
		}
		return total
	case syntax.OpAlternate:
		m := 0
		for _, s := range re.Sub {
			n := maxLen(s)
			if n < 0 {
				return -1
			}
			m = max(m, n)
		}
		return m
	}
	return 0
}

func encodeRules(t *testing.T, f rulesFile) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("{\n")
	field := func(name string, v any, last bool) {
		var x bytes.Buffer
		enc := json.NewEncoder(&x)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "  %q: %s", name, bytes.TrimSpace(x.Bytes()))
		if !last {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	field("about", f.About, false)
	field("source", f.Source, false)
	field("placeholders", f.Placeholders, false)
	b.WriteString("  \"rules\": [\n")
	for i, r := range f.Rules {
		var x bytes.Buffer
		enc := json.NewEncoder(&x)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(r); err != nil {
			t.Fatal(err)
		}
		b.WriteString("    ")
		b.Write(bytes.TrimSpace(x.Bytes()))
		if i < len(f.Rules)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("  ]\n}\n")
	return b.Bytes()
}

// splitParts cuts examples into six-character parts so the vectors file holds no whole token (scans would flag it).
func splitParts(s string) []string {
	var out []string
	r := []rune(s)
	for len(r) > 0 {
		n := min(6, len(r))
		out = append(out, string(r[:n]))
		r = r[n:]
	}
	return out
}

// longestOfEach keeps, for each rule, the longest text that it finds and the longest that it doesn't: the longest uses the
// most of the pattern. The first of two as long stays.
func longestOfEach(vecs []ruleVector) []ruleVector {
	type kind struct {
		rule   string
		secret bool
	}
	longest := map[kind]int{}
	for i, v := range vecs {
		k := kind{v.Rule, v.Secret}
		if at, ok := longest[k]; !ok || len(v.text) > len(vecs[at].text) {
			longest[k] = i
		}
	}
	var out []ruleVector
	for i, v := range vecs {
		if longest[kind{v.Rule, v.Secret}] == i {
			out = append(out, v)
		}
	}
	return out
}

func writeRuleVectors(path string, vecs []ruleVector) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := string(b)
	start := strings.Index(s, "\"vectors\": [")
	if start < 0 {
		return fmt.Errorf("%s: no vectors", path)
	}
	end := strings.Index(s[start:], "\n  ]")
	if end < 0 {
		return fmt.Errorf("%s: the vectors do not end", path)
	}
	head := s[:start+end+len("\n  ]")]
	var out strings.Builder
	out.WriteString(head)
	out.WriteString(",\n  \"rule_vectors\": [\n")
	for i, v := range vecs {
		var x bytes.Buffer
		enc := json.NewEncoder(&x)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return err
		}
		out.WriteString("    ")
		out.Write(bytes.TrimSpace(x.Bytes()))
		if i < len(vecs)-1 {
			out.WriteByte(',')
		}
		out.WriteByte('\n')
	}
	out.WriteString("  ]\n}\n")
	var check any
	if err := json.Unmarshal([]byte(out.String()), &check); err != nil {
		return fmt.Errorf("the vectors written are not JSON: %w", err)
	}
	return os.WriteFile(path, []byte(out.String()), 0o644)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
