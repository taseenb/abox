package sessioncmd

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ops"
)

// One working copy: a member named opens its project's folder, and the harness starts in the member's.
func TestAMembersSessionStartsInItsFolder(t *testing.T) {
	for _, harness := range []string{OpenCode, ClaudeCode} {
		t.Run(harness, func(t *testing.T) {
			w := newBoxWorld(t)
			w.f.Active = harness
			w.start = "web"
			w.stats(t, 500, `{}`)
			w.h.Runner.On("systemd-run").Exits(0)
			if err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "shop", Harness: harness}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(w.verbs, []string{harness}) {
				t.Errorf("the verb the prepare's words name: %q", w.verbs)
			}
			start := w.f.Dev.Work() + "/shop/web"
			args := w.tuiArgs(t)
			if !strings.Contains(args, "--working-directory="+start+" ") {
				t.Errorf("the TUI does not start in the member's folder: %s", args)
			}
			if harness == OpenCode && !strings.HasSuffix(args, " "+start) {
				t.Errorf("OpenCode's folder is not the member's: %s", args)
			}
		})
	}
}

// What moved is printed; the work left where it was is warned of, one sentence each.
func TestThePreparesMovesArePrinted(t *testing.T) {
	w := newBoxWorld(t)
	sayPrepared(w.h.Env, &ops.SessionPrepared{
		Moved: []string{"moved ~/work/acme__web to ~/work/project.shop/web"},
		Notes: []string{"Your work in acme/api is still in ~/work/acme__api, because a session is open there. " +
			"Close it, then run abox opencode shop again.", "Your earlier work in acme/web is in ~/work/project.old/web."}})
	if got := w.h.Out.String(); got != "moved ~/work/acme__web to ~/work/project.shop/web\n" {
		t.Errorf("the moves: %q", got)
	}
	want := "abox: warning: Your work in acme/api is still in ~/work/acme__api, because a session is open there. " +
		"Close it, then run abox opencode shop again.\nabox: warning: Your earlier work in acme/web is in ~/work/project.old/web.\n"
	if got := w.h.Err.String(); got != want {
		t.Errorf("the notes: %q", got)
	}
}
