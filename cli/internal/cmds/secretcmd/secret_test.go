package secretcmd

import (
	"encoding/json"
	"fmt"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testkey"
)

var (
	stripeValue = testkey.Of("stripe", "dummyValue0123456789")
	otherValue  = testkey.Of("stripe", "rotatedValue9876543210")
)

type world struct {
	t      *testing.T
	root   string
	h      *clitest.Harness
	reg    *cli.Registry
	sealed map[string]string
}

func newWorld(t *testing.T) *world { t.Helper(); return newWorldWith(t, nil, nil) }

// rules come before the world's own (an admin account that getent knows)
func newWorldWith(t *testing.T, vars map[string]string, rules func(w *world)) *world {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, "etc/systemd/system"), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, root: root, sealed: map[string]string{}}
	env := map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_SRC": src}
	for k, v := range vars {
		env[k] = v
	}
	w.h = clitest.New(env)
	if rules != nil {
		rules(w)
	}
	w.reg = cli.NewRegistry()
	Register(w.reg, nil)
	r := w.h.Runner
	r.On("systemd-creds", "has-tpm2").Exits(1)
	r.On("getent").Exits(2)
	r.On("systemctl")
	r.On("systemd-creds", "encrypt").Responds(func(c sys.Cmd) sys.Result {
		// the fake runner has read stdin already
		calls := r.Recorded()
		w.sealed[strings.TrimPrefix(c.Args[1], "--name=")] = calls[len(calls)-1].Stdin.Text()
		_ = os.WriteFile(c.Args[len(c.Args)-1], []byte("sealed\n"), 0o600)
		return sys.Result{}
	})
	return w
}

func (w *world) run(stdin string, args ...string) (int, string, string) {
	w.h.Out.Reset()
	w.h.Err.Reset()
	w.h.Env.In = strings.NewReader(stdin)
	code := w.h.Run(w.reg, args...)
	return code, w.h.Out.String(), w.h.Err.String()
}

func (w *world) path(rel string) string { return filepath.Join(w.root, rel) }

func (w *world) read(rel string) string {
	data, _ := os.ReadFile(w.path(rel))
	return string(data)
}

func (w *world) records() []box.RepoSecret {
	w.t.Helper()
	in, err := box.ReadInstance([]byte(w.read("etc/abox/instance.json")))
	if err != nil {
		w.t.Fatal(err)
	}
	return in.RepoSecrets
}

func (w *world) nowhere(value string) {
	w.t.Helper()
	_ = filepath.WalkDir(w.root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if data, _ := os.ReadFile(path); strings.Contains(string(data), value) {
				w.t.Errorf("the value is in %s", path)
			}
		}
		return nil
	})
	for _, c := range w.h.Runner.Calls() {
		if strings.Contains(c, value) {
			w.t.Errorf("the value is in a command line: %s", c)
		}
	}
	if strings.Contains(w.h.Out.String()+w.h.Err.String(), value) {
		w.t.Error("the value was printed")
	}
}

func TestSetSealsTheValueFromStandardInputAndWritesOnlyAPlaceholder(t *testing.T) {
	w := newWorld(t)
	if err := os.WriteFile(w.path("etc/abox/config.json"), []byte(`{"repos": [{"slug": "acme/api"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.run(stripeValue+"\n", "secret", "set", "acme/web", "STRIPE_SECRET_KEY")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	cred := box.RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY")
	if w.sealed[cred] != stripeValue {
		t.Errorf("systemd-creds read %d bytes for %s", len(w.sealed[cred]), cred)
	}
	if out != "✓ Set secret STRIPE_SECRET_KEY for acme/web · sent to api.stripe.com only\n"+
		"during a run, the agents can use a secret on its hosts. Use test or sandbox keys, never production ones\n" {
		t.Errorf("out %q", out)
	}
	if !strings.Contains(errOut, "abox: warning: acme/web is not one of this box's repositories yet, so its values wait for it. Run sudo abox repos add acme/web") {
		t.Errorf("err %q", errOut)
	}
	recs := w.records()
	if len(recs) != 1 || recs[0].Class != box.ClassSecret || recs[0].Credential != cred || recs[0].Hosts[0] != "api.stripe.com" ||
		!regexp.MustCompile(`^sk_test_ABOXPH[0-9A-Za-z]{32}$`).MatchString(recs[0].Placeholder) || recs[0].CreatedAt == "" {
		t.Fatalf("%+v", recs)
	}
	placeholder := recs[0].Placeholder
	if env := w.read("etc/abox/repo-env/acme__web.env"); !strings.Contains(env, "\nSTRIPE_SECRET_KEY="+placeholder+"\n") {
		t.Errorf("env %q", env)
	}
	if !strings.Contains(w.read("etc/abox/instance.json"), `"name": "`+cred+`"`) {
		t.Error("the credential is not in the manifest's secrets (an uninstall would keep it)")
	}
	w.nowhere(stripeValue)

	if code, out, _ := w.run(otherValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY", "--host", "api.stripe.com", "--host", "files.stripe.com"); code != 0 ||
		!strings.Contains(out, "✓ Replaced secret STRIPE_SECRET_KEY for acme/web · sent to api.stripe.com, files.stripe.com only\n") {
		t.Fatalf("exit %d: %q", code, out)
	}
	if recs := w.records(); recs[0].Placeholder != placeholder || len(recs[0].Hosts) != 2 || w.sealed[cred] != otherValue {
		t.Errorf("%+v", recs)
	}
	w.nowhere(otherValue)

	if code, out, _ := w.run("acct_42", "secret", "set", "acme/web", "STRIPE_SECRET_KEY", "--plain"); code != 0 ||
		out != "✓ Replaced STRIPE_SECRET_KEY for acme/web · a plain value the agents can read\n"+
			"! STRIPE_SECRET_KEY is a short plain value, so abox does not mask it in what it publishes\n" {
		t.Fatalf("exit %d: %q", code, out)
	}
	if _, err := os.Stat(w.path("etc/credstore.encrypted/" + box.CredentialFile(cred))); err == nil {
		t.Error("the credential stayed")
	}
	if recs := w.records(); recs[0].Class != box.ClassPlain || recs[0].Credential != "" || recs[0].Placeholder != "" {
		t.Errorf("%+v", recs)
	}
	if env := w.read("etc/abox/repo-env/acme__web.env"); !strings.Contains(env, "\nSTRIPE_SECRET_KEY=acct_42\n") {
		t.Errorf("env %q", env)
	}
}

func TestSetAsksOnATerminal(t *testing.T) {
	w := newWorld(t)
	w.h.Env.InTTY = true
	w.h.Prompt.Answers = []string{"key_dummy_1234"}
	if code, _, errOut := w.run("", "secret", "set", "acme/web", "MY_API_KEY", "--host", "api.example.com"); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if w.h.Prompt.Questions[0] != "What is the value of MY_API_KEY for acme/web (not shown)? " || w.sealed[box.RepoSecretCredential("acme/web", "MY_API_KEY")] != "key_dummy_1234" {
		t.Errorf("%q", w.h.Prompt.Questions)
	}
	w.h.Prompt.Fail = sys.ErrInterrupted
	if code, out, errOut := w.run("", "secret", "set", "acme/web", "OTHER_KEY", "--host", "api.example.com"); code != 130 || out != "" || errOut != "" {
		t.Errorf("Ctrl-C: %d %q %q", code, out, errOut)
	}
	if len(w.records()) != 1 {
		t.Error("Ctrl-C recorded something")
	}
}

func TestSetRefusesWhatCannotWorkBeforeAnythingChanges(t *testing.T) {
	w := newWorld(t)
	if err := os.MkdirAll(w.path("etc/abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.path("etc/abox/provider-env"), []byte("OPENAI_API_KEY provider_openai\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		stdin string
		args  []string
		code  int
		err   string
	}{
		{"v", []string{"acme/web", "PATH", "--plain"}, 2, "PATH is reserved: abox and the agents' tools rely on it"},
		{"v", []string{"acme/web", "https_proxy", "--plain"}, 2, "https_proxy is reserved: the secrets proxy sets it"},
		{"v", []string{"not-a-slug", "A_KEY", "--host", "api.example.com"}, 2, `"not-a-slug" is not a valid repository name. Write it as OWNER/REPO`},
		{"v", []string{"acme/web", "MY_KEY"}, 2, "MY_KEY is not in the catalog. Name the host that its value is sent to with --host HOST"},
		{"v", []string{"acme/web", "MY_KEY", "--host", "127.0.0.1"}, 2, `"127.0.0.1" is not a host name`},
		{"v", []string{"acme/web", "MY_KEY", "--plain", "--host", "api.example.com"}, 2, "--plain and --host do not go together"},
		{"two\tparts", []string{"acme/web", "MY_KEY", "--host", "api.example.com"}, 1, "MY_KEY: the value holds a control character"},
		{"", []string{"acme/web", "MY_KEY", "--host", "api.example.com"}, 1, "MY_KEY: the value is empty"},
		{`say "hi"`, []string{"acme/web", "GREETING", "--plain"}, 1, `a plain value may not hold '`},
		{"sk-dummy", []string{"acme/web", "OPENAI_API_KEY"}, 1, "OPENAI_API_KEY is reserved on this box, because a provider's key sets it"},
	} {
		code, _, errOut := w.run(c.stdin, append([]string{"secret", "set"}, c.args...)...)
		if code != c.code || !strings.Contains(errOut, c.err) {
			t.Errorf("%v: exit %d %q", c.args, code, errOut)
		}
	}
	if len(w.records()) != 0 || len(w.sealed) != 0 {
		t.Errorf("something changed: %+v %v", w.records(), len(w.sealed))
	}
	if _, err := os.Stat(w.path("etc/abox/repo-env")); err == nil {
		t.Error("an environment file was written")
	}
}

func TestPutTakesTheValuesOnStandardInput(t *testing.T) {
	w := newWorld(t)
	lines := sys.ValueLines([]string{"A_TOKEN", "APP_MODE"}, []secret.Secret{secret.FromString("tok_dummy_1"), secret.FromString("staging")})
	stdin, _ := io.ReadAll(lines.Reader())
	code, out, errOut := w.run(string(stdin), "secret", "put", "acme/web", "A_TOKEN=secret:api.example.com,*.example.net", "APP_MODE=plain")
	if code != 0 || !strings.HasPrefix(out, "✓ Set 2 values for acme/web: A_TOKEN, APP_MODE\n! APP_MODE is a short plain value") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if recs := w.records(); len(recs) != 2 || recs[0].Hosts[1] != "*.example.net" || recs[1].Class != box.ClassPlain {
		t.Errorf("%+v", recs)
	}
	if !strings.Contains(w.read("etc/abox/repo-env/acme__web.env"), "\nAPP_MODE=staging\n") {
		t.Error("the plain value")
	}
	w.nowhere("tok_dummy_1")
	if code, _, errOut := w.run("A=1\n", "secret", "put", "acme/web", "B=plain"); code != 1 || !strings.Contains(errOut, "no value for B on standard input") {
		t.Errorf("exit %d %q", code, errOut)
	}
	if code, _, errOut := w.run("A=1\n", "secret", "put", "acme/web", "A=secret"); code != 2 || !strings.Contains(errOut, "is not NAME=secret:HOST") {
		t.Errorf("exit %d %q", code, errOut)
	}
}

func TestListShowsNamesHostsAndDatesNeverValues(t *testing.T) {
	w := newWorld(t)
	if code, out, _ := w.run("", "secret", "list"); code != 0 || out != "no repository value is set. Run abox secret set OWNER/REPO NAME to set one\n" {
		t.Errorf("exit %d %q", code, out)
	}
	w.run(stripeValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY")
	w.run("acct_1", "secret", "set", "acme/web", "STRIPE_ACCOUNT", "--plain")
	w.run("on", "secret", "set", "acme/api", "FEATURE", "--plain")
	code, out, _ := w.run("", "secret", "list")
	if code != 0 || out != "acme/api\n"+
		"  FEATURE            plain   (the agents can read it)  (updated 2026-11-10)\n"+
		"acme/web\n"+
		"  STRIPE_ACCOUNT     plain   (the agents can read it)  (updated 2026-11-10)\n"+
		"  STRIPE_SECRET_KEY  secret  sent to api.stripe.com  (updated 2026-11-10)\n" {
		t.Errorf("exit %d\n%s", code, out)
	}
	code, out, _ = w.run("", "secret", "list", "acme/web", "--json")
	var got List
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil || len(got.Values) != 2 || got.Values[1].Hosts[0] != "api.stripe.com" {
		t.Fatalf("exit %d %v %s", code, err, out)
	}
	if strings.Contains(out, "acct_1") || strings.Contains(out, "ABOXPH") {
		t.Error("list shows a value or a placeholder")
	}
}

func TestRemoveTakesTheCredentialTheRecordAndTheLine(t *testing.T) {
	w := newWorld(t)
	w.run(stripeValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY")
	w.run("acct_1", "secret", "set", "acme/web", "STRIPE_ACCOUNT", "--plain")
	cred := w.path("etc/credstore.encrypted/" + box.CredentialFile(box.RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY")))
	if code, out, _ := w.run("", "secret", "remove", "acme/web", "STRIPE_SECRET_KEY"); code != 0 || out != "✓ Removed STRIPE_SECRET_KEY from acme/web\n" {
		t.Fatalf("exit %d %q", code, out)
	}
	if _, err := os.Stat(cred); err == nil {
		t.Error("the credential stayed")
	}
	if strings.Contains(w.read("etc/abox/instance.json"), box.RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY")) {
		t.Error("the manifest still names the credential")
	}
	if env := w.read("etc/abox/repo-env/acme__web.env"); strings.Contains(env, "STRIPE_SECRET_KEY") || !strings.Contains(env, "STRIPE_ACCOUNT=acct_1") {
		t.Errorf("env %q", env)
	}
	if code, _, errOut := w.run("", "secret", "remove", "acme/web", "NOPE"); code != 1 || !strings.Contains(errOut, "acme/web has no value NOPE") {
		t.Errorf("exit %d %q", code, errOut)
	}
	if code, _, _ := w.run("", "secret", "remove", "acme/web", "--all"); code != 0 || len(w.records()) != 0 {
		t.Errorf("--all: exit %d %+v", code, w.records())
	}
	if _, err := os.Stat(w.path("etc/abox/repo-env/acme__web.env")); err == nil {
		t.Error("an empty environment file stayed")
	}
	if code, _, _ := w.run("", "secret", "remove", "acme/web"); code != 2 {
		t.Errorf("no name, no --all: exit %d", code)
	}
}

var dotenv = "# the app\n" +
	"STRIPE_SECRET_KEY=" + stripeValue + "\n" +
	"TWILIO_ACCOUNT_SID=AC_dummy\n" +
	"APP_NAME=shop\n" +
	"MY_SERVICE_TOKEN=tok_dummy_2\n" +
	"DATABASE_URL=postgres://app:pw@db/app\n" +
	"PATH=/usr/bin\n" +
	"BROKEN=\"one\ntwo\"\n"

func TestImportSuggestsAndTakesTheSuggestionsWithYes(t *testing.T) {
	w := newWorld(t)
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte(dotenv), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.run("", "secret", "import", "acme/web", "--from", file, "--dry-run")
	want := "  STRIPE_SECRET_KEY        secret for api.stripe.com: Stripe's key\n" +
		"  TWILIO_ACCOUNT_SID       plain: Twilio's setting, not a secret\n" +
		"  APP_NAME                 skip: abox does not know it. Answer p for a plain value that the agents can read, or s for a secret\n" +
		"  MY_SERVICE_TOKEN         skip: looks secret, and abox does not know its host\n" +
		"  DATABASE_URL             skip: looks secret, and abox does not know its host\n" +
		"  PATH                     skip: PATH is reserved: abox and the agents' tools rely on it\n" +
		"  BROKEN                   skip: its value spans several lines (a repository value is one line)\n" +
		"dry run: nothing was sent\n"
	if code != 0 || !strings.HasSuffix(out, want) {
		t.Fatalf("exit %d %s\n%s", code, errOut, out)
	}
	if len(w.records()) != 0 {
		t.Error("a dry run sent something")
	}
	// --yes skips an unknown variable, never makes it plain
	if code, out, errOut := w.run("", "secret", "import", "acme/web", "--from", file, "--yes"); code != 0 ||
		!strings.Contains(out, "\n✓ Set 2 values for acme/web: STRIPE_SECRET_KEY, TWILIO_ACCOUNT_SID\n") {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	names := []string{}
	for _, r := range w.records() {
		names = append(names, r.Name+":"+r.Class)
	}
	if strings.Join(names, " ") != "STRIPE_SECRET_KEY:secret TWILIO_ACCOUNT_SID:plain" {
		t.Errorf("%v", names)
	}
	w.nowhere(stripeValue)
}

// A name given twice is skipped on every line and said once; the store takes a name once per batch.
func TestImportSkipsANameGivenTwice(t *testing.T) {
	w := newWorld(t)
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte("APP_NAME=shop\nSTRIPE_SECRET_KEY="+stripeValue+"\nAPP_NAME=store\nTWILIO_ACCOUNT_SID=AC123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.run("", "secret", "import", "acme/web", "--from", file, "--dry-run")
	want := "  APP_NAME                 skip: APP_NAME is given twice (lines 1 and 3): one may be imported\n" +
		"  STRIPE_SECRET_KEY        secret for api.stripe.com: Stripe's key\n" +
		"  TWILIO_ACCOUNT_SID       plain: Twilio's setting, not a secret\n" +
		"dry run: nothing was sent\n"
	if code != 0 || !strings.HasSuffix(out, want) {
		t.Fatalf("exit %d %s\n%s", code, errOut, out)
	}
	w.h.Prompt.Answers = []string{"", ""}
	if code, out, errOut := w.run("", "secret", "import", "acme/web", "--from", file); code != 0 {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if len(w.h.Prompt.Questions) != 2 || !strings.HasPrefix(w.h.Prompt.Questions[0], "How should STRIPE_SECRET_KEY ") || !strings.HasPrefix(w.h.Prompt.Questions[1], "How should TWILIO_ACCOUNT_SID ") {
		t.Errorf("%q", w.h.Prompt.Questions)
	}
	names := []string{}
	for _, r := range w.records() {
		names = append(names, r.Name)
	}
	if strings.Join(names, " ") != "STRIPE_SECRET_KEY TWILIO_ACCOUNT_SID" {
		t.Errorf("%v", names)
	}
	if code, out, errOut := w.run("", "secret", "import", "acme/web", "--from", file, "--only", "APP_NAME", "--yes"); code != 0 || !strings.HasSuffix(out, "nothing to import\n") {
		t.Errorf("exit %d %q %q", code, out, errOut)
	}
}

func TestImportAsksForEachVariable(t *testing.T) {
	w := newWorld(t)
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte(dotenv), 0o600); err != nil {
		t.Fatal(err)
	}
	// STRIPE: Enter; TWILIO: skip; APP_NAME: plain; MY_SERVICE_TOKEN: secret, a bad host, then a good one;
	// DATABASE_URL: skip; PATH and BROKEN are not asked
	w.h.Prompt.Answers = []string{"", "k", "p", "s", "localhost", "s", "api.example.com", ""}
	code, out, errOut := w.run("", "secret", "import", "acme/web", "--from", file, "--only", "STRIPE_SECRET_KEY,TWILIO_ACCOUNT_SID,APP_NAME,MY_SERVICE_TOKEN,DATABASE_URL,PATH")
	if code != 0 {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if len(w.h.Prompt.Questions) != 8 || w.h.Prompt.Questions[0] != "How should STRIPE_SECRET_KEY be stored ([Enter] secret, s(ecret), p(lain) or k to skip)? " ||
		!strings.Contains(w.h.Prompt.Questions[4], "Which hosts is the value of MY_SERVICE_TOKEN sent to") {
		t.Errorf("%q", w.h.Prompt.Questions)
	}
	got := map[string]string{}
	for _, r := range w.records() {
		got[r.Name] = r.Class + ":" + strings.Join(r.Hosts, ",")
	}
	if len(got) != 3 || got["STRIPE_SECRET_KEY"] != "secret:api.stripe.com" || got["APP_NAME"] != "plain:" || got["MY_SERVICE_TOKEN"] != "secret:api.example.com" {
		t.Errorf("%v", got)
	}
	if !strings.Contains(errOut, `"localhost" is not a host name`) {
		t.Errorf("err %q", errOut)
	}
	if code, _, errOut := w.run("", "secret", "import", "acme/web", "--from", file, "--only", "NOPE"); code != 1 || !strings.Contains(errOut, "--only names NOPE") {
		t.Errorf("exit %d %q", code, errOut)
	}
}

func TestTheProxyFollowsTheSecrets(t *testing.T) {
	w := newWorld(t)
	restarts := func() int {
		n := 0
		for _, c := range w.h.Runner.Calls() {
			if c == "systemctl restart "+box.SecretsProxyUnit {
				n++
			}
		}
		return n
	}
	if code, _, errOut := w.run("acct_1", "secret", "set", "acme/web", "STRIPE_ACCOUNT", "--plain"); code != 0 || restarts() != 0 {
		t.Fatalf("a plain value: exit %d %q, %d restarts", code, errOut, restarts())
	}
	if _, err := os.Stat(w.path("etc/systemd/system/" + box.SecretsProxyUnit)); err == nil {
		t.Fatal("a proxy with no secret")
	}
	if code, out, errOut := w.run(stripeValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY", "-v"); code != 0 || restarts() != 1 ||
		!strings.Contains(out, "issued the box CA for api.stripe.com") {
		t.Fatalf("exit %d %q %q, %d restarts", code, out, errOut, restarts())
	}
	cred := box.RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY")
	unit := w.read("etc/systemd/system/" + box.SecretsProxyUnit)
	for _, want := range []string{
		"LoadCredentialEncrypted=secrets_ca_key:" + w.path("etc/credstore.encrypted/abox-secrets-ca-key.cred") + "\n",
		"LoadCredentialEncrypted=" + cred + ":" + w.path("etc/credstore.encrypted/"+box.CredentialFile(cred)) + "\n",
		"ExecStart=" + w.path("opt/abox/bin/abox") + " secret proxy\n", "SyslogIdentifier=secrets-proxy\n", "DynamicUser=yes\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("the unit has no %q:\n%s", want, unit)
		}
	}
	if strings.Contains(unit, "__ABOX_") {
		t.Errorf("a placeholder is left:\n%s", unit)
	}
	bindings, err := box.ParseBindings([]byte(w.read("etc/abox/proxy/bindings.json")))
	if err != nil || len(bindings.Bindings) != 1 || bindings.Bindings[0].Credential != cred || bindings.Bindings[0].Placeholder != w.records()[1].Placeholder {
		t.Fatalf("%v %+v", err, bindings)
	}
	if !strings.Contains(w.read("etc/abox/proxy/env"), "HTTPS_PROXY=http://127.0.0.1:49382\n") {
		t.Error("the proxy's environment")
	}
	ca := w.read("etc/abox/proxy/ca.crt")
	if !box.ProxyCACurrent([]byte(ca), []string{"api.stripe.com"}, time.Now()) || !strings.HasSuffix(w.read("etc/abox/proxy/ca-bundle.pem"), ca) {
		t.Error("the CA or the bundle")
	}
	if _, ok := w.sealed[box.SecretsCAKey]; !ok || !strings.Contains(w.read("etc/abox/instance.json"), `"`+box.SecretsProxyUnit+`"`) {
		t.Error("the CA's key is not sealed, or the unit not recorded")
	}
	w.nowhere(stripeValue)

	w.run(otherValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY")
	if restarts() != 2 || w.read("etc/abox/proxy/ca.crt") != ca {
		t.Errorf("rotation: %d restarts, CA changed %v", restarts(), w.read("etc/abox/proxy/ca.crt") != ca)
	}
	w.run("key_dummy_9", "secret", "set", "acme/api", "ALGOLIA_API_KEY")
	if w.read("etc/abox/proxy/ca.crt") == ca || !box.ProxyCACurrent([]byte(w.read("etc/abox/proxy/ca.crt")), []string{"*.algolia.net", "*.algolianet.com", "api.stripe.com"}, time.Now()) {
		t.Error("a new host did not issue the CA again")
	}

	w.run("", "secret", "remove", "acme/web", "STRIPE_SECRET_KEY")
	if code, _, errOut := w.run("", "secret", "remove", "acme/api", "--all"); code != 0 {
		t.Fatalf("exit %d %q", code, errOut)
	}
	for _, gone := range []string{"etc/systemd/system/" + box.SecretsProxyUnit, "etc/abox/proxy", "etc/credstore.encrypted/abox-secrets-ca-key.cred"} {
		if _, err := os.Stat(w.path(gone)); err == nil {
			t.Errorf("%s stayed", gone)
		}
	}
	if m := w.read("etc/abox/instance.json"); strings.Contains(m, box.SecretsProxyUnit) || strings.Contains(m, box.SecretsCAKey) {
		t.Errorf("the manifest still names the proxy:\n%s", m)
	}
	if !w.h.Runner.Called("systemctl disable --now " + box.SecretsProxyUnit) {
		t.Error("the proxy was not stopped")
	}
	if len(w.records()) != 1 {
		t.Errorf("%+v", w.records())
	}
}

func TestANewBinaryRestartsTheProxy(t *testing.T) {
	w := newWorld(t)
	restarts := func() int {
		n := 0
		for _, c := range w.h.Runner.Calls() {
			if c == "systemctl restart "+box.SecretsProxyUnit {
				n++
			}
		}
		return n
	}
	bin := w.path("opt/abox/bin/abox")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("release one"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.run(stripeValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY")
	w.h.Runner.On("systemctl", "is-active").Exits(0) // the proxy runs
	before := restarts()
	w.run("staging", "secret", "set", "acme/web", "APP_MODE", "--plain")
	if restarts() != before {
		t.Fatalf("restarted with an unchanged binary")
	}
	if err := os.WriteFile(bin, []byte("release two"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.run("production", "secret", "set", "acme/web", "APP_MODE", "--plain")
	if restarts() != before+1 {
		t.Errorf("the new binary did not restart the proxy: %d -> %d", before, restarts())
	}
}

// A slug in another case is stored as the box spells it, so the agents' processes find its file.
func TestABatchSkipsTheBoxsNamesAndASlugTakesTheBoxsSpelling(t *testing.T) {
	w := newWorld(t)
	if err := os.MkdirAll(w.path("etc/abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.path("etc/abox/provider-env"), []byte("OPENAI_API_KEY provider_openai\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.path("etc/abox/config.json"), []byte(`{"schema_version":4,"repos":[{"slug":"Acme/Web","base":"main"}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdin := "OPENAI_API_KEY=" + testkey.Of("openai", "dummy-0123456789") + "\nAPP_MODE=staging\n"
	code, out, errOut := w.run(stdin, "secret", "put", "acme/web", "OPENAI_API_KEY=secret:api.openai.com", "APP_MODE=plain")
	if code != 0 {
		t.Fatalf("exit %d %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "skipped OPENAI_API_KEY: OPENAI_API_KEY is reserved on this box, because a provider's key sets it") {
		t.Errorf("out %q", out)
	}
	recs := w.records()
	if len(recs) != 1 || recs[0].Repo != "Acme/Web" || recs[0].Name != "APP_MODE" {
		t.Fatalf("%+v", recs)
	}
	if !strings.HasSuffix(w.read("etc/abox/repo-env/Acme__Web.env"), "\nAPP_MODE=staging\n") {
		t.Errorf("the env file is not the box's spelling: %q", w.read("etc/abox/repo-env/Acme__Web.env"))
	}
	if strings.Contains(errOut, "is not one of this box's repositories") {
		t.Errorf("warned about a configured repository: %s", errOut)
	}
	if code, _, _ := w.run("OPENAI_API_KEY="+testkey.Of("openai", "dummy-0123456789")+"\nOPENAI_API_KEY=x\n", "secret", "put", "acme/web", "OPENAI_API_KEY=secret:api.openai.com", "OPENAI_API_KEY=plain"); code == 0 {
		t.Error("a batch of reserved names was accepted")
	}
	if code, _, errOut := w.run("", "secret", "remove", "ACME/WEB", "APP_MODE"); code != 0 || len(w.records()) != 0 {
		t.Errorf("exit %d %s %+v", code, errOut, w.records())
	}
}

func TestARepositoryOnlyInTheAdminsFileGetsNoWarning(t *testing.T) {
	home := ""
	w := newWorldWith(t, map[string]string{"ABOX_ADMIN_USER": "tester"}, func(w *world) {
		home = filepath.Join(w.root, "home", "tester")
		w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
		w.h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	})
	if err := os.MkdirAll(filepath.Join(home, ".abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".abox", "config.json"), []byte(`{"schema_version":4,"repos":[{"slug":"acme/new","base":"main"}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.path("etc/abox/config.json"), []byte(`{"schema_version":4,"repos":[{"slug":"acme/old","base":"main"}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.run("APP_MODE=staging\n", "secret", "put", "acme/new", "APP_MODE=plain")
	if code != 0 {
		t.Fatalf("exit %d %s %s", code, out, errOut)
	}
	if strings.Contains(errOut, "is not one of this box's repositories") {
		t.Errorf("warned about a repository of the admin's file: %s", errOut)
	}
	if code, _, errOut := w.run("APP_MODE=staging\n", "secret", "put", "acme/other", "APP_MODE=plain"); code != 0 || !strings.Contains(errOut, "acme/other is not one of this box's repositories yet") {
		t.Errorf("exit %d, err %q", code, errOut)
	}
	// --adding (repos add's): the repository is being added, so no warning that it is not one yet
	if code, _, errOut := w.run("APP_MODE=staging\n", "secret", "put", "--adding", "acme/third", "APP_MODE=plain"); code != 0 || strings.Contains(errOut, "acme/third is not one") {
		t.Errorf("--adding: exit %d, err %q", code, errOut)
	}
}

// Every secret is sealed to a staged file first: a failing seal leaves earlier values as they were.
func TestPutOfSeveralValuesIsAllOrNothing(t *testing.T) {
	encrypts, failAt := 0, 0
	w := newWorldWith(t, nil, func(w *world) {
		w.h.Runner.On("systemd-creds", "encrypt").Responds(func(c sys.Cmd) sys.Result {
			encrypts++
			if encrypts == failAt {
				return sys.Result{ExitCode: 1}
			}
			_ = os.WriteFile(c.Args[len(c.Args)-1], []byte(fmt.Sprintf("sealed %d\n", encrypts)), 0o600)
			return sys.Result{}
		})
	})
	names := []string{"A_TOKEN", "B_TOKEN", "C_TOKEN"}
	args := []string{"secret", "put", "acme/web"}
	stdin := ""
	for _, n := range names {
		args = append(args, n+"=secret:api.example.com")
		stdin += n + "=" + testkey.Of("openai", n) + "\n"
	}
	if code, out, errOut := w.run(stdin, args...); code != 0 {
		t.Fatalf("exit %d %s %s", code, out, errOut)
	}
	files := func() map[string]string {
		got := map[string]string{}
		entries, _ := os.ReadDir(w.path("etc/credstore.encrypted"))
		for _, e := range entries {
			data, _ := os.ReadFile(w.path("etc/credstore.encrypted/" + e.Name()))
			got[e.Name()] = string(data)
		}
		return got
	}
	before, records := files(), w.records()
	failAt = encrypts + 3
	if code, _, _ := w.run(stdin, args...); code == 0 {
		t.Fatal("a failed seal succeeded")
	}
	if after := files(); !reflect.DeepEqual(after, before) {
		t.Errorf("the credentials changed:\nbefore %v\nafter  %v", before, after)
	}
	if !reflect.DeepEqual(w.records(), records) {
		t.Errorf("the records changed: %+v", w.records())
	}
}

// A plain value under 8 characters is not masked (a short word would be masked everywhere).
func TestAShortPlainValueIsSaidNotToBeMasked(t *testing.T) {
	w := newWorld(t)
	code, out, errOut := w.run("APP_MODE=staging\nAPP_URL=https://staging.example.com\n", "secret", "put", "acme/web", "APP_MODE=plain", "APP_URL=plain")
	if code != 0 {
		t.Fatalf("exit %d %s %s", code, out, errOut)
	}
	if out != "✓ Set 2 values for acme/web: APP_MODE, APP_URL\n! APP_MODE is a short plain value, so abox does not mask it in what it publishes\n" {
		t.Errorf("%s", out)
	}
}

func TestAWildcardOverAPublicSuffixIsRefused(t *testing.T) {
	w := newWorld(t)
	code, _, errOut := w.run("A_TOKEN="+testkey.Of("openai", "a-0123456789")+"\n", "secret", "put", "acme/web", "A_TOKEN=secret:*.vercel.app")
	if code == 0 || !strings.Contains(errOut, `"*.vercel.app" covers every site under the public suffix vercel.app`) || len(w.records()) != 0 {
		t.Fatalf("exit %d, err %q, records %+v", code, errOut, w.records())
	}
	code, _, errOut = w.run("a-0123456789\n", "secret", "set", "acme/web", "A_TOKEN", "--host", "*.co.uk")
	if code == 0 || !strings.Contains(errOut, `"*.co.uk" covers every site under the public suffix co.uk`) {
		t.Fatalf("set: exit %d, err %q", code, errOut)
	}
}

// A secret bound to the repo host's domain, or a credential-shaped plain value, is accepted with a warning.
func TestARepoHostBoundSecretOrAPlainCredentialIsAcceptedWithAWarning(t *testing.T) {
	w := newWorld(t)
	contracttest.BindRepoHost(t, w.root, &contracttest.RepoHostFake{Remote: "https://gitlab.example.com"})
	code, _, errOut := w.run("NODE_AUTH_TOKEN="+testkey.Of("npm", "0123456789abcdef")+"\nDEPLOY_KEY="+testkey.Of("gitlab", "AbCdEfGhIjKlMnOpQrSt")+
		"\nNPM_TOKEN="+testkey.Of("npm", "0123456789abcdef")+"\nAPP_URL=https://example.com\n",
		"secret", "put", "acme/web", "NODE_AUTH_TOKEN=secret:registry.gitlab.example.com", "DEPLOY_KEY=plain", "NPM_TOKEN=secret:registry.npmjs.org", "APP_URL=plain")
	if code != 0 || len(w.records()) != 4 {
		t.Fatalf("exit %d, err %q", code, errOut)
	}
	for _, want := range []string{
		"abox: warning: NODE_AUTH_TOKEN is bound to the repo host (registry.gitlab.example.com): the agents could act with it, which abox otherwise never lets them",
		"abox: warning: DEPLOY_KEY is a plain value that looks like a credential: the agents could act with it",
		"use a token that can only read packages",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("missing %q in %q", want, errOut)
		}
	}
	if strings.Contains(errOut, "APP_URL") || strings.Contains(errOut, "NPM_TOKEN") || strings.Contains(errOut, "glpat-AbCd") {
		t.Errorf("warned about APP_URL or NPM_TOKEN, or printed the value: %q", errOut)
	}
}
