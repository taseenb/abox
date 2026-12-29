package sessioncmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/session"
)

// A harness's own exit status 75 goes on as 1: 75 is the prepare's refusal alone, which a client answers by sending the
// identity and opening the session again, so a harness's 75 would reopen it after the person left it.
func TestAHarnessExitingWith75GoesOnAs1(t *testing.T) {
	w := newBoxWorld(t)
	w.stats(t, 200, `{"data":{"cost":0.1,"sessions":1}}`)
	if err := os.MkdirAll(w.f.Dev.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	w.h.Runner.On("systemd-run").Exits(NoIdentityCode)
	err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "acme/web", Harness: OpenCode})
	var exit *flow.ExitError
	if !errors.As(err, &exit) || exit.Code != 1 {
		t.Fatalf("the exit code: %v", err)
	}
	if harnessExit(3) != 3 || harnessExit(0) != 0 {
		t.Fatal("another status changed")
	}
}

// The box's refusal of a first clone for want of the person's git identity (exit 75): its words on the box's own
// terminal; none for a client's session, whose client sends the identity and opens again, or words it.
func TestTheBoxSaysTheIdentityRefusalOnlyOnItsOwnTerminal(t *testing.T) {
	w := newBoxWorld(t)
	const detail = "acme/web is not cloned yet, and its first open needs your git name and email. Run abox from your own computer, where git config holds them"
	var exit *flow.ExitError
	if err := noIdentity(w.h.Env, detail); !errors.As(err, &exit) || exit.Code != NoIdentityCode || err.Error() != detail {
		t.Errorf("on the box: %v", err)
	}
	w.h.Env.ClientBox = "lab"
	if err := noIdentity(w.h.Env, detail); !errors.As(err, &exit) || exit.Code != NoIdentityCode || err.Error() != "" {
		t.Errorf("from a client: %q", err)
	}
}

// The continue line names the verb, the unit and -c; from a client, its own command for the box.
func TestTheContinueLine(t *testing.T) {
	w := newBoxWorld(t)
	if got := ContinueLine(w.h.Env, "opencode", "acme/web"); got != "Continue with abox opencode acme/web -c" {
		t.Errorf("on the box: %q", got)
	}
	w.h.Env.ClientBox = "lab"
	if got := ContinueLine(w.h.Env, "opencode", "shop"); got != "Continue with abox -b lab opencode shop -c" {
		t.Errorf("from a client: %q", got)
	}
}

// The waits are said on the person's terminal (relayed to a client's): the clone's words come from the op, the server's
// start from the opener.
func TestTheWaitsAreSaid(t *testing.T) {
	w := newBoxWorld(t)
	var term bytes.Buffer
	w.h.Env.ClientTerm, w.h.Env.TermErr = true, &term
	waitLine(w.h.Env)("Cloning acme/web through the gateway (first open)…")()
	if !strings.Contains(term.String(), "Cloning acme/web through the gateway (first open)…") {
		t.Errorf("the clone's wait: %q", term.String())
	}
	w.stats(t, 200, `{"data":{"cost":0.1,"sessions":1}}`)
	if err := os.MkdirAll(w.f.Dev.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	w.h.Runner.On("systemd-run").Exits(0)
	inner := ensureServer
	ensureServer = func(ctx context.Context, d session.Deps, s session.ServerSpec) (session.Server, error) {
		if d.Starting == nil {
			t.Fatal("the server's start says nothing")
		}
		d.Starting()()
		return inner(ctx, d, s)
	}
	if err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "acme/web", Harness: OpenCode}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(term.String(), StartingServer(OpenCode)) {
		t.Errorf("the server's wait: %q", term.String())
	}
}

// No deployed configuration is said as such, before anything else is read (ConfigAt's ok).
func TestASessionWithNoDeployedConfiguration(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Env.IsRoot = func() bool { return true }
	p, err := box.PathsFromEnv(h.Env.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(p.ConfigDeployed)
	if _, err := boxFacts(context.Background(), h.Env); err == nil ||
		err.Error() != "the box has no deployed configuration. Run sudo abox config sync to deploy it" {
		t.Fatalf("no configuration: %v", err)
	}
	if err := os.WriteFile(p.ConfigDeployed, []byte(`{"schema_version": 4, "repos": [{"slug": "acme/web", "base": "main"}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// past the configuration (this test box has no admin account, which is said next)
	if _, err := boxFacts(context.Background(), h.Env); err != nil && strings.Contains(err.Error(), "deployed configuration") {
		t.Fatalf("a configuration: %v", err)
	}
}
