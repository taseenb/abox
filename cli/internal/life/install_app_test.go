package life

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The GitHub App's own flags and --secret-file are unknown arguments.
func TestTheInstallersCredentialAndOptionFlags(t *testing.T) {
	o, err := ParseInstallArgs([]string{"--option", "github.auth=app", "--credential", "github_app_key=/k.pem", "--credential", "provider_x=-"})
	if err != nil || !reflect.DeepEqual(o.Credentials, []GivenCredential{{"github_app_key", "/k.pem"}, {"provider_x", "-"}}) ||
		!reflect.DeepEqual(o.Options, []GivenOption{{"github", "auth", "app"}}) {
		t.Fatalf("%+v %v", o, err)
	}
	for args, want := range map[string]string{
		"--github-app-id 42":                  "unknown argument: --github-app-id",
		"--github-app-key /k.pem":             "unknown argument: --github-app-key",
		"--secret-file /s.env":                "unknown argument: --secret-file",
		"--credential github_token":           "--credential takes NAME=PATH",
		"--credential github_token=":          "--credential takes NAME=PATH",
		"--credential Bad=x":                  "--credential takes NAME=PATH",
		"--credential a=- --credential b=-":   "only one --credential can read standard input",
		"--credential a=/x --credential a=/y": "--credential a is given twice",
		"--option github=app":                 "--option takes ID.KEY=VALUE",
		"--option github.auth":                "--option takes ID.KEY=VALUE",
		"--credential":                        "--credential needs a value",
	} {
		if _, err := ParseInstallArgs(strings.Fields(args)); !errors.Is(err, ErrInstallUsage) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", args, err)
		}
	}
	if !strings.Contains(InstallUsage, "--credential NAME=PATH") || !strings.Contains(InstallUsage, "--option ID.KEY=VALUE") ||
		strings.Contains(InstallUsage, "--github-app") || strings.Contains(InstallUsage, "--secret-file PATH|-") {
		t.Error("the help does not name the generic flags, or names the gone ones")
	}
}

// A --credential or --option not declared by an extension the install adds is refused before any step.
func TestTheInstallRefusesACredentialOrOptionNoExtensionDeclares(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cat, problems := apply.Catalog(sys.OSFS{NoSync: true}, src, box.Paths{})
	if problems != nil {
		t.Fatal(problems)
	}
	for _, c := range []struct {
		creds []GivenCredential
		opts  []GivenOption
		exts  []string
		want  string
	}{
		{[]GivenCredential{{"github_app_key", "/k"}, {"github_token", "/t"}, {"provider_zai", "/z"}}, []GivenOption{{"github", "auth", "app"}}, nil, ""},
		{[]GivenCredential{{"gitlab_token", "/t"}}, nil, nil,
			"--credential gitlab_token: no extension that this install adds uses it. They use github_app_key, github_token. A model provider's key is named provider_<id>"},
		{[]GivenCredential{{"provider_Bad", "/t"}}, nil, nil, "--credential provider_Bad: no extension"},
		{nil, []GivenOption{{"github", "auth", "both"}}, nil, ""}, // the enum is the configuration's validation
		{nil, []GivenOption{{"github", "nope", "x"}}, nil, "--option github.nope: github has no option nope"},
		{nil, []GivenOption{{"mise", "x", "y"}}, nil, "--option mise.x: mise is not an extension this install adds (github)"},
		{nil, []GivenOption{{"opencode", "models.small", "a/b"}}, nil, "--option opencode.models.small: opencode is not an extension this install adds (github)"},
	} {
		in, _, _ := installWorld(t)
		in.Src = src
		in.Opts.Credentials, in.Opts.Options, in.Opts.Exts = c.creds, c.opts, c.exts
		err := in.checkGiven(cat)
		if (c.want == "" && err != nil) || (c.want != "" && (err == nil || !strings.HasPrefix(err.Error(), c.want))) {
			t.Errorf("%+v %+v: %v", c.creds, c.opts, err)
		}
	}
}

// The first harness of --harness is an extension the install adds, as the others: its options and credentials are taken.
func TestTheInstallTakesTheHarnesssOptionsAndCredentials(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cat, problems := apply.Catalog(sys.OSFS{NoSync: true}, src, box.Paths{})
	if problems != nil {
		t.Fatal(problems)
	}
	harness := *cat["opencode"]
	harness.Credentials = map[string]ext.Credential{"harness_key": {Supplied: true}}
	cat["opencode"] = &harness
	for _, list := range []string{"opencode", "opencode,claude-code", "claude-code,opencode"} {
		in, _, _ := installWorld(t)
		in.Src = src
		if in.Opts, err = ParseInstallArgs([]string{"--harness", list, "--option", "opencode.models.default=a/b", "--credential", "harness_key=/k"}); err != nil {
			t.Fatal(err)
		}
		if err := in.checkGiven(cat); err != nil {
			t.Errorf("--harness %s: %v", list, err)
		}
	}

	// its models are the install's: the models step checks them and asks for none (the run stops for want of root)
	in, _, _ := installWorld(t)
	in.Src, in.Test, in.Root = src, false, false
	in.Opts = InstallOptions{Harness: "opencode", Model: "a/b", Options: []GivenOption{{"opencode", "models.default", "c/d"}, {"opencode", "models.small", "e/f"}}}
	if err := in.run(); err == nil || err.Error() != "run with sudo" || in.seedModel != "c/d" || in.seedSmall != "e/f" {
		t.Errorf("%v; seeds %q %q", err, in.seedModel, in.seedSmall)
	}
}

// fakeCreds records the installer's credential operations; answer decides each one's error.
type fakeCreds struct {
	calls  []fakeCall
	answer func(op string, c apply.CredCall) error
}

type fakeCall struct {
	op, stdin string
	c         apply.CredCall
	src       *sys.SecretSource
}

func (f *fakeCreds) do(c apply.CredCall, stdin io.Reader, src *sys.SecretSource, words ...string) error {
	call := fakeCall{op: strings.Join(words, " "), c: c, src: src}
	if stdin != nil {
		data, _ := io.ReadAll(stdin)
		call.stdin = string(data)
	}
	f.calls = append(f.calls, call)
	if f.answer != nil {
		return f.answer(call.op, c)
	}
	return nil
}

func (f *fakeCreds) Models(c apply.CredCall, model, small string, nonInteractive bool) (string, string, error) {
	words := []string{"models", model, small}
	if nonInteractive {
		words = append(words, "--non-interactive")
	}
	return model + "+", small + "+", f.do(c, nil, nil, words...)
}

func (f *fakeCreds) Acquire(c apply.CredCall, o apply.AcquireOptions) error {
	words := []string{"acquire"}
	if o.NonInteractive {
		words = append(words, "--non-interactive")
	}
	for _, g := range o.Given {
		words = append(words, "--given", g)
	}
	return f.do(c, nil, nil, words...)
}

func (f *fakeCreds) Seal(c apply.CredCall, name string, value io.Reader) error {
	return f.do(c, value, nil, "seal", name)
}

func (f *fakeCreds) Status(c apply.CredCall) error { return f.do(c, nil, nil, "status") }

func (f *fakeCreds) ops() string {
	var out []string
	for _, c := range f.calls {
		out = append(out, c.op)
	}
	return strings.Join(out, "\n")
}

func appInstall(t *testing.T, answer func(op string, c apply.CredCall) error) (*Install, *fakeCreds, string) {
	in, _, root := installWorld(t)
	f := &fakeCreds{answer: answer}
	in.Creds = f
	return in, f, root
}

func (in *Install) sealed(t *testing.T, names ...string) {
	for _, n := range names {
		path := in.box().Store.File(n)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("sealed\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// --credential NAME=FILE: the value is sealed on standard input only; the chassis asks for no extension's credential.
func TestAnInstallSealsTheGivenCredentialFirst(t *testing.T) {
	in, calls, root := appInstall(t, nil)
	if err := os.MkdirAll(filepath.Join(root, "etc", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	in.Opts.Options = []GivenOption{{"github", "auth", "app"}}
	in.Opts.Credentials = []GivenCredential{{"github_app_key", filepath.Join(root, "k.pem")}}
	if err := os.WriteFile(in.Opts.Credentials[0].Path, []byte("app_id=42\npem\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := in.readGiven(); err != nil {
		t.Fatal(err)
	}
	if err := in.credentials(); err != nil {
		t.Fatal(err)
	}
	if got := calls.ops(); got != "seal github_app_key\nacquire --given github_app_key\nstatus" {
		t.Fatalf("calls:\n%s", got)
	}
	if c := calls.calls[0]; c.stdin != "app_id=42\npem" {
		t.Fatalf("sealed %q", c.stdin)
	}
	for _, c := range calls.calls[1:] {
		if c.stdin != "" {
			t.Errorf("%s got the key", c.op)
		}
	}
	// the seal can test the key as the extension will run it: with --option's value, or the admin's kept one
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	in.Src, in.adminHome = src, filepath.Join(root, "home", "tester")
	for _, kept := range []string{"", "app"} {
		want := "token"
		in.Opts.Options = []GivenOption{{"github", "auth", "token"}}
		if kept != "" {
			want = kept
			if err := os.MkdirAll(filepath.Dir(in.keptAdminConfig()), 0o755); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, in.keptAdminConfig(), `{"extensions":{"github":{"auth":"app"}}}`, 0o600)
		}
		calls.calls = nil
		if err := in.credentials(); err != nil {
			t.Fatal(err)
		}
		if got := calls.calls[0].c.Exts["github"]["auth"]; got != want {
			t.Errorf("kept %q: the test's auth option %v, want %s", kept, got, want)
		}
	}
	// standard input, an empty file and a missing one
	// a box given nothing installs: no extension's credential is asked for
	in, calls, _ = appInstall(t, nil)
	if err := in.credentials(); err != nil || calls.ops() != "acquire\nstatus" {
		t.Errorf("%v\n%s", err, calls.ops())
	}
	in, _, root = appInstall(t, nil)
	in.Stdin = strings.NewReader("ghp_x\n")
	empty := filepath.Join(root, "empty")
	_ = os.WriteFile(empty, []byte("\n"), 0o600)
	in.Opts.Credentials = []GivenCredential{{"github_token", "-"}}
	if err := in.readGiven(); err != nil || in.given["github_token"].Reveal() == nil || string(in.given["github_token"].Reveal()) != "ghp_x" {
		t.Fatalf("%v", err)
	}
	for path, want := range map[string]string{empty: "is empty", filepath.Join(root, "none"): "is not readable"} {
		in.Opts.Credentials = []GivenCredential{{"github_token", path}}
		if err := in.readGiven(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", path, err)
		}
	}
}

// The install runs each installed extension's test op: a refusal is said with the seal commands, and the install
// goes on; no GitHub word for another host.
func TestTheInstallValidatesWithEachExtensionsTestOp(t *testing.T) {
	in, run, _ := installWorld(t)
	in.Src = repoRoot(t)
	in.Creds = &fakeCreds{}
	before := len(run.Calls()) // the world's own account lookup
	if err := in.validate(); err != nil {
		t.Fatal(err)
	}
	if len(run.Calls()) != before {
		t.Errorf("tested an extension that is not installed: %q", run.Calls())
	}
	for _, ok := range []bool{false, true} {
		in, run, _ := installWorld(t)
		in.Src = repoRoot(t)
		writeOutside(t, in.p, "forge", map[string][]byte{"extension.json": []byte(`{"id": "forge", "version": "1.0.0", "name": "Forge",
  "description": "d", "credentials": {"forge_token": {"supplied": true}, "forge_key": {"supplied": true}},
  "ops": {"test": {"summary": "Test its credentials", "run": ["/bin/forge-test"], "credentials": ["forge_token", "forge_key"]}}}`)})
		inst := initInstance(t, in.S, in.p, "tester", "/home/tester")
		recordIn(t, inst, func(m *box.Instance) {})
		data, _ := os.ReadFile(in.p.Instance)
		manifest := strings.Replace(string(data), `"schema_version": 1,`, `"schema_version": 1, "extensions": {"forge":
  {"version": "1.0.0", "status": "installed", "v": 3, "origin": "outside"}},`, 1)
		if err := os.WriteFile(in.p.Instance, []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		before := len(run.Calls())
		code := 1
		if ok {
			code = 0
		}
		run.On(filepath.Join(in.p.Bin, "abox"), "auth", "test", "forge").Exits(code)
		if err := in.validate(); err != nil {
			t.Fatal(err)
		}
		out := in.S.Out.(interface{ String() string }).String() + in.S.Err.(interface{ String() string }).String()
		want := "extension forge: its credentials did not pass the test (above). If they are wrong, seal others (sudo abox auth set forge_key or sudo abox auth set forge_token, or the extension's page), then run sudo abox auth test forge"
		if ok {
			want = "extension forge: its credentials pass the test. Run sudo abox auth test forge to test them again"
		}
		if !strings.Contains(out, want) || strings.Contains(strings.ToLower(out), "github") || len(run.Calls()) != before+1 {
			t.Errorf("ok=%v: %q %q", ok, out, run.Calls())
		}
		// the step's line: a warning that names the command, when refused
		line, warn := in.validateSaid()
		wantLine := "Credential check: forge's credentials did not pass. See why with sudo abox auth test forge. Replace them with sudo abox auth set forge_key (or forge_token)"
		if ok {
			wantLine = "Credential check"
		}
		if line != wantLine || warn == ok {
			t.Errorf("ok=%v: the line %q (warning %v)", ok, line, warn)
		}
	}
}

// An --option whose value has not its option's format is refused before anything is made, a model in --model's words;
// a model inside a JSON object too.
func TestTheInstallRefusesAnOptionsBadFormatBeforeItStarts(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ ext, option, want string }{
		{"none", "opencode.models.default=foo", "--option opencode.models.default must be provider/model, got 'foo'"},
		{"none", "opencode.models.small=foo#max", "--option opencode.models.small must be provider/model or provider/model#variant, got 'foo#max'"},
		{"none", `opencode.models={"default":"foo"}`, "--option opencode.models.default must be provider/model, got 'foo'"},
		{"hindsight", "hindsight.llm.base_url=nowhere", `--option hindsight.llm.base_url: "nowhere" is not an http(s) URL`},
		{"none", "opencode.models.default=a/b#max", "run with sudo"}, // right: the run goes on to its next check
	} {
		in, _, _ := installWorld(t)
		in.Src, in.Test, in.Root = src, false, false
		if in.Opts, err = ParseInstallArgs([]string{"--harness", "opencode", "--ext", c.ext, "--option", c.option}); err != nil {
			t.Fatal(err)
		}
		if err := in.run(); err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, want %q", c.option, err, c.want)
		}
	}
}

// An --option of an extension that the admin's kept configuration holds is refused, with the command that changes it: the
// install never changes that entry. The value it has already, or an extension it lacks, is not.
func TestTheInstallRefusesAnOptionOfAKeptExtension(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	in, run, root := installWorld(t)
	in.Src, in.adminHome = src, filepath.Join(root, "home", "admin")
	file := box.AdminConfigPath(in.adminHome)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"schema_version":4,"extensions":{"github":{"auth":"app"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		o    GivenOption
		want string
	}{
		{GivenOption{"github", "auth", "token"}, "--option github.auth: " + file + " already has the extension github, and the install does not change its options. " +
			"Install without this --option, then run sudo abox ext set github auth=VALUE"},
		{GivenOption{"github", "auth", "app"}, ""},
		{GivenOption{"opencode", "models.default", "a/b"}, ""},
	} {
		in.Opts.Options = []GivenOption{c.o}
		got := ""
		if err := in.keptOptions(); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%v: %q, want %q", c.o, got, c.want)
		}
	}
	// the install asks before its first step (its source a small tree of its own: the whole one is checked file by file)
	in.Src = t.TempDir()
	if err := os.Mkdir(filepath.Join(in.Src, "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sys.CopyTree(filepath.Join(src, "extensions", "github"), filepath.Join(in.Src, "extensions", "github")); err != nil {
		t.Fatal(err)
	}
	in.Opts.Options, in.Opts.Exts, in.Opts.AdminUser = []GivenOption{{"github", "auth", "token"}}, []string{"github"}, "admin"
	run.On("getent", "passwd", "admin").Prints("admin:x:1000:1000::" + in.adminHome + ":/bin/sh\n")
	if err := in.run(); err == nil || !strings.HasPrefix(err.Error(), "--option github.auth: "+file+" already has the extension github") {
		t.Errorf("the install: %v", err)
	}
}
