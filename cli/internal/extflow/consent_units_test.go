package extflow

import (
	"bytes"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// The closing line says root code only of an extension with something that runs as root, or that can become it.
func TestTheClosingNamesRootOnlyWhenSomethingRunsAsRoot(t *testing.T) {
	const root, plain = "\nThis is root code from outside abox. ", "\nThis is code from outside abox. "
	for name, c := range map[string]struct {
		as    AsRoot
		level string
		want  string
	}{
		"nothing":            {AsRoot{}, ext.RiskLow, plain},
		"its own account":    {AsRoot{Units: []ConsentUnit{{Name: "a.service", User: "dynamic"}}, Data: []string{"/var/lib/a"}}, ext.RiskLow, plain},
		"the harness":        {AsRoot{Units: []ConsentUnit{{Name: "a.service", User: ext.AsAgents}}}, ext.RiskLow, plain},
		"a root service":     {AsRoot{Units: []ConsentUnit{{Name: "a.service", User: "dynamic"}, {Name: "b.service"}}}, ext.RiskElevated, root},
		"root by its risk":   {AsRoot{Units: []ConsentUnit{{Name: "a.service", User: "dynamic"}}}, ext.RiskRoot, root},
		"a hook":             {AsRoot{Hooks: []string{ext.HookBackup}}, ext.RiskElevated, root},
		"a package's script": {AsRoot{Packages: []string{"x"}}, ext.RiskElevated, root},
	} {
		var out bytes.Buffer
		DrawConsent(&out, &Consent{ID: "x", AsRoot: &c.as, Risk: &ext.Risk{Level: c.level}})
		if !strings.Contains(out.String(), c.want+"abox limits where it writes") {
			t.Errorf("%s: want %q in:\n%s", name, c.want, out.String())
		}
	}
}
