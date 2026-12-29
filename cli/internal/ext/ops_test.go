package ext

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// opsProblems: Check's problems for id declaring ops; only bin/op.ts is in its folder.
func opsProblems(t *testing.T, id, ops string) string {
	t.Helper()
	p := credentialPrefix(id)
	data := `{"id": "` + id + `", "version": "1.0.0", "name": "Case", "description": "A case.",
  "options": {"mode": {"type": "string", "enum": ["a", "b"], "default": "a", "description": "A mode."}},
  "credentials": {"` + p + `key": {"supplied": true}, "` + p + `made": {"generate": "hex32"}},
  "ops": ` + ops + `}`
	m, err := Parse([]byte(data), id)
	if err != nil {
		return err.Error()
	}
	return strings.Join(m.Check(id, func(rel string) bool { return rel == "bin/op.ts" }), "\n")
}

func withCoreNamespaces(t *testing.T, ns ...string) {
	t.Helper()
	before := coreNamespaces
	SetCoreNamespaces(func() []string { return ns })
	t.Cleanup(func() { coreNamespaces = before })
}

const validOps = `{
  "echo": {"summary": "Echo the request", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts", "echo"], "timeout_s": 10,
    "args": {"word": {"type": "string", "description": "A word.", "max_len": 16, "pattern": "^[a-z]+$"},
             "key": {"type": "secret", "description": "A key."}}},
  "seal": {"summary": "Seal the key", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"], "write": true, "sensitive": true,
    "credentials": ["optest_key"], "seals": ["optest_key"], "sets": ["mode"], "network": true},
  "begin": {"summary": "Go to the form", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"], "write": true,
    "handoff": {"callback": "finish", "origins": ["https://example.com"]}},
  "finish": {"summary": "Finish", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"], "callback": true, "seals": ["optest_key"]}}`

// The ops' rules: each refusal by one change to a valid manifest.
func TestTheOpsChecks(t *testing.T) {
	withCoreNamespaces(t, "auth", "ext", "config")
	if got := opsProblems(t, "optest", validOps); got != "" {
		t.Fatalf("valid ops: %s", got)
	}
	run := `"run": ["{{node}}", "{{ext.dir}}/bin/op.ts"]`
	many := make([]string, OpsMax+1)
	for i := range many {
		many[i] = fmt.Sprintf(`"op%d": {"summary": "x", %s}`, i, run)
	}
	for ops, want := range map[string]string{
		`{"` + strings.Repeat("a", 33) + `": {"summary": "x", ` + run + `}}`:                                          "is not an operation's name",
		`{` + strings.Join(many, ", ") + `}`:                                                                          "ops: 17 operations (16 at most)",
		`{"a": {"summary": "", ` + run + `}}`:                                                                         "ops.a.summary is empty",
		`{"a": {"summary": "two\nlines", ` + run + `}}`:                                                               "ops.a.summary is one line",
		`{"a": {"summary": "` + strings.Repeat("x", 121) + `", ` + run + `}}`:                                         "more than 120 characters",
		`{"test": {"summary": "x", ` + run + `, "write": true}}`:                                                      "ops.test: auth.test runs the op named test",
		`{"test": {"summary": "x", ` + run + `, "sensitive": true}}`:                                                  "ops.test: auth.test runs the op named test",
		`{"test": {"summary": "x", ` + run + `, "sets": ["mode"]}}`:                                                   "ops.test: auth.test runs the op named test",
		`{"a": {"summary": "x", ` + run + `, "seals": ["optest_made"]}}`:                                              `ops.a.seals: "optest_made" is not one of the extension's supplied credentials`,
		`{"a": {"summary": "x", ` + run + `, "seals": ["other_key"]}}`:                                                `ops.a.seals: "other_key" is not one of the extension's supplied`,
		`{"a": {"summary": "x", ` + run + `, "sets": ["nope"]}}`:                                                      `ops.a.sets: "nope" is not one of the extension's options`,
		`{"a": {"summary": "x", ` + run + `, "credentials": ["github_token"]}}`:                                       `ops.a.credentials: "github_token" is not one of the extension's credentials`,
		`{"a": {"summary": "x", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts", "$HOME"]}}`:                              "ops.a.run[2]: a $ belongs to a shell",
		`{"a": {"summary": "x", "run": ["/bin/sh", "-c", "x"]}}`:                                                      `ops.a.run: "/bin/sh" is a shell`,
		`{"a": {"summary": "x", "run": ["bin/op.ts"]}}`:                                                               "must be a plain absolute path",
		`{"a": {"summary": "x", "run": ["/opt/abox/bin/abox"]}}`:                                                      "is in abox's tree or state",
		`{"a": {"summary": "x", ` + run + `, "timeout_s": 901}}`:                                                      "ops.a.timeout_s must be 1-900",
		`{"a": {"summary": "x", ` + run + `, "args": {"k": {"type": "file", "description": "d"}}}}`:                   "ops.a.args.k.type must be one of",
		`{"a": {"summary": "x", ` + run + `, "args": {"k": {"type": "number", "description": "d", "enum": ["1"]}}}}`:  "enum, pattern and max_len are a string's",
		`{"a": {"summary": "x", ` + run + `, "args": {"k": {"type": "string", "description": "d", "pattern": "("}}}}`: "pattern is not a regular expression",
		`{"b": {"summary": "x", ` + run + `, "write": true, "handoff": {"callback": "c", "origins": ["http://example.com"]}}, "c": {"summary": "x", ` + run + `, "callback": true}}`:                                                                `"http://example.com" is not https`,
		`{"b": {"summary": "x", ` + run + `, "write": true, "handoff": {"callback": "c", "origins": ["https://*.example.com"]}}, "c": {"summary": "x", ` + run + `, "callback": true}}`:                                                             "is a wildcard",
		`{"b": {"summary": "x", ` + run + `, "write": true, "handoff": {"callback": "c", "origins": ["https://example.com/x"]}}, "c": {"summary": "x", ` + run + `, "callback": true}}`:                                                             "is not an origin alone",
		`{"b": {"summary": "x", ` + run + `, "write": true, "handoff": {"callback": "c", "origins": ["https://a.com", "https://b.com", "https://c.com", "https://d.com", "https://e.com"]}}, "c": {"summary": "x", ` + run + `, "callback": true}}`: "5 origins (4 at most)",
		`{"b": {"summary": "x", ` + run + `, "write": true, "handoff": {"callback": "c", "origins": ["https://example.com"]}}, "c": {"summary": "x", ` + run + `}}`:                                                                                 `"c" is not one of the extension's ops with callback: true`,
		`{"b": {"summary": "x", ` + run + `, "handoff": {"callback": "c", "origins": ["https://example.com"]}}, "c": {"summary": "x", ` + run + `, "callback": true}}`:                                                                              "a hand-off's op is a write",
		`{"c": {"summary": "x", ` + run + `, "callback": true}}`: "ops.c.callback: no op's handoff names c",
		`{"b": {"summary": "x", ` + run + `, "write": true, "handoff": {"callback": "c", "origins": ["https://example.com"]}}, "c": {"summary": "x", ` + run + `, "callback": true, "write": true}}`: "a callback takes no args and is no write",
	} {
		got := opsProblems(t, "optest", ops)
		if want == "" {
			if got != "" {
				t.Errorf("%s: %s", ops, got)
			}
			continue
		}
		if !strings.Contains(got, want) {
			t.Errorf("%.80s...: want %q, got %q", ops, want, got)
		}
	}
	// an id equal to a core namespace is refused when it declares ops; one without ops may share it (opencode)
	if got := opsProblems(t, "auth", `{"x": {"summary": "x", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"]}}`); !strings.Contains(got, `id "auth" is a namespace of abox's own operations`) {
		t.Errorf("id auth: %q", got)
	}
	if got := opsProblems(t, "auth", `{}`); strings.Contains(got, `namespace of abox's own operations`) {
		t.Errorf("id auth without ops: %q", got)
	}
}

// A page names its own extension's declared ops, never another extension's, an undeclared one or a callback.
func TestAPageAsksItsOwnOps(t *testing.T) {
	withCoreNamespaces(t, "auth", "ext")
	m, err := Parse([]byte(`{"id": "optest", "version": "1.0.0", "name": "C", "description": "C.",
  "credentials": {"optest_key": {"supplied": true}},
  "web": {"ops": ["optest.echo", "optest.finish", "optest.nope", "other.echo", "auth.status"]},
  "ops": `+validOps+`}`), "optest")
	if err != nil {
		t.Fatal(err)
	}
	m.Page = []string{"index.html"}
	got := strings.Join(m.Check("optest", func(rel string) bool { return rel == "bin/op.ts" }), "\n")
	for _, want := range []string{"web.ops: optest.finish is a callback, and only the web server asks a callback",
		"web.ops: optest.nope is not one of the extension's ops", "web.ops: other.echo is another extension's operation"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in %q", want, got)
		}
	}
	if strings.Contains(got, "optest.echo") || strings.Contains(got, "auth.status") {
		t.Errorf("an own declared op or a core read refused: %q", got)
	}
	if w := m.PageWrites(); !slices.Equal(w, []string{"optest.finish", "optest.nope"}) && !slices.Contains(w, "optest.nope") {
		t.Errorf("PageWrites %q", w)
	}
}

// The arguments are decoded strictly: an unknown key, a wrong type, a value over its bounds; never echoed.
func TestDecodeOpArgs(t *testing.T) {
	m, err := Parse([]byte(`{"id": "optest", "version": "1.0.0", "name": "C", "description": "C.", "ops": `+validOps+`}`), "optest")
	if err != nil {
		t.Fatal(err)
	}
	o := m.Ops["echo"]
	if err := DecodeOpArgs(o, map[string]any{"word": "abc", "key": "s3cr3t"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{{"other": "x"}, {"word": 3.0}, {"word": "ABC"}, {"word": strings.Repeat("a", 17)}, {"key": true}} {
		err := DecodeOpArgs(o, args)
		if err == nil {
			t.Errorf("%v accepted", args)
			continue
		}
		if strings.Contains(err.Error(), "ABC") || strings.Contains(err.Error(), "aaaa") {
			t.Errorf("the error echoes the value: %v", err)
		}
	}
	if got := o.SecretArgs(); !slices.Equal(got, []string{"key"}) {
		t.Errorf("SecretArgs %v", got)
	}
}

// The consent's lines: one per op, its kind, its effects, the hand-off's origins.
func TestOpLines(t *testing.T) {
	m, err := Parse([]byte(`{"id": "optest", "version": "1.0.0", "name": "C", "description": "C.", "ops": `+validOps+`}`), "optest")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(m.OpLines(), "\n")
	for _, want := range []string{"Admin operations (", "optest.begin", "sends your browser to https://example.com",
		"optest.seal          write    Seal the key   credentials: optest_key; seals optest_key; sets mode; network",
		"optest.finish        callback", "optest.echo          read     Echo the request"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	cat := m.OpCatalog()
	if e := cat["optest.begin"]; e.Handoff != "optest.finish" || !e.Write {
		t.Errorf("begin %+v", e)
	}
	if e := cat["optest.finish"]; !e.Callback || !e.Write || e.TimeoutS != 60 {
		t.Errorf("finish %+v (an op that seals is audited)", e)
	}
}
