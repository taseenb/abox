package deploy

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// acmeTree: a tree that adds extsetup's fixture acme (a repository host that declares a setup) and docker (none).
func acmeTree(t *testing.T) (remote.Tree, *ext.Manifest) {
	t.Helper()
	data, err := os.ReadFile("../../extsetup/testdata/acme/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, "")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string][]byte{"extensions/acme/extension.json": data, "extensions/docker/extension.json": []byte("{}\n")} {
		if err := tw.WriteHeader(&tar.Header{Name: "./" + name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil || gz.Close() != nil {
		t.Fatal(err)
	}
	return remote.Tree{Data: buf.Bytes()}, m
}

// The install's question per declared setup: only for an extension no flag chose for, and only when the box reports it
// not connected; the next step is its setup command.
func TestTheInstallAsksADeclaredSetupOnlyWhenNoFlagChose(t *testing.T) {
	tree, _ := acmeTree(t)
	ids := func(ms []*ext.Manifest) string {
		var out []string
		for _, m := range ms {
			out = append(out, m.ID)
		}
		return strings.Join(out, ",")
	}
	for _, tc := range []struct {
		name string
		r    installRequest
		want string
	}{
		{"no flag", installRequest{}, "acme"},
		{"another extension's option", installRequest{options: pairList{"docker.x=1"}}, "acme"},
		{"its option", installRequest{options: pairList{"acme.auth=token"}}, ""},
		{"its credential", installRequest{credentials: pairList{"acme_token=/root/t"}}, ""},
	} {
		if got := ids(declaredSetups(&tc.r, tree)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	setups := declaredSetups(&installRequest{}, tree)
	for _, tc := range []struct {
		name  string
		state boxState
		want  string
	}{
		{"not connected", boxState{known: true, notConnected: map[string]string{"acme": "sudo abox acme setup"}}, "abox -b my-box acme setup"},
		{"connected", boxState{known: true, notConnected: map[string]string{}}, ""},
		{"unread", boxState{}, ""},
	} {
		tc.state.withSetups(setups)
		var got []string
		for _, s := range tc.state.next("abox -b my-box ", true, false) {
			got = append(got, s.Command)
		}
		if strings.Join(got, ",") != tc.want {
			t.Errorf("%s: next %q, want %q", tc.name, got, tc.want)
		}
		if steps := tc.state.next("abox -b my-box ", false, false); len(steps) != 0 {
			t.Errorf("%s: the install asks it, yet next lists %v", tc.name, steps)
		}
	}
}

// Yes walks acme's declared setup on the box (its token choice: the help, the token masked and sent on set_token's
// standard input only, then its read); no, or a cancel, names the setup command for later.
func TestTheInstallRunsADeclaredSetup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), hangBound)
	defer cancel()
	_, m := acmeTree(t)
	box := remote.Box{Name: "my-box", Dest: "admin@my-box.example"}
	view := extsetup.View{ID: "acme", Setup: m.Setup}
	for _, name := range []string{"status", "token_help", "set_token"} {
		view.Ops = append(view.Ops, extsetup.Op{Name: ext.OpName("acme", name), Specs: m.Ops[name].Args})
	}
	viewJSON, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	short, err := os.MkdirTemp("/tmp", "abo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	acme := func(answers ...string) (*deploy, interface{ String() string }, *scripted, func() []string) {
		h := clitest.New(map[string]string{"XDG_CONFIG_HOME": t.TempDir(), "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "ABOX_SSH_MUX": "0"})
		h.Env.In, h.Env.InTTY, h.Env.ErrTTY, h.Env.TermOut, h.Env.TermErr = strings.NewReader(""), true, true, &h.Out, &h.Err
		on := func(words string) func(sys.Cmd) bool {
			return func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(c.Args[len(c.Args)-1], words) }
		}
		h.Runner.OnCmd(on("ext ops acme")).Prints(string(viewJSON))
		h.Runner.OnCmd(on("ext op acme token_help")).Prints(`{"op":"acme.token_help","result":{"lines":["Make a token on Acme."],"link":{"label":"Its page","url":"https://acme.example/tokens"}}}`)
		h.Runner.OnCmd(on("ext op acme set_token")).Prints(`{"op":"acme.set_token","result":{"sealed":"acme_token"}}` + "\n")
		h.Runner.OnCmd(on("ext op acme status")).Prints("Acme: token mode\n")
		s := &scripted{t: t, answers: answers}
		d := &deploy{client: remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv)), ask: s.ask}
		q, done := h.Env.Quiet()
		d.offerDeclared(ctx, q, box, m)
		_ = done(nil)
		return d, &h.Out, s, func() []string {
			var out []string
			for _, c := range h.Runner.Recorded() {
				last := c.Cmd.Args[len(c.Cmd.Args)-1]
				if strings.Contains(last, "tok_123") {
					t.Errorf("the token is in an argument: %s", last)
				}
				i := strings.LastIndex(last, "' sh ")
				if !strings.Contains(last, "exec sudo -n abox") || i < 0 {
					continue // the sudo check before a run
				}
				verb := last[i+len("' sh "):]
				if strings.Contains(verb, "set_token") && (verb != "ext op acme set_token use=true --secret token=-" || c.Stdin.Text() != "tok_123") {
					t.Errorf("set_token: %s with %d bytes on stdin", verb, len(c.Stdin.Text()))
				}
				out = append(out, verb)
			}
			return out
		}
	}
	for _, answers := range [][]string{{"n"}, {}} {
		_, out, s, ran := acme(answers...)
		s.asked(t, "Connect the box to Acme now?")
		if !strings.Contains(out.String(), "Run abox -b my-box acme setup later.\n") || len(ran()) != 0 {
			t.Errorf("%q: out %q, ran %q", answers, out.String(), ran())
		}
	}
	_, out, s, ran := acme("y", "A token", "tok_123")
	s.asked(t, "Connect the box to Acme now?", "How should the box reach Acme?", "token")
	want := "ext ops acme --json,ext op acme token_help --json,ext op acme set_token use=true --secret token=-,ext op acme status"
	if got := strings.Join(ran(), ","); got != want {
		t.Errorf("ran %q, want %q", got, want)
	}
	for _, line := range []string{"Connect Acme\n", "Make a token on Acme.\n", "  Its page: https://acme.example/tokens\n", "Acme: token mode\n"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("out lacks %q:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "later") || strings.Contains(out.String(), "tok_123") {
		t.Errorf("yes: out %q", out.String())
	}
}

// hangBound: the test ends at this bound only when a bug leaves its fake terminal waiting. Under the battery's load 20
// s cancelled tests that pass, so the bound is a minute and a half.
const hangBound = 90 * time.Second
