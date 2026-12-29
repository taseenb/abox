package creds

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	core "github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/picker"
)

// The view's roles come from model show's answer: each one's model, price and key; the default alone cannot be cleared.
func TestThePickersRolesAndWrites(t *testing.T) {
	roles := PickerRoles(&core.ModelShow{Models: []core.Model{
		{Kind: "default", Ref: "a/b", SignIn: true, Price: "$4 in / $20 out per 1M tokens"},
		{Kind: "abox", Ref: "e/f", Sealed: true, Price: "no price"},
		{Kind: core.RoleKind("lead"), Ref: "c/d#high", Price: "no price"}}})
	var names []string
	for _, r := range roles {
		names = append(names, r.Name)
	}
	if strings.Join(names, " ") != "default small abox "+strings.Join(box.Roles, " ") {
		t.Errorf("roles %v", names)
	}
	lead := roles[3+indexOf(box.Roles, "lead")]
	if roles[0] != (picker.Role{Name: "default", Current: "a/b", Price: "4/20", Key: "sign-in"}) ||
		roles[1] != (picker.Role{Name: "small", Clear: true}) || roles[2] != (picker.Role{Name: "abox", Current: "e/f", Clear: true,
		Price: "no price", Key: "sealed"}) || lead != (picker.Role{Name: "lead", Current: "c/d#high", Clear: true,
		Price: "no price", Key: "no key"}) {
		t.Errorf("roles %+v", roles)
	}
	for c, want := range map[picker.Choice]ops.ModelSetArgs{
		{Role: "default", Ref: "a/b#x"}: {Target: "default", Ref: "a/b#x"},
		{Role: "small", Clear: true}:    {Target: "small", Clear: true},
		{Role: "abox", Ref: "e/f"}:      {Target: "abox", Ref: "e/f"},
		{Role: "lead", Ref: "c/d"}:      {Target: "role", Role: "lead", Ref: "c/d"},
	} {
		if got := SetArgs(c); got != want {
			t.Errorf("%+v: %+v, want %+v", c, got, want)
		}
	}
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

// The view's changes are written in order, each as model set says it: its line, then its apply's (this box's fails: its
// fake runner runs no extension); none says so.
func TestTheViewsChangesAreWrittenInOrder(t *testing.T) {
	w := modelBox(t)
	var choices []picker.Choice
	w.reg.Add(cli.Simple(cli.Spec{Path: []string{"pickwrite"}, Summary: "s", Where: cli.OnBox, Needs: cli.NeedRoot | cli.NeedInstalled, Remote: cli.RemoteInteractive, NoJSON: true,
		Progress: true}, func(ctx context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		return nil, write(ctx, e, "", choices)
	}))
	if code, out, _ := w.run("pickwrite"); code != 0 || out != "Nothing changed.\n" {
		t.Errorf("no change: %d %q", code, out)
	}
	choices = []picker.Choice{{Role: "small", Clear: true}, {Role: "lead", Clear: true}}
	code, out, errOut := w.run("pickwrite")
	want := "✓ small cleared · session titles use the default model\n✗ The configuration was not applied\n" +
		"✓ lead cleared · its agents use the default model\n✗ The configuration was not applied\n"
	if code != 0 || out != want {
		t.Errorf("exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
}

// The view's header names the box as the client does (--client-box: abox -b box-1 model); run on the box itself, by
// its host name. The command declares it shows the box, so a client sends the name.
func TestTheViewsBoxIsTheClientsName(t *testing.T) {
	if got := boxName(&cli.Env{ClientBox: "box-1"}); got != "box-1" {
		t.Errorf("from a client: %q", got)
	}
	if host, err := os.Hostname(); err != nil || boxName(&cli.Env{}) != host {
		t.Errorf("on the box: %q, host %q %v", boxName(&cli.Env{}), host, err)
	}
	if !modelPick().ShowsBox {
		t.Error("abox model does not ask for the client's name for the box")
	}
}

func TestModelTakesNoArguments(t *testing.T) {
	w := newBox(t)
	if code, _, errOut := w.run("model", "lst"); code != 2 || !strings.Contains(errOut, "model takes no arguments") {
		t.Errorf("%d %q", code, errOut)
	}
}

// abox model on a terminal is the model view on the selection runner: q leaves it, Ctrl-C cancels as every choice does;
// without a terminal it prints the catalog's first page and how to set a model (of the harness named, if one is).
func TestTheModelViewRunsOnTheSelectionRunner(t *testing.T) {
	w := modelBox(t)
	w.onTerminal("q")
	code, out, errOut := w.run("model")
	if code != 0 || out != "Nothing changed.\n" || !strings.Contains(errOut, "\x1b[") {
		t.Fatalf("q: exit %d: %q %q", code, out, errOut)
	}
	w.onTerminal("\x03")
	if code, out, errOut := w.run("model"); code != 130 || out != "" || !strings.HasSuffix(errOut, "abox: cancelled\n") {
		t.Fatalf("Ctrl-C: exit %d: %q %q", code, out, errOut)
	}
	w.h.Env.InTTY = false
	if code, out, errOut := w.run("model"); code != 0 || !strings.Contains(out, "There is no terminal for the picker. Run ") ||
		strings.Contains(errOut, "abox models") {
		t.Fatalf("no terminal: exit %d: %q %q", code, out, errOut)
	}
	// a harness named: the hint names it too
	if code, out, errOut := w.run("model", "--harness", "opencode"); code != 0 || !strings.Contains(out, "Run sudo abox model set --harness opencode default|") {
		t.Fatalf("no terminal, --harness: exit %d: %q %q", code, out, errOut)
	}
}
