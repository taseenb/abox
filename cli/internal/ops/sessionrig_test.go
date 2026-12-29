package ops

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The box's rig runs as the person through runuser, whose exit status the runner reports without an error: a git that
// fails is a failure (the clone's last line named), never a folder made. The clone reads the gateway's secret from the
// person's store (credential.helper=store on its command line: the clone's own config sets it only after).
func TestTheBoxRigFailsOnAnExitStatusAndClonesWithTheStore(t *testing.T) {
	d, root := world(t)
	home := filepath.Join(root, "home", "abox-dev")
	writeFile(t, d.P.Instance, `{"schema":"abox/instance@1","schema_version":3,"admin":{"name":"tester","home":"/home/tester"},`+
		`"dev_account":{"name":"abox-dev","uid":1003,"group":"abox-dev","home":"`+home+`","marker":"m"}}`+"\n")
	writeFile(t, d.P.ConfigDeployed, `{"schema_version": 4, "repos": [{"slug": "acme/web", "base": "main"}]}`+"\n")
	run := d.S.Runner.(*systest.FakeRunner)
	var clone []string
	attached := 0
	run.On("runuser").Responds(func(c sys.Cmd) sys.Result {
		if !c.NewSession {
			attached++ // a git hook of the person's would get the caller's terminal
		}
		if slices.Contains(c.Args, "--get") && c.Stdout != nil {
			_, _ = c.Stdout.Write([]byte("Ada\n")) // the person's global identity
			return sys.Result{}
		}
		if !slices.Contains(c.Args, "clone") {
			return sys.Result{} // the folder's state: nothing there yet
		}
		clone = c.Args
		if c.Stderr != nil {
			_, _ = c.Stderr.Write([]byte("Cloning into 'acme__web'...\nfatal: could not read Username for 'http://127.0.0.1:49383': terminal prompts disabled\n"))
		}
		return sys.Result{ExitCode: 128}
	})
	prev := sessionRigOf
	t.Cleanup(func() { sessionRigOf = prev })
	sessionRigOf = boxSessionRig
	_, err := PrepareSession(context.Background(), d, SessionPrepareArgs{Unit: "acme/web"})
	if err == nil || !strings.Contains(err.Error(), "cannot clone acme/web through the gateway: fatal: could not read Username") {
		t.Fatalf("a failed clone: %v", err)
	}
	if attached > 0 {
		t.Errorf("%d of the person's commands ran without a session of their own", attached)
	}
	if i := slices.Index(clone, "clone"); i < 2 || clone[i-2] != "-c" || clone[i-1] != "credential.helper=store" {
		t.Fatalf("the clone's argv: %q", clone)
	}
	if _, statErr := os.Stat(filepath.Join(home, "work", "acme__web")); !os.IsNotExist(statErr) {
		t.Fatalf("a folder was made: %v", statErr)
	}
}

// A clone the gateway refuses names the gateway's reason and its fix (its remote: lines, each once), not git's
// "returned error: 502" alone; with no remote: line, git's last line.
func TestAFailedCloneNamesTheGatewaysReason(t *testing.T) {
	t.Parallel()
	const why = "GitHub refused the box's credential. From your computer, run abox doctor to see why."
	for _, c := range []struct{ stderr, want string }{
		{"Cloning into 'acme__web'...\nremote: abox: " + why + "\nremote: abox: " + why + "     \n" +
			"fatal: unable to access 'http://127.0.0.1:49383/acme/web.git/': The requested URL returned error: 502\n",
			"cannot clone acme/web through the gateway. " + why},
		{"Cloning into 'acme__web'...\nfatal: unable to access 'http://127.0.0.1:49383/acme/web.git/': The requested URL returned error: 502\n",
			"cannot clone acme/web through the gateway: fatal: unable to access 'http://127.0.0.1:49383/acme/web.git/': The requested URL returned error: 502"},
	} {
		stderr := c.stderr
		r := sessionRig{Work: t.TempDir(), Run: func(_ context.Context, _ string, _ []byte, args ...string) (string, string, error) {
			if slices.Contains(args, "--get") {
				return "Ada\n", "", nil // the person's global identity
			}
			if !slices.Contains(args, "clone") {
				return "", "", nil // the folder's state: nothing there yet
			}
			return "", stderr, errors.New("exit status 128")
		}, Remote: func(slug string) string { return "http://127.0.0.1:49383/" + slug + ".git" }}
		_, err := r.cloneOnce(context.Background(), filepath.Join(r.Work, "acme__web"), "acme/web")
		if err == nil || err.Error() != c.want {
			t.Errorf("the clone's error:\n got %v\nwant %s", err, c.want)
		}
	}
}

// End to end with git itself: a gateway answering a clone's info/refs with 502 and its line (text/plain, as the
// gateway's refusals are written) gives the first open's error that line, which the client shows.
func TestAFirstOpenShowsTheGatewaysRefusal(t *testing.T) {
	w := newSessionWorld(t)
	const why = "GitHub refused the box's credential. From your computer, run abox doctor to see why."
	gw := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		http.Error(rw, "abox: "+why, http.StatusBadGateway)
	}))
	t.Cleanup(gw.Close)
	viaFiles := sessionRigOf
	sessionRigOf = func(ctx context.Context, d Deps) (sessionRig, error) {
		r, err := viaFiles(ctx, d)
		r.Remote = func(slug string) string { return gw.URL + "/" + slug + ".git" }
		return r, err
	}
	_, err := sessionPrepare(context.Background(), w.d, SessionPrepareArgs{Unit: "acme/api"})
	if KindOf(err) != KindFailed || err.Error() != "cannot clone acme/api through the gateway. "+why {
		t.Fatalf("the first open's error: %v", err)
	}
}
