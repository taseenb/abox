package layers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The boundary: the core names no extension. Every shipped file of the core is read for each extension's words: its id
// and the aliases its manifest declares (extensions/*/extension.json, read at test time, so an extension added later is
// covered the day it lands), plus the fixed extras below. Go counts the lines that hold a word in a comment, a string
// literal or an identifier (import specs are skipped: the module path never counts); any other file counts its lines.
// boundary.allow holds every file that may name one, per word group (the extension's id), with its count and reason: a
// file not listed, a count above its own and a count below it fail (lower the list: it only shrinks). extensions/ is
// not the core.

// boundaryExtras: words an extension's manifest does not declare, by the group (extension id) they count for.
var boundaryExtras = map[string][]string{
	"github":      {"gh", "ghapp", "gh-app", "gh_app"},
	"claude-code": {"anthropic", "claude"},
}

// boundaryWhole: the words matched as whole words (camelCase and snake_case parts are words), because each is also
// an English fragment in the tree: gh ("high", "through", "length"), mise ("promise", "premise").
var boundaryWhole = map[string]bool{"gh": true, "mise": true}

// boundaryWalks: the core's shipped files, by folder, and which of them a walk skips.
var boundaryWalks = []struct {
	dir  string
	skip func(rel, name string) bool
}{
	// cli: production Go and every embedded file; the module's own files are the build's, this list the test's
	{"cli", func(rel, name string) bool {
		return strings.HasSuffix(name, "_test.go") || rel == "cli/go.mod" || rel == "cli/go.sum" || rel == "cli/ALLOWED_DEPS" ||
			rel == "cli/internal/layers/boundary.allow" ||
			// the page of all the boxes, built from web/boxes and the brand's figures
			strings.HasPrefix(rel, "cli/internal/cmds/webcmd/allpage/")
	}},
	{"runner/src", isTestSource},
	{"runner/package.json", nil},
	// the web's test fixtures (test-*.ts: the default host's data) are tests
	{"web/src", isTestSource},
	{"web/public", nil},
	{"web/boxes", isTestSource},
	// the brand's parts and CSS, which web/dist ships (the web UI's @brand)
	{"brand/parts", isTestSource},
	{"brand/css", isTestSource},
	{"config", nil},
	{"systemd", nil},
	{"contracts", isTestSource},
}

func isTestSource(_, name string) bool {
	return strings.Contains(name, ".test.") || strings.HasPrefix(name, "test-")
}

// boundaryGroups reads every extension's id and aliases from root's manifests and adds the extras: group -> words.
func boundaryGroups(t *testing.T, root string) map[string][]string {
	t.Helper()
	manifests, err := filepath.Glob(filepath.Join(root, "extensions", "*", "extension.json"))
	if err != nil || len(manifests) == 0 {
		t.Fatalf("no extension manifest under %s/extensions (%v)", root, err)
	}
	groups := map[string][]string{}
	for _, path := range manifests {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			ID       string `json:"id"`
			Provides map[string]struct {
				Alias string `json:"alias"`
			} `json:"provides"`
		}
		if err := json.Unmarshal(data, &m); err != nil || m.ID == "" {
			t.Fatalf("%s: no id (%v)", path, err)
		}
		groups[m.ID] = append(groups[m.ID], m.ID)
		for _, p := range m.Provides {
			if p.Alias != "" {
				groups[m.ID] = append(groups[m.ID], p.Alias)
			}
		}
	}
	for id, words := range boundaryExtras {
		groups[id] = append(groups[id], words...)
	}
	return groups
}

// boundaryMatcher holds a group's two patterns: its words in raw text, and its whole words in split text.
type boundaryMatcher struct {
	group      string
	raw, whole *regexp.Regexp
}

func boundaryMatchers(groups map[string][]string) []boundaryMatcher {
	var out []boundaryMatcher
	for group, words := range groups {
		var raw, whole []string
		for _, w := range words {
			if boundaryWhole[w] {
				whole = append(whole, regexp.QuoteMeta(w))
			} else {
				raw = append(raw, regexp.QuoteMeta(w))
			}
		}
		m := boundaryMatcher{group: group}
		if len(raw) > 0 {
			m.raw = regexp.MustCompile(`(?i)` + strings.Join(raw, "|"))
		}
		if len(whole) > 0 {
			m.whole = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:` + strings.Join(whole, "|") + `)(?:[^a-z0-9]|$)`)
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].group < out[j].group })
	return out
}

var camelBreak = regexp.MustCompile(`([a-z0-9])([A-Z])|([A-Z])([A-Z][a-z])`)

// splitWords makes camelCase and snake_case parts separate words: ghToken -> "gh Token", MISE_ENV -> "MISE ENV".
func splitWords(s string) string {
	s = camelBreak.ReplaceAllString(s, "$1$3 $2$4")
	return strings.ReplaceAll(s, "_", " ")
}

func (m boundaryMatcher) in(text string) bool {
	return m.raw != nil && m.raw.MatchString(text) || m.whole != nil && m.whole.MatchString(splitWords(text))
}

// boundaryCounts walks root's core and counts, per "GROUP PATH", the lines that name the group.
func boundaryCounts(t *testing.T, root string, matchers []boundaryMatcher) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, walk := range boundaryWalks {
		start := filepath.Join(root, filepath.FromSlash(walk.dir))
		if _, err := os.Stat(start); err != nil {
			t.Fatalf("the core's %s is not found: %v", walk.dir, err)
		}
		err := filepath.WalkDir(start, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if name == "testdata" || name == "node_modules" || name == "dist" || strings.HasPrefix(name, ".") && path != start {
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if walk.skip != nil && walk.skip(rel, name) {
				return nil
			}
			for group, n := range boundaryLines(t, path, matchers) {
				counts[group+" "+rel] = n
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return counts
}

// boundaryLines counts a file's lines per group: a Go file's comments, string literals and identifiers (not its import
// specs), a package.json's lines but its devDependencies (the box's `npm ci --omit=dev` ships none: OpenCode's client
// is the runner's only for its tests), any other text file's lines; a binary file has none.
func boundaryLines(t *testing.T, path string, matchers []boundaryMatcher) map[string]int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]map[int]bool{}
	note := func(text string, first int) {
		for i, line := range strings.Split(text, "\n") {
			for _, m := range matchers {
				if m.in(line) {
					if lines[m.group] == nil {
						lines[m.group] = map[int]bool{}
					}
					lines[m.group][first+i] = true
				}
			}
		}
	}
	switch {
	case strings.HasSuffix(path, ".go"):
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, data, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		for _, group := range f.Comments {
			for _, c := range group.List {
				note(c.Text, fset.Position(c.Slash).Line)
			}
		}
		ast.Inspect(f, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.ImportSpec:
				return false
			case *ast.BasicLit:
				if n.Kind == token.STRING || n.Kind == token.CHAR {
					note(n.Value, fset.Position(n.Pos()).Line)
				}
			case *ast.Ident:
				note(n.Name, fset.Position(n.Pos()).Line)
			}
			return true
		})
	case bytes.IndexByte(data, 0) >= 0:
	case filepath.Base(path) == "package.json":
		note(withoutDevDependencies(string(data)), 1)
	default:
		note(string(data), 1)
	}
	out := map[string]int{}
	for group, set := range lines {
		out[group] = len(set)
	}
	return out
}

// withoutDevDependencies blanks a package.json's devDependencies object (npm writes it one entry a line), each line
// kept so the others keep their numbers.
func withoutDevDependencies(text string) string {
	lines := strings.Split(text, "\n")
	in := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, `"devDependencies"`):
			in = !strings.HasSuffix(trimmed, "},") && !strings.HasSuffix(trimmed, "}")
			lines[i] = ""
		case in:
			in = !strings.HasPrefix(trimmed, "}")
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n")
}

// boundaryAllow reads an allow file: "COUNT GROUP PATH  # reason" per line, # comments and blank lines skipped.
func boundaryAllow(t *testing.T, path string) (counts map[string]int, reasons map[string]string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	counts, reasons = map[string]int{}, map[string]string{}
	scan := bufio.NewScanner(f)
	for n := 1; scan.Scan(); n++ {
		line := strings.TrimSpace(scan.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entry, reason, _ := strings.Cut(line, "#")
		fields := strings.Fields(entry)
		count, err := strconv.Atoi(fields[0])
		if len(fields) != 3 || err != nil {
			t.Fatalf("%s:%d: want COUNT GROUP PATH  # reason, have %q", path, n, line)
		}
		key := fields[1] + " " + fields[2]
		if _, twice := counts[key]; twice {
			t.Fatalf("%s:%d: %s is listed twice", path, n, key)
		}
		counts[key], reasons[key] = count, strings.TrimSpace(reason)
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	return counts, reasons
}

// boundaryProblems compares the tree's counts with the allow file's, sorted; none when the boundary holds.
func boundaryProblems(found, allowed map[string]int, reasons map[string]string, groups map[string][]string) []string {
	var bad []string
	for key, n := range found {
		group, file, _ := strings.Cut(key, " ")
		want, listed := allowed[key]
		switch {
		case !listed:
			bad = append(bad, fmt.Sprintf("not allowed: %s names %s in %d lines", file, group, n))
		case n > want:
			bad = append(bad, fmt.Sprintf("more: %s names %s in %d lines, allowed %d", file, group, n, want))
		case n < want:
			bad = append(bad, fmt.Sprintf("lower the list: %s names %s in %d lines, listed %d", file, group, n, want))
		}
	}
	for key := range allowed {
		group, file, _ := strings.Cut(key, " ")
		if _, known := groups[group]; !known {
			bad = append(bad, fmt.Sprintf("unknown group: %s %s (no extension has that id)", group, file))
		} else if _, ok := found[key]; !ok {
			bad = append(bad, fmt.Sprintf("lower the list: %s names %s in no line now (remove the entry)", file, group))
		}
		if reasons[key] == "" {
			bad = append(bad, fmt.Sprintf("no reason: %s %s", group, file))
		}
	}
	sort.Strings(bad)
	return bad
}

func boundaryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestTheCoreNamesNoExtensionOutsideItsList(t *testing.T) {
	if raceBuild {
		t.Skip("a text scan: the race build adds nothing; tests/fast.sh go runs it without -race")
	}
	root := boundaryRoot(t)
	groups := boundaryGroups(t, root)
	found := boundaryCounts(t, root, boundaryMatchers(groups))
	allowed, reasons := boundaryAllow(t, "boundary.allow")
	if bad := boundaryProblems(found, allowed, reasons, groups); len(bad) > 0 {
		t.Errorf("the core names an extension outside cli/internal/layers/boundary.allow (say it as the contract's or the "+
			"role's, or list the file with its count and reason; a count below the list's lowers the list):\n  %s",
			strings.Join(bad, "\n  "))
	}
	if os.Getenv("ABOX_BOUNDARY_TOTALS") != "" {
		boundaryTotals(t, found)
	}
}

// boundaryTotals logs the files and lines per group (ABOX_BOUNDARY_TOTALS=1), so a release can show the boundary shrink.
func boundaryTotals(t *testing.T, found map[string]int) {
	files, lines := map[string]int{}, map[string]int{}
	for key, n := range found {
		group, _, _ := strings.Cut(key, " ")
		files[group]++
		lines[group] += n
	}
	var keys []string
	for group := range files {
		keys = append(keys, group)
	}
	sort.Strings(keys)
	for _, group := range keys {
		t.Logf("%-12s %4d files %5d lines", group, files[group], lines[group])
	}
}

// The core's notices name no extension: notices.ts uses the summary abox writes from the manifests. Its id is the
// boundary's (hindsight); its subject, memory, is a contract's word the boundary does not hold, so it is held here.
func TestTheNoticesNameNoExtension(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "runner", "src", "notices.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if found := regexp.MustCompile(`(?i)hindsight|memory`).FindAllString(string(data), -1); len(found) > 0 {
		t.Errorf("runner/src/notices.ts names an extension (%q): say its notice in its manifest's notice", found)
	}
}

// Each case, planted in a temporary core, fails the boundary: a GitHub word in Go's comments and literals and in the
// TypeScript, config/ and systemd/; a word in notices.ts (hindsight); a harness word in a Go literal and in web/public,
// its tests and testdata not counted, and the list's checks (an unlisted file, a stale count, a count above, a missing
// reason). And an identifier, a manifest's alias, a whole word (mise, not promise), contracts/ and runner/package.json
// (its dependencies, not its devDependencies).
func TestTheBoundaryHoldsEveryCase(t *testing.T) {
	root := t.TempDir()
	write := func(rel, text string) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("extensions/github/extension.json", `{"id": "github"}`)
	write("extensions/hindsight/extension.json", `{"id": "hindsight"}`)
	write("extensions/mise/extension.json", `{"id": "mise"}`)
	write("extensions/claude-code/extension.json", `{"id": "claude-code", "provides": {"agent-harness@1": {"alias": "claude"}}}`)
	write("extensions/opencode/extension.json", `{"id": "opencode", "provides": {"agent-harness@1": {"alias": "opencode"}}}`)
	write("cli/x/a.go", "package x\n\nimport _ \"github.com/taseenb/abox/cli/internal/box\"\n\n// talks to GitHub\nconst A = \"gh\"\n")
	write("cli/x/b.go", "package x\n\nfunc githubStatus() {}\n\nvar promise = 1 // a promise, through and high\n")
	write("cli/x/c.go", "package x\n\nconst H = \"Claude Code\"\n")
	write("cli/x/a_test.go", "package x\n\nconst h = \"opencode github hindsight\"\n")
	write("cli/x/testdata/g.txt", "anthropic github\n")
	write("cli/go.mod", "module github.com/taseenb/abox/cli\n")
	write("runner/package.json", "{\n  \"dependencies\": {\n    \"@opencode/client\": \"2.4.1\"\n  },\n  \"devDependencies\": {\n    \"@opencode/client\": \"2.4.1\",\n    \"opencode\": \"1\"\n  },\n  \"x\": \"opencode\"\n}\n")
	write("runner/src/notices.ts", "export const n = \"hindsight\";\n")
	write("runner/src/y.test.ts", "github\n")
	write("web/src/x.ts", "const url = \"https://github.com\";\n")
	write("web/src/test-data.ts", "github\n")
	write("web/public/kit/x.js", "opencode\n")
	write("web/boxes/x.ts", "mise\n")
	write("web/boxes/x.test.ts", "github\n")
	write("cli/internal/cmds/webcmd/allpage/all.js", "github\n")
	write("brand/parts/x.tsx", "// for Claude\n")
	write("brand/css/x.css", "/* hindsight */\n")
	write("brand/x.test.mjs", "github\n")
	write("brand/voice.md", "github\n")
	write("config/x.md", "Promised: useMise\nno promise here\n")
	write("systemd/x.service", "ExecStart=/usr/bin/gh auth status\n")
	write("contracts/x.ts", "// gh_app's key\n")
	write("contracts/x.test.ts", "github\n")

	groups := boundaryGroups(t, root)
	found := boundaryCounts(t, root, boundaryMatchers(groups))
	want := map[string]int{
		"github cli/x/a.go":               2,
		"github cli/x/b.go":               1,
		"claude-code cli/x/c.go":          1,
		"opencode runner/package.json":    2,
		"hindsight runner/src/notices.ts": 1,
		"github web/src/x.ts":             1,
		"opencode web/public/kit/x.js":    1,
		"mise web/boxes/x.ts":             1,
		"claude-code brand/parts/x.tsx":   1,
		"hindsight brand/css/x.css":       1,
		"mise config/x.md":                1,
		"github systemd/x.service":        1,
		"github contracts/x.ts":           1,
	}
	if fmt.Sprint(found) != fmt.Sprint(want) {
		t.Fatalf("the counts:\n have %v\n want %v", found, want)
	}

	reasons := map[string]string{}
	for key := range want {
		reasons[key] = "a reason"
	}
	if bad := boundaryProblems(found, want, reasons, groups); len(bad) > 0 {
		t.Errorf("a listed tree fails: %v", bad)
	}
	if bad := boundaryProblems(found, map[string]int{}, nil, groups); len(bad) != len(want) || !strings.HasPrefix(bad[0], "not allowed: ") {
		t.Errorf("an unlisted file passes: %v", bad)
	}
	edited := func(key string, n int, reason string) []string {
		allowed, why := map[string]int{}, map[string]string{}
		for k, v := range want {
			allowed[k], why[k] = v, reasons[k]
		}
		allowed[key], why[key] = n, reason
		return boundaryProblems(found, allowed, why, groups)
	}
	for _, c := range []struct {
		key, reason, problem string
		n                    int
	}{
		{"github cli/x/a.go", "a reason", "more: cli/x/a.go names github in 2 lines, allowed 1", 1},
		{"github cli/x/a.go", "a reason", "lower the list: cli/x/a.go names github in 2 lines, listed 3", 3},
		{"github cli/x/a.go", "", "no reason: github cli/x/a.go", 2},
		{"github cli/x/gone.go", "a reason", "lower the list: cli/x/gone.go names github in no line now (remove the entry)", 1},
		{"gitlab cli/x/a.go", "a reason", "unknown group: gitlab cli/x/a.go (no extension has that id)", 1},
	} {
		if bad := edited(c.key, c.n, c.reason); fmt.Sprint(bad) != fmt.Sprint([]string{c.problem}) {
			t.Errorf("%s at %d: have %v, want %q", c.key, c.n, bad, c.problem)
		}
	}
}
