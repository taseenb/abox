//go:build aboxtesthooks

package askcmd_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/cmds/creds"
	"github.com/taseenb/abox/cli/internal/cmds/extcmd"
	"github.com/taseenb/abox/cli/internal/cmds/harnesscmd"
	"github.com/taseenb/abox/cli/internal/cmds/repos"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
)

// A chosen configuration change is applied after its plan and a yes, as one step, through its operation (the
// operations' config sync faked); the audit says via "ask" for the plan and the apply.
func TestAskAppliesAChosenChangeAfterAYes(t *testing.T) {
	synced := 0
	t.Cleanup(opverb.SetApplyStep(func(context.Context, *apply.Box, string) error { synced++; return nil }))
	w := proposeWorld(t)
	w.term("1", "yes")
	code, out, errOut := w.run("ask", "q")
	if code != 0 || !strings.HasSuffix(out, "✓ Applied · nothing to restart (0.0 s)\n") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if !strings.Contains(w.adminFile(), `"harness": "claude-code"`) || synced != 1 {
		t.Errorf("not applied (%d syncs): %s", synced, w.adminFile())
	}
	if got := w.audited(); !slices.Equal(got, []string{"harness.default/ask/plan", "harness.default/ask/apply"}) {
		t.Errorf("audited %q", got)
	}
}

// Each proposal verb is a registered verb, and each flag a proposal may carry is that verb's own.
func TestEachProposalVerbsFlagsAreTheVerbs(t *testing.T) {
	reg := cli.NewRegistry()
	extcmd.Register(reg, nil)
	creds.Register(reg)
	harnesscmd.Register(reg)
	repos.Register(reg, nil)
	verbs := map[string]map[string]bool{}
	for _, c := range reg.Describe(true) {
		flags := map[string]bool{}
		for _, f := range c.Flags {
			flags[f.Name] = true
		}
		verbs[c.Command] = flags
	}
	for verb, names := range ops.ProposalFlags() {
		flags, ok := verbs[verb]
		if !ok {
			t.Errorf("no verb %q", verb)
			continue
		}
		for _, name := range names {
			if !flags[name] {
				t.Errorf("%s has no --%s", verb, name)
			}
		}
	}
	if len(ops.ProposalFlags()) != 4 {
		t.Errorf("%v", ops.ProposalFlags())
	}
}
