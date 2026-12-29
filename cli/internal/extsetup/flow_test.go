package extsetup_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup"
	"github.com/taseenb/abox/cli/internal/ui"
)

// acme: the fixture's view as the box's `abox ext ops acme --json` gives it: a setup of three choices (a new App
// through the browser, an App you have, a token).
func acme(t *testing.T) extsetup.View {
	t.Helper()
	data, err := os.ReadFile("testdata/acme/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, "acme")
	if err != nil {
		t.Fatal(err)
	}
	v := extsetup.View{ID: m.ID, Setup: m.Setup}
	for _, name := range m.OpNames() {
		o := extsetup.Op{Name: ext.OpName(m.ID, name), Specs: m.Ops[name].Args}
		if h := m.Ops[name].Handoff; h != nil {
			o.Handoff = h.Origins
		}
		v.Ops = append(v.Ops, o)
	}
	return v
}

type ran struct {
	op, secret, value string
	words             []string
}

// fake: the flow's driver, its forms answered in order, its ops recorded (a refusal for each error in refuse, in turn).
type fake struct {
	t       *testing.T
	answers []func(fields []ui.Field)
	titles  []string
	ran     []ran
	refuse  []error
	reads   map[string]string
	printed [][]string
	waited  []string
	files   map[string]string
	browsed []string
	// noBrowser: the driver opens no browser here (the box itself)
	noBrowser bool
	// noTerminal: a form past the scripted answers is ui.ErrNoTerminal; printErr: a people verb's Print's error
	noTerminal bool
	printErr   error
}

func (f *fake) Form(_ context.Context, title string, fields ...ui.Field) error {
	f.titles = append(f.titles, title)
	if len(f.answers) == 0 && f.noTerminal {
		return ui.ErrNoTerminal
	}
	if len(f.answers) == 0 {
		f.t.Fatalf("a form %q no answer was scripted for", title)
	}
	a := f.answers[0]
	f.answers = f.answers[1:]
	a(fields)
	return nil
}

func (f *fake) Wait(_ context.Context, line string) error {
	f.waited = append(f.waited, line)
	return nil
}

func (f *fake) Op(_ context.Context, op string, words []string, secret string, value []byte) error {
	f.ran = append(f.ran, ran{op: op, words: words, secret: secret, value: string(value)})
	if len(f.refuse) > 0 {
		err := f.refuse[0]
		f.refuse = f.refuse[1:]
		return err
	}
	return nil
}

func (f *fake) Read(_ context.Context, verb []string) ([]byte, error) {
	if out, ok := f.reads[strings.Join(verb, " ")]; ok {
		return []byte(out), nil
	}
	return nil, errors.New("no such read")
}

func (f *fake) Print(_ context.Context, verb []string) error {
	f.printed = append(f.printed, verb)
	if verb[0] == "people" {
		return f.printErr
	}
	return nil
}

func (f *fake) ReadFile(path string, limit int) (string, []byte, error) {
	data, ok := f.files[path]
	switch {
	case !ok:
		return path, nil, errors.New("cannot read " + path)
	case len(data) > limit:
		return path, nil, errors.New(path + " is too long")
	}
	return path, []byte(strings.TrimSpace(data)), nil
}

func (f *fake) Browse(_ context.Context, path string) (bool, error) {
	f.browsed = append(f.browsed, path)
	return !f.noBrowser, nil
}

func (f *fake) Hint() string  { return "abox -b my-box " }
func (f *fake) Where() string { return "my-box" }

func pick(label string) func([]ui.Field) {
	return func(fs []ui.Field) { *fs[0].Radio = label }
}

func run(t *testing.T, f *fake) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := (&extsetup.Flow{View: acme(t), D: f, Out: &out, Err: &errOut}).Run(context.Background())
	return out.String(), errOut.String(), err
}

// The token: its help's lines, link and wait; the token asked masked and checked here (pattern, max_len) before any op
// runs; the op's fixed args; a refusal asked again (retry); then the setup's read.
func TestTheSetupsTokenChoice(t *testing.T) {
	const token = "fake_acme_token_for_the_test"
	f := &fake{t: t, refuse: []error{errors.New("Acme refused the token")},
		reads: map[string]string{"ext op acme token_help": `{"op": "acme.token_help", "result": {"lines": ["Make a token on Acme."],
			"link": {"label": "Tokens", "url": "https://acme.example/tokens"}, "wait": "Press Enter once it is made"}}`}}
	f.answers = []func([]ui.Field){pick("A token"),
		func(fs []ui.Field) {
			if len(fs) != 1 || !fs[0].Secret || fs[0].TextInput == nil {
				t.Fatalf("the token's field: %+v", fs)
			}
			for _, bad := range []string{"", "has space", strings.Repeat("a", 65)} {
				if err := fs[0].Check(bad); err == nil || strings.Contains(err.Error(), bad) && bad != "" {
					t.Errorf("%q: %v", bad, err)
				}
			}
			if err := fs[0].Check(token); err != nil {
				t.Errorf("the token is refused: %v", err)
			}
			*fs[0].TextInput = "wrong_token"
		},
		func(fs []ui.Field) { *fs[0].Confirm = true }, // try again
		func(fs []ui.Field) { *fs[0].TextInput = token + "\n" }}
	out, errOut, err := run(t, f)
	if err != nil {
		t.Fatal(err)
	}
	want := []ran{{op: "set_token", words: []string{"use=true"}, secret: "token", value: "wrong_token"},
		{op: "set_token", words: []string{"use=true"}, secret: "token", value: token}}
	if len(f.ran) != 2 || !slices.Equal(f.ran[1].words, want[1].words) || f.ran[0].value != want[0].value || f.ran[1].secret != "token" || f.ran[1].value != token {
		t.Errorf("ran %+v", f.ran)
	}
	for _, s := range []string{"Connect Acme\n", "  A new Acme App: Made in your browser, through the box's web UI.\n",
		"Make a token on Acme.\n", "  Tokens: https://acme.example/tokens\n"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing from %q", s, out)
		}
	}
	if !slices.Equal(f.waited, []string{"Press Enter once it is made"}) || !strings.Contains(errOut, "Acme refused the token") ||
		len(f.printed) != 1 || strings.Join(f.printed[0], " ") != "ext op acme status" {
		t.Errorf("waited %q, err %q, printed %q", f.waited, errOut, f.printed)
	}
	if strings.Contains(out+errOut, token) {
		t.Error("the token was printed")
	}
}

// An App you have: the App ID checked by its pattern, the key read from a file on this machine and sent on stdin only,
// the file named to delete, then the reach's lines.
func TestTheSetupsAppChoiceReadsTheKeyHere(t *testing.T) {
	const key = "fake-acme-app-key-for-the-test\nits second line"
	f := &fake{t: t, files: map[string]string{"/home/t/app.pem": key + "\n", "/home/t/big.pem": strings.Repeat("k", 5000)},
		reads: map[string]string{
			"ext op acme app_help":  `{"result": {"lines": ["The App ID is on its General page."]}}`,
			"ext op acme app_reach": `{"result": {"lines": ["The App reaches acme/web."]}}`}}
	f.answers = []func([]ui.Field){pick("An Acme App you have"),
		func(fs []ui.Field) {
			if len(fs) != 2 || fs[1].Secret || !strings.Contains(fs[1].Label, "a file on this machine") {
				t.Fatalf("the App's fields: %+v", fs)
			}
			for _, bad := range []string{"abc", "0123", "1234567890123"} {
				if fs[0].Check(bad) == nil {
					t.Errorf("the App ID %q passed", bad)
				}
			}
			if fs[1].Check("/home/t/nope.pem") == nil || fs[1].Check("/home/t/big.pem") == nil || fs[1].Check("/home/t/app.pem") != nil {
				t.Error("the key file's check")
			}
			*fs[0].TextInput, *fs[1].TextInput = "123456", "/home/t/app.pem"
		}}
	out, _, err := run(t, f)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.ran) != 1 || f.ran[0].op != "set_app" || !slices.Equal(f.ran[0].words, []string{"app_id=123456"}) ||
		f.ran[0].secret != "key" || f.ran[0].value != key {
		t.Errorf("ran %+v", f.ran)
	}
	for _, s := range []string{"The App ID is on its General page.\n",
		"The key reached my-box on standard input only. Delete its file from this machine: rm /home/t/app.pem\n",
		"The App reaches acme/web.\n"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing from %q", s, out)
		}
	}
	if strings.Contains(out, "fake-acme-app-key") {
		t.Error("the key was printed")
	}
}

// A hand-off asks its args in one form (each checked as the op step checks it, an empty one left out), then opens the
// box's web UI on the op's form with them filled, and waits: no op runs from here. Where the driver opens no browser
// (the box itself) it names the command that does.
func TestTheSetupsHandoffOpensTheWebsForm(t *testing.T) {
	typed := func(org string) func([]ui.Field) {
		return func(fs []ui.Field) {
			if len(fs) != 1 || fs[0].Label != "org" || fs[0].TextInput == nil || fs[0].Secret {
				t.Fatalf("the hand-off's form: %+v", fs)
			}
			if fs[0].Check("Bad Org") == nil || fs[0].Check("") != nil || fs[0].Check(strings.Repeat("a", 40)) == nil {
				t.Error("org is checked by its pattern and max_len, and may be left empty")
			}
			*fs[0].TextInput = org
		}
	}
	for _, tc := range []struct {
		org, path string
		noBrowser bool
		want      string
	}{
		{"acme-co", "/config/extensions?op=acme.app_begin&acme.app_begin.org=acme-co", false,
			"A new Acme App continues in your browser. The form is open in the box's web UI, with your answers filled in. " +
				"Check them and press Continue in the browser there.\n"},
		{" ", "/config/extensions?op=acme.app_begin", false, "The form is open"},
		{"acme-co", "/config/extensions?op=acme.app_begin&acme.app_begin.org=acme-co", true,
			"A new Acme App continues in a browser, in the box's web UI. This command prints the ssh tunnel to run on your " +
				"computer and a login link that opens the form, with your answers filled in:\n" +
				"  abox -b my-box web --open '/config/extensions?op=acme.app_begin&acme.app_begin.org=acme-co'\n"},
	} {
		f := &fake{t: t, answers: []func([]ui.Field){pick("A new Acme App"), typed(tc.org)}, noBrowser: tc.noBrowser}
		out, _, err := run(t, f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, tc.want) || len(f.ran) != 0 || len(f.waited) != 1 || len(f.printed) != 1 {
			t.Errorf("out %q, ran %+v, waited %q", out, f.ran, f.waited)
		}
		if !slices.Equal(f.browsed, []string{tc.path}) || f.titles[1] != "acme.app_begin" {
			t.Errorf("browsed %q, titles %q", f.browsed, f.titles)
		}
	}
}

// The form's page: the op, then each arg as ID.NAME.ARG, encoded for a query.
func TestOpFormPath(t *testing.T) {
	got := extsetup.OpFormPath("github.app_begin", map[string]string{"workflows": "true", "owner": "a b&c"})
	if got != "/config/extensions?op=github.app_begin&github.app_begin.owner=a+b%26c&github.app_begin.workflows=true" {
		t.Errorf("%q", got)
	}
}

// An extension with no setup is refused with the one command that lists its operations; a core read is its command.
func TestNoSetupIsRefusedWithItsOps(t *testing.T) {
	v := acme(t)
	v.Setup = nil
	err := (&extsetup.Flow{View: v, D: &fake{t: t}, Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}).Run(context.Background())
	if err == nil || err.Error() != "extension acme has no guided setup. Run abox -b my-box ext ops acme to see its operations" {
		t.Errorf("got %v", err)
	}
	for read, want := range map[string]string{"repos.host": "repos host", "projects.list": "project list", "doctor.report": "doctor", "status": "ext op acme status", "acme.status": "ext op acme status"} {
		if got := strings.Join(extsetup.ReadVerb("acme", read), " "); got != want {
			t.Errorf("%s: %q", read, got)
		}
	}
}
