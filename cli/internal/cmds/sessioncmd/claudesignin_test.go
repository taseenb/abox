package sessioncmd

import (
	"context"
	"strings"
	"testing"
)

// Signed in, the session's own lastCost is reported (a Console account is billed); an entry the session left as it was
// is an earlier session's cost, never reported: the subscription's note then.
func TestASignedInClaudeSessionsCost(t *testing.T) {
	folder := "<folder>"
	old := `{"lastCost":0.5,"lastDuration":1}`
	for name, tc := range map[string]struct {
		before, after, want string
		cost                any
	}{
		"console":   {project(folder, old), project(folder, `{"lastCost":2.5,"lastDuration":2}`), "This session cost $2.50.", 2.5},
		"first":     {"", project(folder, `{"lastCost":0.75}`), "This session cost $0.75.", 0.75},
		"unchanged": {project(folder, old), "", "This session's cost is covered by the subscription.", nil},
		"rewritten": {project(folder, old), project(folder, old), "This session's cost is covered by the subscription.", nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := claudeWorld(t, tc.before, tc.after)
			if err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "acme/web", Harness: ClaudeCode}); err != nil {
				t.Fatal(err)
			}
			if got, _, _ := strings.Cut(w.h.Out.String(), "\n"); got != tc.want {
				t.Errorf("%q, want %q", got, tc.want)
			}
			lines := w.audit(t)
			if len(lines) != 1 || lines[0].Args["cost_usd"] != tc.cost {
				t.Fatalf("the audit: %+v", lines)
			}
			if tc.cost == nil && lines[0].Args["unpriced"] != true {
				t.Errorf("the audit: %+v", lines)
			}
		})
	}
}
