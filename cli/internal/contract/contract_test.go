package contract

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// echoFile: echo@1, the base each refusal row edits.
const echoFile = `{
  "name": "echo@1",
  "summary": "A test contract: echoes what it is sent, streams events, and has an admin operation",
  "binding": "single",
  "transport": "socket",
  "group": "abox-echo-1",
  "revision": 2,
  "operations": {
    "health": [["GET", "/health"]],
    "echo": [["POST", "/echo"], ["GET", "/echo/*"]],
    "stream": [["GET", "/stream"]],
    "admin": [["GET", "/admin"], ["POST", "/admin/**"]]
  },
  "optional": ["stream"],
  "risk": {
    "provide": { "level": "low", "text": "serves echo@1, abox's test contract" }
  }
}
`

func echo(*testing.T) string { return echoFile }

const echoSummary = "A test contract: echoes what it is sent, streams events, and has an admin operation"

func TestParseNames(t *testing.T) {
	cases := []struct {
		in   string
		want Name
		slug string
		bad  string
	}{
		{in: "memory@1", want: Name{Base: "memory", Major: 1}, slug: "memory-1"},
		{in: "repo-host@12", want: Name{Base: "repo-host", Major: 12}, slug: "repo-host-12"},
		{in: "echo@999", want: Name{Base: "echo", Major: 999}, slug: "echo-999"},
		{in: "memory", bad: "not NAME@MAJOR"},
		{in: "memory@0", bad: "MAJOR from 1 to 999"},
		{in: "memory@01", bad: "MAJOR from 1 to 999"},
		{in: "memory@1000", bad: "MAJOR from 1 to 999"},
		{in: "memory@1@2", bad: "MAJOR from 1 to 999"},
		{in: "Memory@1", bad: "words joined by single dashes"},
		{in: "memory-@1", bad: "words joined by single dashes"},
		{in: "mem--ory@1", bad: "words joined by single dashes"},
		{in: "1memory@1", bad: "words joined by single dashes"},
		{in: "@1", bad: "words joined by single dashes"},
		{in: "acme/search@1", bad: "words joined by single dashes"},
		{in: strings.Repeat("a", 33) + "@1", bad: "32 at most"},
	}
	for _, c := range cases {
		n, err := ParseName(c.in)
		switch {
		case c.bad != "" && (err == nil || !strings.Contains(err.Error(), c.bad)):
			t.Errorf("%q: %v, want an error with %q", c.in, err, c.bad)
		case c.bad == "" && err != nil:
			t.Errorf("%q: %v", c.in, err)
		case c.bad == "" && (n != c.want || n.Slug() != c.slug || n.String() != c.in):
			t.Errorf("%q: %+v slug %s string %s", c.in, n, n.Slug(), n.String())
		}
	}
}

func TestParseReadsTheTestContract(t *testing.T) {
	c, err := Parse([]byte(echo(t)), "echo@1/contract.json")
	if err != nil {
		t.Fatal(err)
	}
	want := &Contract{
		Name:    Name{Base: "echo", Major: 1},
		Summary: echoSummary,
		Binding: Single,
		Operations: map[string][]Route{
			"health": {{"GET", "/health"}},
			"echo":   {{"POST", "/echo"}, {"GET", "/echo/*"}},
			"stream": {{"GET", "/stream"}},
			"admin":  {{"GET", "/admin"}, {"POST", "/admin/**"}},
		},
		Risk:      Risk{"low", "serves echo@1, abox's test contract"},
		Transport: Socket,
		Group:     "abox-echo-1",
		Revision:  2,
		Optional:  []string{"stream"},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("parsed:\n%+v\nwant:\n%+v", c, want)
	}
	if got := sortedKeys(c.Operations); !reflect.DeepEqual(got, []string{"admin", "echo", "health", "stream"}) {
		t.Errorf("operations %v", got)
	}
}

func TestParseReadsACoreContract(t *testing.T) {
	file := strings.Replace(strings.Replace(echo(t), `"binding"`, `"provided_by": "core", "binding"`, 1), `"provide"`, `"consume"`, 1)
	c, err := Parse([]byte(file), "echo@1/contract.json")
	if err != nil {
		t.Fatal(err)
	}
	if !c.IsCore() || c.ProvidedBy != Core || c.Risk != (Risk{}) || c.ConsumeRisk != (Risk{"low", "serves echo@1, abox's test contract"}) {
		t.Fatalf("core %v, provided_by %q, risk %+v, consume %+v", c.IsCore(), c.ProvidedBy, c.Risk, c.ConsumeRisk)
	}
	if ext, err := Parse([]byte(echo(t)), "echo@1/contract.json"); err != nil || ext.IsCore() || ext.ConsumeRisk != (Risk{}) {
		t.Fatalf("an extension's contract: %v, %+v", err, ext)
	}
}

func TestParseIsStrict(t *testing.T) {
	base := echo(t)
	edit := func(pairs ...string) string {
		s := base
		for i := 0; i < len(pairs); i += 2 {
			if !strings.Contains(s, pairs[i]) {
				t.Fatalf("echo@1's file has no %q", pairs[i])
			}
			s = strings.Replace(s, pairs[i], pairs[i+1], 1)
		}
		return s
	}
	const summary = echoSummary
	const health = `"health": [["GET", "/health"]],`
	const echoOp = `"echo": [["POST", "/echo"], ["GET", "/echo/*"]],`
	route := func(r string) string { return edit(echoOp, `"echo": [`+r+`],`) }
	cases := []struct {
		name string
		file string
		want string // "" for valid
	}{
		{"multi", edit(`"single"`, `"multi"`), ""},
		{"/ alone and a literal's characters", route(`["GET", "/"], ["PUT", "/a-b.c_d~e!$&'()+,=:@/*"]`), ""},
		{"not JSON", "{", "unexpected EOF"},
		{"data after", base + "{}", "data after the contract"},
		{"an unknown key", edit(`"binding"`, `"extra": 1, "binding"`), `unknown field "extra"`},
		{"an unknown key inside", edit(`"level": "low",`, `"level": "low", "why": "x",`), `unknown field "why"`},
		{"a key given twice", edit(`"binding"`, `"summary": "again", "binding"`), `key "summary" given twice`},
		{"a key in another case", edit(`"binding"`, `"Binding"`), `the name is "binding"`},
		{"an operation given twice", edit(health, health+health), `key "health" given twice`},
		{"a route of strings", route(`["GET", 1]`), "cannot unmarshal number"},
		{"a null route", route(`null`), `operations.echo[0] is not a route`},
		{"no name", edit(`"name": "echo@1",`, ``), `name: contract name ""`},
		{"a bad name", edit(`"echo@1"`, `"Echo@1"`), `name: contract name "Echo@1"`},
		{"no summary", edit(`"`+summary+`"`, `" "`), `summary is empty`},
		{"a two-line summary", edit(`A test contract:`, `A test\ncontract:`), `summary is not one line`},
		{"a long summary", edit(summary, strings.Repeat("é", 201)), `summary has 201 characters (200 at most)`},
		{"a binding", edit(`"single"`, `"many"`), `binding "many" is not "single" or "multi"`},
		{"no health", edit(health, ``), `operations: no health`},
		{"health on another route", edit(`["GET", "/health"]`, `["GET", "/healthz"]`), `operations.health must be [["GET", "/health"]]`},
		{"health with two routes", edit(`["GET", "/health"]`, `["GET", "/health"], ["POST", "/health"]`), `operations.health must be`},
		{"another route matching health", route(`["GET", "/*"]`), `operations.echo[0]: GET /* matches GET /health, which is health's alone`},
		{"another route matching health in another case", route(`["GET", "/HEALTH"]`), `matches GET /health`},
		{"health's path for another method", route(`["POST", "/health"]`), ""},
		{"an operation's name", edit(echoOp, `"Echo": [["POST", "/echo"]],`), `operations: "Echo" is not an operation's name`},
		{"an operation with no route", route(``), `operations.echo has no route`},
		{"a route of one", route(`["GET"]`), `operations.echo[0] is not a route ["METHOD", "/PATH"]`},
		{"a lowercase method", route(`["get", "/echo"]`), `operations.echo[0]: method "get" is not GET, POST, PUT, PATCH or DELETE, in capital letters`},
		{"HEAD", route(`["HEAD", "/echo"]`), `method "HEAD" is not`},
		{"a relative path", route(`["GET", "echo"]`), `path "echo" does not start with /`},
		{"//", route(`["GET", "//echo"]`), `has an empty segment`},
		{"a trailing /", route(`["GET", "/echo/"]`), `has an empty segment`},
		{"..", route(`["GET", "/echo/../admin"]`), `has a .. segment`},
		{".", route(`["GET", "/./echo"]`), `has a . segment`},
		{"** not last", route(`["GET", "/**/echo"]`), `** may only be the last segment`},
		{"* inside a literal", route(`["GET", "/ec*"]`), `'*' is not a literal segment's character`},
		{"an escape", route(`["GET", "/a%2Fb"]`), `'%' is not a literal segment's character`},
		{"a ;", route(`["GET", "/a;b"]`), `';' is not a literal segment's character`},
		{"a non-ASCII literal", route(`["GET", "/é"]`), `'é' is not a literal segment's character`},
		{"a long path", route(`["GET", "/` + strings.Repeat("a", 256) + `"]`), `257 characters, more than the limit of 256`},
		{"a route given twice", route(`["POST", "/echo"], ["POST", "/echo"]`), `operations.echo[1]: POST /echo is given twice (also echo's)`},
		{"a route of two operations", edit(`"stream": [["GET", "/stream"]]`, `"stream": [["GET", "/stream"], ["POST", "/echo"]]`), `operations.stream[1]: POST /echo is given twice (also echo's)`},
		{"a risk's level", edit(`"level": "low"`, `"level": "high"`), `risk.provide.level "high" is not low, elevated, root-equivalent`},
		{"risk.use is no key", edit(`"provide"`, `"use": {"level": "low", "text": "uses echo@1"}, "provide"`), `unknown field "use"`},
		{"no risk", edit(`"level": "low", "text": "serves echo@1, abox's test contract"`, ``), `risk.provide.level "" is not low`},
		// the account the provider runs as: the agents', or (no key) a system service's own
		{"a provider account", edit(`"binding"`, `"provider_account": "agents", "binding"`), ""},
		{"another provider account", edit(`"binding"`, `"provider_account": "root", "binding"`), `provider_account "root" is not "agents" (or no key)`},
		// the facts: the transport and its group, the revision, the optional operations
		{"a url contract", edit(`"transport": "socket",`, `"transport": "url",`, `"group": "abox-echo-1",`, ``), ""},
		{"no optional operation", edit(`"optional": ["stream"],`, ``), ""},
		{"no transport", edit(`"transport": "socket",`, ``), `transport is missing: give "socket" or "url"`},
		{"another transport", edit(`"socket"`, `"pipe"`), `transport "pipe" is not "socket" or "url"`},
		{"a socket contract with no group", edit(`"group": "abox-echo-1",`, ``), `group "" is not "abox-echo-1", a socket contract's`},
		{"a socket contract with another group", edit(`"abox-echo-1"`, `"abox-other-1"`), `group "abox-other-1" is not "abox-echo-1"`},
		{"a url contract with a group", edit(`"transport": "socket",`, `"transport": "url",`), `group "abox-echo-1": a url contract has no group (no key)`},
		{"no revision", edit(`"revision": 2,`, ``), `revision is missing or below 1`},
		{"revision 0", edit(`"revision": 2,`, `"revision": 0,`), `revision is missing or below 1`},
		{"a revision as text", edit(`"revision": 2,`, `"revision": "2",`), `cannot unmarshal string`},
		{"health optional", edit(`["stream"]`, `["health"]`), `optional[0]: health is every provider's, never optional`},
		{"an unknown optional operation", edit(`["stream"]`, `["stream", "admins"]`), `optional[1]: "admins" is not one of the contract's operations`},
		{"an optional operation twice", edit(`["stream"]`, `["stream", "stream"]`), `optional[1]: "stream" is given twice`},
		{"a risk with no text", edit(`"text": "serves echo@1, abox's test contract"`, `"text": ""`), `risk.provide.text is empty`},
		{"a risk's text with a control character", edit(`serves echo@1`, `serves\u001becho@1`), `risk.provide.text is not one line`},
		// a core contract: the core provides it, an extension's service may consume it (risk.consume)
		{"a core contract", edit(`"binding"`, `"provided_by": "core", "binding"`, `"provide"`, `"consume"`), ""},
		{"a core contract with risk.provide", edit(`"binding"`, `"provided_by": "core", "binding"`), `risk.provide: this contract's risk is risk.consume`},
		{"a core contract with no risk.consume", edit(`"binding"`, `"provided_by": "core", "binding"`), `risk.consume is missing`},
		{"an extension's contract with risk.consume", edit(`"provide"`, `"consume"`), `risk.consume: this contract's risk is risk.provide`},
		{"another provided_by", edit(`"binding"`, `"provided_by": "box", "binding"`), `provided_by "box" is not "core" (or no key)`},
		{"a core url contract", edit(`"binding"`, `"provided_by": "core", "binding"`, `"provide"`, `"consume"`, `"transport": "socket",`, `"transport": "url",`, `"group": "abox-echo-1",`, ``), `provided_by "core": a core contract's transport is "socket"`},
		{"a core contract run as the agents", edit(`"binding"`, `"provided_by": "core", "provider_account": "agents", "binding"`, `"provide"`, `"consume"`), `provided_by "core": a core contract has no provider_account`},
		{"a core contract's risk level", edit(`"binding"`, `"provided_by": "core", "binding"`, `"provide"`, `"consume"`, `"level": "low"`, `"level": "high"`), `risk.consume.level "high" is not low, elevated, root-equivalent`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.file), "f.json")
			if c.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var pe *ParseError
			switch {
			case err == nil:
				t.Fatalf("parsed, want a refusal with %q", c.want)
			case !errors.As(err, &pe) || pe.File != "f.json" || !strings.HasPrefix(err.Error(), "f.json: "):
				t.Fatalf("%v: not a ParseError naming its file", err)
			case !strings.Contains(err.Error(), c.want):
				t.Fatalf("%v\nwant %q", err, c.want)
			}
		})
	}
}

func TestLoadReadsAFirstPartyContractFromItsFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "echo@1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "echo@1", File), []byte(echoFile), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(os.ReadFile, dir, "echo@1")
	if err != nil || c.Name.String() != "echo@1" {
		t.Fatalf("%+v %v", c, err)
	}
	for _, r := range []struct{ name, want string }{
		{"acme/echo@1", "words joined by single dashes"},
		{"echo@2", "no such file"},
		{"echo", "not NAME@MAJOR"},
	} {
		if _, err := Load(os.ReadFile, dir, r.name); err == nil || !strings.Contains(err.Error(), r.want) {
			t.Errorf("%s: %v, want %q", r.name, err, r.want)
		}
	}
	misnamed := func(name string) ([]byte, error) {
		return []byte(strings.NewReplacer(`"echo@1"`, `"other@1"`, `"abox-echo-1"`, `"abox-other-1"`).Replace(echo(t))), nil
	}
	if _, err := Load(misnamed, dir, "echo@1"); err == nil || !strings.Contains(err.Error(), "name other@1 is not its folder's (echo@1)") {
		t.Errorf("a misnamed contract: %v", err)
	}
}

// Every registry folder NAME@MAJOR has contract.json, README.md, fake.ts and check.ts, and parses.
func TestEveryRegistryContractParses(t *testing.T) {
	dir := filepath.Join("..", "..", "..", RegistryDir)
	if _, err := os.Stat(filepath.Join(dir, "README.md")); err != nil {
		t.Fatalf("the registry %s has no README.md: %v", dir, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "lib" {
			continue
		}
		if _, err := Load(os.ReadFile, dir, e.Name()); err != nil {
			t.Error(err)
		}
		// its fake provider and conformance check, both run by the runner's tests
		for _, f := range []string{"README.md", "fake.ts", "check.ts"} {
			if _, err := os.Stat(filepath.Join(dir, e.Name(), f)); err != nil {
				t.Errorf("contract %s has no %s", e.Name(), f)
			}
		}
	}
}

// pluginRequests: the Memory plugin's requests enumerated from its pinned tarball.
type pluginRequests struct {
	Comment  string     `json:"comment"`
	Tarball  string     `json:"tarball"`
	SHA256   string     `json:"sha256"`
	Requests [][]string `json:"requests"`
	Uncalled [][]string `json:"uncalled"`
	// behind a setting that abox leaves off
	SwitchedOff [][]string `json:"switched_off"`
}

// operationOf: the operation of c with a route taking method and path, "" for none.
func operationOf(t *testing.T, c *Contract, method, path string) string {
	t.Helper()
	segs := segmentsOf(strings.ReplaceAll(path, "*", "coding-agent::abox"))
	for _, op := range sortedKeys(c.Operations) {
		for _, r := range c.Operations[op] {
			p, err := compile(r)
			if err != nil {
				t.Fatal(err)
			}
			if p.matches(method, segs) {
				return op
			}
		}
	}
	return ""
}

// memory@1 is the interface of the Memory plugin's requests: every fixture request is one of its operations; those
// nothing calls (a bank's or document's delete) or abox switches off (the sessions) are none. The fixture is of the pinned plugin: a new pin enumerates
// again.
func TestThePluginsRequestsAreMemorysOperations(t *testing.T) {
	registry := filepath.Join("..", "..", "..", RegistryDir)
	data, err := os.ReadFile(filepath.Join(registry, "memory@1", "testdata", "plugin-requests.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fx pluginRequests
	if err := json.Unmarshal(data, &fx); err != nil {
		t.Fatal(err)
	}
	if len(fx.Requests) == 0 || len(fx.Uncalled) == 0 || fx.Comment == "" {
		t.Fatalf("the fixture has %d requests, %d uncalled", len(fx.Requests), len(fx.Uncalled))
	}
	manifest, err := os.ReadFile(filepath.Join("..", "..", "..", "extensions", "hindsight", "extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Harness struct {
			OpenCode struct {
				Plugins []struct{ Name, URL, SHA256 string } `json:"plugins"`
			} `json:"opencode"`
		} `json:"harness"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	pinned := false
	for _, p := range m.Harness.OpenCode.Plugins {
		if p.Name == "hindsight-opencode2" {
			pinned = p.URL == fx.Tarball && p.SHA256 == fx.SHA256
		}
	}
	if !pinned {
		t.Fatalf("the fixture is of %s (%s), not the plugin extensions/hindsight pins: enumerate its requests again", fx.Tarball, fx.SHA256)
	}
	c, err := Load(os.ReadFile, registry, "memory@1")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range fx.Requests {
		if operationOf(t, c, r[0], r[1]) == "" {
			t.Errorf("the plugin's %s %s is no operation of memory@1", r[0], r[1])
		}
	}
	for _, r := range append(fx.Uncalled, fx.SwitchedOff...) {
		if op := operationOf(t, c, r[0], r[1]); op != "" {
			t.Errorf("%s %s, which the plugin does not call on a box, is memory@1's %s", r[0], r[1], op)
		}
	}
}
