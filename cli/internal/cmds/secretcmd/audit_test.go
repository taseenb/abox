package secretcmd

import (
	"reflect"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ops"
)

// names and classes only, never a value
func TestTheValueVerbsWriteTheAuditTrail(t *testing.T) {
	w := newWorldWith(t, map[string]string{"SUDO_USER": "tester"}, nil)
	w.h.Env.AuditWrite = ops.AuditWrite
	steps := []struct {
		stdin string
		args  []string
		code  int
	}{
		{stripeValue + "\n", []string{"secret", "set", "acme/web", "STRIPE_SECRET_KEY"}, 0},
		{"acct_1", []string{"secret", "set", "acme/web", "STRIPE_ACCOUNT", "--plain"}, 0},
		{"A_TOKEN=" + otherValue + "\nAPP_MODE=dev\n", []string{"secret", "put", "acme/web", "A_TOKEN=secret:api.example.com", "APP_MODE=plain"}, 0},
		{"", []string{"secret", "remove", "acme/web", "STRIPE_SECRET_KEY"}, 0},
		{"", []string{"secret", "remove", "acme/web", "NOPE"}, 1},
		{"", []string{"secret", "remove", "acme/web", "--all"}, 0},
	}
	for _, s := range steps {
		if code, _, errOut := w.run(s.stdin, s.args...); code != s.code {
			t.Fatalf("%v: exit %d, want %d: %s", s.args, code, s.code, errOut)
		}
	}
	p, err := box.PathsFromEnv(w.h.Env.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	type line struct {
		op, outcome string
		args        map[string]any
	}
	var got []line
	for _, l := range clitest.AuditLines(t, ops.AuditPath(p)) {
		if l.Via != ops.ViaCLI || l.Actor.User != "tester" {
			t.Errorf("line %+v: via or actor", l)
		}
		got = append(got, line{l.Op, l.Outcome, l.Args})
	}
	want := []line{
		{"secret.put", "ok", map[string]any{"repo": "acme/web", "values": "STRIPE_SECRET_KEY=secret"}},
		{"secret.put", "ok", map[string]any{"repo": "acme/web", "values": "STRIPE_ACCOUNT=plain"}},
		{"secret.put", "ok", map[string]any{"repo": "acme/web", "values": "A_TOKEN=secret,APP_MODE=plain"}},
		{"secret.remove", "ok", map[string]any{"repo": "acme/web", "name": "STRIPE_SECRET_KEY"}},
		{"secret.remove", "refused", map[string]any{"repo": "acme/web", "name": "NOPE"}},
		{"secret.remove", "ok", map[string]any{"repo": "acme/web", "all": true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the trail:\n got %+v\nwant %+v", got, want)
	}
	w.nowhere(stripeValue)
	w.nowhere(otherValue)
}
