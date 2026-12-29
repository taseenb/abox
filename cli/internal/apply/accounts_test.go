package apply

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func agentWorld(t *testing.T, snapName string, creds ...string) (*world, *systest.FakeRunner) {
	t.Helper()
	w := newWorld(t, section(golden(t, snapName), "config.json"), creds...)
	agents := w.b.Agents().Home
	for _, d := range []string{filepath.Join(agents, ".config", "systemd", "user"), filepath.Join(w.b.P.Home, "workspace"),
		filepath.Join(agents, "workspace")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := &systest.FakeRunner{}
	f.On("env")
	f.RealRender()
	w.b.S.Runner = f
	return w, f
}

// checksPass: OpenCode's config check (the runner's configcheck.ts) passes.
func checksPass(f *systest.FakeRunner) {
	f.OnCmd(func(c sys.Cmd) bool { return strings.HasSuffix(c.Name, "/tsx") }).Prints("valid\n")
}

func asCalls(f *systest.FakeRunner) []string {
	var out []string
	for _, c := range f.Calls() {
		if strings.HasPrefix(c, "env ") {
			out = append(out, c)
		}
	}
	return out
}

func userCalls(f *systest.FakeRunner) []string {
	var out []string
	for _, c := range f.Calls() {
		if i := strings.Index(c, " systemctl --user "); strings.HasPrefix(c, "env ") && i >= 0 {
			out = append(out, c[i+1:])
		}
	}
	return out
}

// asService and AsAgents run account code in a session of their own, with no controlling terminal shared with root.
func TestAsAnAccountRunsInASessionOfItsOwn(t *testing.T) {
	for _, sandbox := range []bool{false, true} {
		root := t.TempDir()
		getenv := func(k string) string {
			switch {
			case k == "ABOX_ROOT":
				return root
			case k == "ABOX_TEST" && sandbox:
				return "1"
			}
			return ""
		}
		p, err := box.PathsFromEnv(getenv, nil)
		if err != nil {
			t.Fatal(err)
		}
		p.UID = "1001"
		f := &systest.FakeRunner{}
		f.On("runuser")
		f.On("env")
		f.On("getent").Responds(func(sys.Cmd) sys.Result {
			return sys.Result{Stdout: []byte("abox-agent:x:1002:1002:abox-agent-account:" + root + "/home/abox-agent:/usr/sbin/nologin\n")}
		})
		b := New(context.Background(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: f, Getenv: getenv, Out: io.Discard, Err: io.Discard, Now: time.Now}, p, false)
		for _, run := range []struct {
			name string
			as   func(io.Writer, io.Writer, ...string) (sys.Result, error)
			user string
		}{{"service", b.asService, "abox"}, {"agents", b.AsAgents, "abox-agent"}} {
			before := len(f.Recorded())
			if _, err := run.as(io.Discard, io.Discard, "true"); err != nil {
				t.Fatal(err)
			}
			calls := f.Recorded()[before:]
			var ran []sys.Cmd
			for _, c := range calls {
				if c.Cmd.Name != "getent" {
					ran = append(ran, c.Cmd)
				}
			}
			if len(ran) != 1 || !ran[0].NewSession || ran[0].NewProcessGroup {
				t.Errorf("%s, sandbox %v: %+v", run.name, sandbox, ran)
				continue
			}
			if args := strings.Join(ran[0].Args, " "); !strings.Contains(args, "USER="+run.user+" ") ||
				(!sandbox && !strings.HasPrefix(args, "-u "+run.user+" -- env ")) {
				t.Errorf("%s, sandbox %v: %s", run.name, sandbox, args)
			}
			// root's environment, where a token may be, is not the account's
			if !sandbox && !ran[0].EmptyEnv {
				t.Errorf("%s inherits root's environment", run.name)
			}
		}
	}
}
