package secretcmd

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

// Each case draws one program (a choice or a form): a test's keys are read at once, so a second program would find
// none left (a terminal gives each its own).

const (
	down = "\x1b[B"
	esc  = "\x1b"
)

var escape = regexp.MustCompile(`\x1b\[[0-9;?<>=$]*[a-zA-Z~]`)

// screen: what a terminal shows of drawn text, its escapes gone.
func screen(drawn string) string { return escape.ReplaceAllString(drawn, "") }

// term runs args with keys typed on a terminal (standard input and error a terminal's).
func (w *world) term(keys string, args ...string) (int, string, string) {
	w.h.Env.InTTY, w.h.Env.ErrTTY = true, true
	defer func() { w.h.Env.InTTY, w.h.Env.ErrTTY = false, false }()
	return w.run(keys, args...)
}

// repos: the box's configuration names acme/api and acme/web.
func (w *world) repos() {
	w.t.Helper()
	if err := os.WriteFile(w.path("etc/abox/config.json"), []byte(`{"schema_version":4,"repos":[{"slug":"acme/web"},{"slug":"acme/api"}]}`+"\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// The value is asked in a form, shown as • while typed and "hidden" once answered: it is in no output, file or command
// line, only in the sealed credential.
func TestSetAsksTheValueHiddenOnATerminal(t *testing.T) {
	w := newWorld(t)
	code, out, errOut := w.term(stripeValue+"\r", "secret", "set", "acme/web", "STRIPE_SECRET_KEY")
	if code != 0 || w.sealed[box.RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY")] != stripeValue {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if drawn := screen(errOut); !strings.Contains(drawn, "STRIPE_SECRET_KEY for acme/web") || !strings.Contains(drawn, "Value  hidden") {
		t.Errorf("the form: %q", drawn)
	}
	if strings.Contains(out+errOut, stripeValue) || strings.Contains(out+errOut, stripeValue[8:]) {
		t.Error("the value was drawn or printed")
	}
	w.nowhere(stripeValue)
}

// A name not given is asked in the same form, checked as set checks it: a reserved name keeps the form on it (Esc
// leaves, exit 130, nothing set).
func TestSetAsksTheNameItWasNotGiven(t *testing.T) {
	w := newWorld(t)
	code, out, errOut := w.term("MY_API_KEY\r"+otherValue+"\r", "secret", "set", "acme/web", "--host", "api.example.com")
	if code != 0 || w.sealed[box.RepoSecretCredential("acme/web", "MY_API_KEY")] != otherValue ||
		!strings.HasPrefix(out, "✓ Set secret MY_API_KEY for acme/web · sent to api.example.com only") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if drawn := screen(errOut); !strings.Contains(drawn, "A secret for acme/web") || !strings.Contains(drawn, "Name   MY_API_KEY") {
		t.Errorf("the form: %q", drawn)
	}
	w.nowhere(otherValue)

	// accepted, the second Enter would end the form (an empty plain value is one) and set would refuse PATH: exit 2
	code, out, errOut = w.term("PATH\r\r"+esc, "secret", "set", "acme/web", "--plain")
	if code != 130 || !strings.HasSuffix(errOut, "abox: cancelled\n") || len(w.records()) != 1 {
		t.Fatalf("a reserved name: exit %d: %q %q", code, out, errOut)
	}
}

// Without a terminal (or with ABOX_NON_INTERACTIVE=1) a verb missing a word says its usage error, as it always did.
func TestWithoutATerminalAVerbKeepsItsUsageError(t *testing.T) {
	w := newWorld(t)
	w.repos()
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte("APP_MODE=dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"secret", "set"}, "secret set needs a repository, OWNER/REPO, and a NAME"},
		{[]string{"secret", "set", "acme/web"}, "secret set needs a repository, OWNER/REPO, and a NAME"},
		{[]string{"secret", "import", "--from", file}, "secret import needs a repository, OWNER/REPO, and --from FILE"},
		{[]string{"secret", "remove"}, "secret remove needs a repository, OWNER/REPO, and a NAME or --all"},
		{[]string{"secret", "remove", "acme/web"}, "secret remove needs a repository, OWNER/REPO, and a NAME or --all"},
		{[]string{"secret", "remove", "--all"}, "secret remove needs a repository, OWNER/REPO, and a NAME or --all"},
	} {
		code, out, errOut := w.run("", c.args...)
		if code != 2 || !strings.Contains(errOut, "abox: "+c.want+"\nusage: ") || out != "" {
			t.Errorf("no terminal %v: exit %d %q %q", c.args, code, out, errOut)
		}
		w.h.Env.Getenv = chained(w.h.Env.Getenv, "ABOX_NON_INTERACTIVE", "1")
		code, out, errOut = w.term("\r", c.args...)
		w.h.Env.Getenv = chained(w.h.Env.Getenv, "ABOX_NON_INTERACTIVE", "")
		if code != 2 || !strings.Contains(errOut, "abox: "+c.want+"\nusage: ") || out != "" {
			t.Errorf("non-interactive %v: exit %d %q %q", c.args, code, out, errOut)
		}
	}
	if len(w.records()) != 0 || len(w.sealed) != 0 {
		t.Error("a refusal set something")
	}
}

func chained(get func(string) string, key, value string) func(string) string {
	return func(k string) string {
		if k == key {
			return value
		}
		return get(k)
	}
}

// import without a repository offers the box's: its configuration's, then those holding values, each with its count.
func TestImportAsksForTheRepository(t *testing.T) {
	w := newWorld(t)
	w.repos()
	w.run("acct_1", "secret", "set", "acme/old", "STRIPE_ACCOUNT", "--plain")
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte("STRIPE_SECRET_KEY="+stripeValue+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.term(down+"\r", "secret", "import", "--from", file, "--yes")
	if code != 0 || !strings.Contains(out, "✓ Set secret STRIPE_SECRET_KEY for acme/web") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if drawn := screen(errOut); !strings.Contains(drawn, "Which repository?  acme/web") {
		t.Errorf("%q", drawn)
	}
	w.nowhere(stripeValue)
}

var ticked = "STRIPE_SECRET_KEY=" + stripeValue + "\nTWILIO_ACCOUNT_SID=AC_dummy\nAPP_NAME=shop\nPATH=/usr/bin\n"

// On a terminal the variables become a checklist: the ones abox would import ticked, one it does not know unticked.
func TestImportTicksTheVariablesOnATerminal(t *testing.T) {
	w := newWorld(t)
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte(ticked), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.term("\r", "secret", "import", "acme/web", "--from", file)
	if code != 0 || !strings.Contains(out, "  APP_NAME                 skip: abox does not know it\n") ||
		!strings.Contains(screen(errOut), "Variables  STRIPE_SECRET_KEY, TWILIO_ACCOUNT_SID") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if recs := w.records(); len(recs) != 2 {
		t.Errorf("%+v", recs)
	}
	// TWILIO_ACCOUNT_SID unticked: the answer's line names STRIPE_SECRET_KEY alone (under load the list may be drawn
	// between two keys, so TWILIO_ACCOUNT_SID can be on an earlier frame)
	code, out, errOut = w.term(down+" \r", "secret", "import", "acme/api", "--from", file)
	if drawn := screen(errOut); code != 0 || !strings.Contains(drawn, "Variables  STRIPE_SECRET_KEY\n") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	for _, r := range w.records() {
		if r.Repo == "acme/api" && r.Name != "STRIPE_SECRET_KEY" {
			t.Errorf("%+v", r)
		}
	}
	w.nowhere(stripeValue)
}

// The choices: a repository with its values' count (the configured ones first; held: those holding values), a value
// with its class and hosts.
func TestTheChoicesNoteWhatEachHolds(t *testing.T) {
	l := &List{Repos: []string{"acme/api", "acme/web"}, Values: []Value{
		{Repo: "acme/old", Name: "FEATURE", Class: box.ClassPlain},
		{Repo: "acme/web", Name: "STRIPE_ACCOUNT", Class: box.ClassPlain},
		{Repo: "acme/web", Name: "STRIPE_SECRET_KEY", Class: box.ClassSecret, Hosts: []string{"api.stripe.com"}},
	}}
	words := func(items []ui.Item) string {
		var out []string
		for _, i := range items {
			out = append(out, i.Name+" ("+i.Note+")")
		}
		return strings.Join(out, "; ")
	}
	if got := words(repoItems(l, false)); got != "acme/api (no value); acme/web (2 values); acme/old (1 value · not in the configuration)" {
		t.Errorf("set: %s", got)
	}
	if got := words(repoItems(l, true)); got != "acme/web (2 values); acme/old (1 value · not in the configuration)" {
		t.Errorf("remove: %s", got)
	}
	if got := words(valueItems(l, "ACME/WEB")); got != "STRIPE_ACCOUNT (plain); STRIPE_SECRET_KEY (secret · sent to api.stripe.com)" {
		t.Errorf("values: %s", got)
	}
}

// A ticked variable abox does not know is asked how: a secret (with its hosts) or a plain value.
func TestImportAsksHowToImportAVariableItDoesNotKnow(t *testing.T) {
	w := newWorld(t)
	unknown := []*repoflow.Suggestion{}
	for _, x := range []sys.DotenvEntry{{Name: "APP_NAME", Line: 1}, {Name: "MY_SERVICE_TOKEN", Line: 2}, {Name: "OTHER_TOKEN", Line: 3}} {
		s := repoflow.Suggest(x)
		unknown = append(unknown, &s)
	}
	// APP_NAME: plain (its default); MY_SERVICE_TOKEN: secret (its default) to api.example.com; OTHER_TOKEN: secret, no host
	w.h.Env.InTTY, w.h.Env.ErrTTY, w.h.Env.In = true, true, strings.NewReader("\r\r\rapi.example.com\r\r\r")
	w.h.Env.TermErr = &w.h.Err
	if err := classify(context.Background(), w.h.Env, unknown); err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, s := range unknown {
		got = append(got, s.Entry.Name+"="+s.Class+":"+strings.Join(s.Hosts, ","))
	}
	if strings.Join(got, " ") != "APP_NAME=plain: MY_SERVICE_TOKEN=secret:api.example.com OTHER_TOKEN=skip:" {
		t.Errorf("%v", got)
	}
	if !strings.Contains(w.h.Err.String(), "abox: OTHER_TOKEN is skipped, because a secret needs the hosts that its value is sent to\n") {
		t.Errorf("%q", w.h.Err.String())
	}
}

// remove on a terminal asks the repository (those holding values) and the name (the repository's values).
func TestRemoveAsksForTheRepositoryAndTheName(t *testing.T) {
	w := newWorld(t)
	w.repos()
	w.run(stripeValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY")
	w.run("acct_1", "secret", "set", "acme/web", "STRIPE_ACCOUNT", "--plain")
	w.run("on", "secret", "set", "acme/old", "FEATURE", "--plain")
	code, out, errOut := w.term(down+"\r", "secret", "remove", "acme/web")
	if code != 0 || !strings.HasPrefix(out, "✓ Removed STRIPE_SECRET_KEY from acme/web") ||
		!strings.Contains(screen(errOut), "Which value?  STRIPE_SECRET_KEY") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	// acme/api holds none: acme/web, then acme/old
	code, out, errOut = w.term(down+"\r", "secret", "remove", "--all")
	if code != 0 || !strings.HasPrefix(out, "✓ Removed FEATURE from acme/old") || !strings.Contains(screen(errOut), "Which repository?  acme/old") {
		t.Fatalf("--all: exit %d: %q %q", code, out, errOut)
	}
	if recs := w.records(); len(recs) != 1 || recs[0].Name != "STRIPE_ACCOUNT" {
		t.Errorf("%+v", recs)
	}
}

// The store's log is the details: hidden without -v, shown with it, printed under "Details:" when the step fails.
func TestSetIsQuiet(t *testing.T) {
	w := newWorld(t)
	code, out, _ := w.run(stripeValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY")
	if code != 0 || strings.Contains(out, "\n   ") || strings.HasPrefix(out, "   ") {
		t.Fatalf("exit %d: %q", code, out)
	}
	code, out, _ = w.run(otherValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY", "-v")
	if code != 0 || !strings.Contains(out, "   replaced secret STRIPE_SECRET_KEY for acme/web. The repository's applications see a placeholder") ||
		!strings.Contains(out, "✓ Replaced secret STRIPE_SECRET_KEY for acme/web") {
		t.Fatalf("-v: exit %d: %q", code, out)
	}
	// the proxy's folder is a file: the value is set, then the proxy fails
	if err := os.RemoveAll(w.path("etc/abox/proxy")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.path("etc/abox/proxy"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.run(stripeValue, "secret", "set", "acme/web", "STRIPE_SECRET_KEY")
	if code != 1 || !strings.Contains(out, "✗ Setting STRIPE_SECRET_KEY for acme/web failed\n") ||
		!strings.Contains(errOut, "Details:\n   replaced secret STRIPE_SECRET_KEY for acme/web") {
		t.Fatalf("a failure: exit %d: %q %q", code, out, errOut)
	}
	w.nowhere(stripeValue)
	w.nowhere(otherValue)
}
