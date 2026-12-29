package ext

import (
	"strings"
	"testing"
)

// cmdOps: a repo host's ops, as GitHub's: reads, two writes taking a secret, a hand-off and its callback.
const cmdOps = `{
  "status": {"summary": "The host's status", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"]},
  "app_help": {"summary": "How to make an App", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"]},
  "set_token": {"summary": "Seal a token", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"], "write": true,
    "args": {"token": {"type": "secret", "description": "The token.", "max_len": 512},
             "use": {"type": "boolean", "description": "Use it now."}}},
  "set_app": {"summary": "Seal an App", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"], "write": true,
    "args": {"app_id": {"type": "string", "description": "The App's id.", "pattern": "^[0-9]+$"},
             "key": {"type": "secret", "description": "The App's key."}}},
  "app_begin": {"summary": "Make an App", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"], "write": true,
    "args": {"org": {"type": "string", "description": "The organization."}},
    "handoff": {"callback": "app_finish", "origins": ["https://example.com"]}},
  "app_finish": {"summary": "Finish the App", "run": ["{{node}}", "{{ext.dir}}/bin/op.ts"], "callback": true}}`

const cmdCommands = `{"word": "hub", "summary": "The host's commands", "default": "status", "verbs": {
  "token": {"summary": "Seal a token", "op": "set_token", "args": {"use": true}, "files": {"token": "token-file"}},
  "app": {"summary": "Seal an App", "op": "set_app", "files": {"key": "key"}},
  "setup": {"summary": "Connect the box", "setup": true}}}`

const cmdSetup = `{"title": "Connect the host", "question": "Connect the box to the host now?",
  "choose": "How should the box reach the host?", "then": "status", "person": "status", "choices": [
  {"label": "A new App", "detail": "Made in your browser.", "steps": [{"handoff": "app_begin", "ask": ["org"]}]},
  {"label": "An App you have", "steps": [{"show": "app_help"}, {"op": "set_app", "ask": ["app_id", "key"], "files": {"key": "key"}}]},
  {"label": "A token", "steps": [{"op": "set_token", "ask": ["token"], "args": {"use": true}, "retry": true}]}]}`

// cmdManifest: id's manifest with cmdOps and the given commands and setup ("" leaves a key out).
func cmdManifest(t *testing.T, id, commands, setup string) *Manifest {
	t.Helper()
	data := `{"id": "` + id + `", "version": "1.0.0", "name": "Case", "description": "A case.", "ops": ` + cmdOps
	if commands != "" {
		data += `, "commands": ` + commands
	}
	if setup != "" {
		data += `, "setup": ` + setup
	}
	m, err := Parse([]byte(data+"}"), id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func cmdProblems(t *testing.T, commands, setup string) string {
	t.Helper()
	m := cmdManifest(t, "host", commands, setup)
	return strings.Join(m.Check("host", func(rel string) bool { return rel == "bin/op.ts" }), "\n")
}

// The word, its verbs and the setup: valid as GitHub's will be, and each refusal by one change.
func TestTheCommandsAndSetupChecks(t *testing.T) {
	if got := cmdProblems(t, cmdCommands, cmdSetup); got != "" {
		t.Fatalf("valid commands and setup: %s", got)
	}
	verbs := func(v string) string {
		return `{"word": "hub", "summary": "S", "verbs": {` + v + `}}`
	}
	steps := func(s string) string {
		return `{"title": "T", "choose": "C?", "choices": [{"label": "L", "steps": [` + s + `]}]}`
	}
	for _, c := range []struct{ commands, setup, want string }{
		{`{"word": "Hub", "summary": "S", "default": "status"}`, "", `commands.word: "Hub" is not a command word`},
		{`{"word": "h", "summary": "S", "default": "status"}`, "", `commands.word: "h" is not a command word`},
		{`{"word": "a-very-long-command-word", "summary": "S", "default": "status"}`, "", "is not a command word"},
		{`{"word": "list", "summary": "S", "default": "status"}`, "", `commands.word: "list" is one of abox's own commands`},
		{`{"word": "hub", "summary": "", "default": "status"}`, "", "commands.summary is empty"},
		{`{"word": "hub", "summary": "S"}`, "", "commands: the word runs nothing"},
		{`{"word": "hub", "summary": "S", "default": "set_token"}`, "", "commands.default: set_token is not a read"},
		{`{"word": "hub", "summary": "S", "default": "app_finish"}`, "", "commands.default: app_finish is not a read"},
		{`{"word": "hub", "summary": "S", "default": "nope"}`, "", `commands.default: "nope" is not one of the extension's ops`},
		{`{"word": "hub", "summary": "S", "default": "repos.host"}`, "", "the core read repos.host is not in web.ops"},
		{verbs(`"Bad": {"summary": "S", "op": "status"}`), "", `commands.verbs: "Bad" is not a verb`},
		{verbs(`"go": {"summary": "S"}`), "", "commands.verbs.go: give op"},
		{verbs(`"go": {"summary": "S", "op": "status", "setup": true}`), cmdSetup, "commands.verbs.go: give op or setup: true, not both"},
		{verbs(`"go": {"summary": "S", "setup": true}`), "", "commands.verbs.go.setup: the extension declares no setup"},
		{verbs(`"go": {"summary": "S", "op": "nope"}`), "", `commands.verbs.go.op: "nope" is not one of the extension's ops`},
		{verbs(`"go": {"summary": "S", "op": "app_finish"}`), "", "commands.verbs.go.op: app_finish is a callback"},
		{verbs(`"go": {"summary": "S", "op": "app_begin"}`), "", "commands.verbs.go.op: app_begin is a hand-off op"},
		{verbs(`"go": {"summary": "S", "op": "set_token", "args": {"nope": 1}}`), "", `commands.verbs.go.args: "nope" is not one of the op's arguments`},
		{verbs(`"go": {"summary": "S", "op": "set_token", "args": {"use": "yes"}}`), "", "commands.verbs.go.args.use: use is not a boolean"},
		{verbs(`"go": {"summary": "S", "op": "set_token", "args": {"token": "x"}}`), "", "commands.verbs.go.args.token: a secret is never written"},
		{verbs(`"go": {"summary": "S", "op": "set_token", "files": {"use": "use-file"}}`), "", "commands.verbs.go.files.use: only a secret is read from a file"},
		{verbs(`"go": {"summary": "S", "op": "set_token", "files": {"nope": "x"}}`), "", `commands.verbs.go.files: "nope" is not one of the op's arguments`},
		{verbs(`"go": {"summary": "S", "op": "set_token", "files": {"token": "--token"}}`), "", "is not a flag's word"},
		{verbs(`"go": {"summary": "S", "op": "set_app", "files": {"key": "app-id"}}`), "", "commands.verbs.go.files.key: --app-id is the flag of the op's argument app_id"},
		{verbs(`"help": {"summary": "S", "op": "status"}`), "", "commands.verbs.help: help is abox's own"},
		{verbs(`"go": {"summary": "S", "op": "set_token", "files": {"token": "json"}}`), "", "commands.verbs.go: --json (the argument token) is one of abox's own flags"},
		{verbs(`"go": {"summary": "S", "op": "set_token", "files": {"token": "box"}}`), "", "commands.verbs.go: --box (the argument token) is one of abox's own flags"},
		{`{"word": "hub", "summary": "S", "default": "status"}`, `{"title": "", "choose": "C?", "choices": [{"label": "L", "steps": [{"show": "status"}]}]}`, "setup.title is empty"},
		{`{"word": "hub", "summary": "S", "default": "status"}`, `{"title": "T", "choose": "", "choices": [{"label": "L", "steps": [{"show": "status"}]}]}`, "setup.choose is empty"},
		{"", `{"title": "T", "choose": "C?", "choices": []}`, "setup.choices is empty"},
		{"", `{"title": "T", "choose": "C?", "choices": [{"label": "L", "steps": []}]}`, "setup.choices[0].steps is empty"},
		{"", `{"title": "T", "question": "two\nlines", "choose": "C?", "choices": [{"label": "L", "steps": [{"show": "status"}]}]}`, "setup.question is one line"},
		{"", `{"title": "T", "choose": "C?", "then": "set_app", "choices": [{"label": "L", "steps": [{"show": "status"}]}]}`, "setup.then: set_app is not a read"},
		{"", `{"title": "T", "choose": "C?", "person": "nope", "choices": [{"label": "L", "steps": [{"show": "status"}]}]}`, `setup.person: "nope" is not one of the extension's ops`},
		{"", `{"title": "T", "choose": "C?", "person": "set_app", "choices": [{"label": "L", "steps": [{"show": "status"}]}]}`, "setup.person: set_app is not a read"},
		{"", `{"title": "T", "choose": "C?", "person": "people.list", "choices": [{"label": "L", "steps": [{"show": "status"}]}]}`, `setup.person: "people.list" is not one of the extension's ops`},
		{"", steps(`{}`), "setup.choices[0].steps[0]: give exactly one of show, op and handoff"},
		{"", steps(`{"show": "status", "op": "set_app"}`), "setup.choices[0].steps[0]: give exactly one of show, op and handoff"},
		{"", steps(`{"show": "set_app"}`), "setup.choices[0].steps[0].show: set_app is not a read"},
		{"", steps(`{"show": "repos.host"}`), `setup.choices[0].steps[0].show: "repos.host" is not one of the extension's ops`},
		{"", steps(`{"show": "status", "retry": true}`), "a show step shows its read's answer only"},
		{"", steps(`{"op": "app_begin"}`), "setup.choices[0].steps[0].op: app_begin is a hand-off op"},
		{"", steps(`{"op": "app_finish"}`), "setup.choices[0].steps[0].op: app_finish is a callback"},
		{"", steps(`{"op": "set_app", "ask": ["nope"]}`), `setup.choices[0].steps[0].ask: "nope" is not one of the op's arguments`},
		{"", steps(`{"op": "set_app", "ask": ["app_id", "app_id"]}`), "setup.choices[0].steps[0].ask: app_id is asked twice"},
		{"", steps(`{"op": "set_token", "ask": ["use"], "args": {"use": true}}`), "setup.choices[0].steps[0].ask: use has a fixed value in args"},
		{"", steps(`{"op": "set_token", "args": {"token": "x"}}`), "setup.choices[0].steps[0].args.token: a secret is never written"},
		{"", steps(`{"op": "set_app", "files": {"app_id": "id-file"}}`), "setup.choices[0].steps[0].files.app_id: only a secret is read from a file"},
		{"", steps(`{"handoff": "set_app"}`), "setup.choices[0].steps[0].handoff: set_app is not a hand-off op"},
		{"", steps(`{"handoff": "nope"}`), `setup.choices[0].steps[0].handoff: "nope" is not one of the extension's ops`},
		{"", steps(`{"handoff": "app_begin", "ask": ["nope"]}`), `setup.choices[0].steps[0].ask: "nope" is not one of the op's arguments`},
		{"", steps(`{"handoff": "app_begin", "retry": true}`), "a handoff step asks its args (ask) only"},
	} {
		if got := cmdProblems(t, c.commands, c.setup); !strings.Contains(got, c.want) {
			t.Errorf("commands %s, setup %s:\n got %q\nwant %q", c.commands, c.setup, got, c.want)
		}
	}
}

// default and then may name a core read the extension's page lists in web.ops (GitHub's repos.host), never another
// extension's op.
func TestADefaultMayBeACoreReadThePageLists(t *testing.T) {
	withCoreNamespaces(t, "auth", "projects", "repos")
	withPage := func(word, def string) string {
		m := cmdManifest(t, "host", `{"word": "`+word+`", "summary": "S", "default": "`+def+`"}`, "")
		m.Web, m.Page = &Web{Ops: []string{"repos.host", "host.status", "projects.list", "repos.inspect"}}, []string{"index.html"}
		return strings.Join(m.Check("host", func(rel string) bool { return rel == "bin/op.ts" }), "\n")
	}
	for def, want := range map[string]string{
		"repos.host":    "",
		"host.status":   "",
		"projects.list": "",
		"repos.list":    "the core read repos.list is not in web.ops",
		"repos.inspect": "commands.default: the core read repos.inspect has no command that prints it. Show one of these core reads: audit.list, auth.status,",
		"other.read":    "commands.default: other.read is another extension's operation",
	} {
		got := withPage("hub", def)
		if (want == "" && got != "") || !strings.Contains(got, want) {
			t.Errorf("default %s: %q, want %q", def, got, want)
		}
	}
}

// A word is no harness's id or alias and no other extension's id or word (abox WORD has one meaning); its own id may be
// its word.
func TestACommandWordCollidesWithNoOtherName(t *testing.T) {
	with := func(id, word string) *Manifest {
		return cmdManifest(t, id, `{"word": "`+word+`", "summary": "S", "default": "status"}`, "")
	}
	harness := &Manifest{ID: "agent", Origin: OriginAbox, Provides: map[string]Provide{HarnessContract: {Alias: "ag"}}}
	for _, c := range []struct {
		cat  Catalog
		want string
	}{
		{Catalog{"host": with("host", "host"), "agent": harness}, ""},
		{Catalog{"host": with("host", "hub"), "other": with("other", "other")}, ""},
		{Catalog{"host": with("host", "other"), "other": cmdManifest(t, "other", "", "")}, `extension host: commands.word: "other" is the extension other's id`},
		{Catalog{"host": with("host", "hub"), "other": with("other", "hub")}, "extensions host and other both declare the command word hub"},
		{Catalog{"host": with("host", "agent"), "agent": harness}, `extension host: commands.word: "agent" is the harness agent's id`},
		{Catalog{"host": with("host", "ag"), "agent": harness}, `extension host: commands.word: "ag" is the harness agent's alias`},
		{Catalog{"host": with("host", "claude")}, `extension host: commands.word: "claude" is the harness claude-code's alias`},
		{Catalog{"host": with("host", "remote")}, ""},
	} {
		got := strings.Join(c.cat.checkHarnessIDs([]string{"remote-harness"}), "\n")
		if (c.want == "" && got != "") || !strings.Contains(got, c.want) {
			t.Errorf("catalog %v: %q, want %q", c.cat.IDs(), got, c.want)
		}
		if c.want != "" && !strings.Contains(strings.Join(c.cat.catalogProblems(), "\n"), c.want) {
			t.Errorf("catalog %v: an outside extension's admission misses %q", c.cat.IDs(), c.want)
		}
	}
	got := strings.Join(Catalog{"host": with("host", "remote-harness")}.checkHarnessIDs([]string{"remote-harness"}), "\n")
	if !strings.Contains(got, `"remote-harness" is the harness remote-harness's id`) {
		t.Errorf("a harness id given beside the catalog: %q", got)
	}
}

// The consent names the word with its verbs, and the setup's command.
func TestTheConsentNamesTheWordAndTheSetup(t *testing.T) {
	got := strings.Join(cmdManifest(t, "host", cmdCommands, cmdSetup).OpLines(), "\n")
	for _, want := range []string{"Admin operations (", "host.set_token", "  adds the command `abox hub` (app, setup, token)",
		"  has a guided setup: abox ext setup host"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	if got := strings.Join(cmdManifest(t, "host", "", "").OpLines(), "\n"); strings.Contains(got, "adds the command") || strings.Contains(got, "guided setup") {
		t.Errorf("no word, no setup:\n%s", got)
	}
}

// A show step's read answers a SetupShow, which the author's types declare (abox ext types, the scaffold and the kit).
func TestTheTypesDeclareSetupShow(t *testing.T) {
	types := string(EntryTypes())
	for _, want := range []string{"export interface SetupShow {", "lines: string[];", "link?: { label: string; url: string };", "wait?: string;"} {
		if !strings.Contains(types, want) {
			t.Errorf("abox-ext.d.ts has no %q", want)
		}
	}
}

// An outside tree's word is not one of abox's own extensions' ids (checked on a client, before the box's catalog).
func TestAnOutsideWordIsNoOwnExtensionsID(t *testing.T) {
	tree := func(word string) map[string][]byte {
		return map[string][]byte{"extension.json": []byte(`{"id": "host", "version": "1.0.0", "name": "Host", "description": "A host.", "icon": "icon.png",
  "ops": {"status": {"summary": "Status", "run": ["/usr/bin/true"]}},
  "commands": {"word": "` + word + `", "summary": "S", "default": "status"}}`), "icon.png": PlaceholderIcon()}
	}
	for word, want := range map[string]string{"docker": `commands.word: "docker" is abox's own extension's id`, "host": "", "hub": ""} {
		v := ValidateOutside(FilesReader("/x/host", tree(word)), "/x/host", []string{"docker"})
		got := strings.Join(v.Problems, "\n")
		if (want == "" && !v.OK) || !strings.Contains(got, want) {
			t.Errorf("word %s: %q, want %q", word, got, want)
		}
	}
}
