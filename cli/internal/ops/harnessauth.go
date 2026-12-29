package ops

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/mask"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// A harness's own sign-in: the manifest's auth argvs (provides["agent-harness@1"].auth) run as the agents (runuser), in
// a session of their own (setsid: no controlling terminal of the admin's, so no TIOCSTI injection) and a clean
// environment (env -i: the agents' home, a fixed PATH, the service's declared plain variables). `abox harness
// login|logout` and `abox WORD status` run them on the admin's terminal (Run); harness.signin runs the status with no
// terminal and keeps its answer (Signin). Two rules are code, not knobs: a status's output is always masked, and a
// login is refused while the harness's subscription provider key is sealed.

// HarnessAuth: what running an auth argv needs.
type HarnessAuth struct {
	Runner sys.Runner
	Stat   func(string) (fs.FileInfo, error)
	Agents box.AgentAccount
	Tree   string
	Getenv func(string) string
	// Sealed: a credential is sealed (the subscription provider's key refuses login)
	Sealed func(string) bool
}

// Bin: an auth argv's binary: REL in the extension's folder, or /opt/abox/ID/REL (test override available).
func (a HarnessAuth) Bin(m *ext.Manifest, first string) string {
	if a.Getenv != nil && testhooks.Test(a.Getenv) {
		if bin := a.Getenv("ABOX_TEST_HARNESS_AUTH_BIN"); bin != "" {
			return bin
		}
	}
	if rel, ok := strings.CutPrefix(first, ext.AuthPackageDir(m.ID)); ok {
		return filepath.Join(a.Tree, m.ID, filepath.FromSlash(rel))
	}
	return filepath.Join(a.Tree, "extensions", m.ID, filepath.FromSlash(first))
}

// Argv: setsid, runuser as the agents, env -i with the agents' home, a fixed PATH and the harness service's declared
// plain variables (sorted; placeholder values left out), then the manifest's argv.
func (a HarnessAuth) Argv(m *ext.Manifest, verb string) (string, []string) {
	p := m.HarnessProfile()
	argv := p.Auth.Verb(verb)
	args := []string{"--wait", "runuser", "-u", a.Agents.User, "--", "env", "-i", "HOME=" + a.Agents.Home, "USER=" + a.Agents.User,
		"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	env := m.Services[p.Service].Env
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if v := env[k]; !strings.Contains(v, "{{") {
			args = append(args, k+"="+v)
		}
	}
	args = append(args, a.Bin(m, argv[0]))
	return "setsid", append(args, argv[1:]...)
}

// sealedKey: the harness's subscription provider's credential when it is sealed ("" none or not sealed).
func (a HarnessAuth) sealedKey(p *ext.Provide) string {
	if p.Subscription == nil {
		return ""
	}
	key := (box.Keys{}).CredName(p.Subscription.Provider)
	if a.Sealed == nil || !a.Sealed(key) {
		return ""
	}
	return key
}

// installed: the auth argv's binary is on the box, else why not.
func (a HarnessAuth) installed(m *ext.Manifest, verb string) error {
	bin := a.Bin(m, m.HarnessProfile().Auth.Verb(verb)[0])
	if a.Stat != nil {
		if _, err := a.Stat(bin); err != nil {
			return fmt.Errorf("%s is not installed on this box (no %s). Run sudo abox ext add %s to add it", m.Name, bin, m.ID)
		}
	}
	return nil
}

// Run runs verb's auth argv on the given terminal (status masked; login refused while the subscription key is sealed).
func (a HarnessAuth) Run(ctx context.Context, m *ext.Manifest, verb string, in io.Reader, out, errw io.Writer) error {
	p := m.HarnessProfile()
	if p == nil || p.Auth == nil {
		if verb == "status" {
			// status is a question: the answer is no error
			fmt.Fprintf(out, "%s has no sign-in of its own. It uses provider keys instead. sudo abox provider login ID adds one.\n", m.Name)
			return nil
		}
		return fmt.Errorf("%s has no sign-in of its own. It uses provider keys instead. Run sudo abox provider login ID to add one", m.Name)
	}
	key := a.sealedKey(p)
	if verb == "login" && key != "" {
		return fmt.Errorf("a %s API key is sealed (%s), and it would win over a sign-in. Remove the key first, then sign in. Run sudo abox provider logout %s",
			p.Subscription.Provider, key, p.Subscription.Provider)
	}
	if err := a.installed(m, verb); err != nil {
		return err
	}
	name, args := a.Argv(m, verb)
	c := sys.Cmd{Name: name, Args: args, Stdin: in, Stdout: out, Stderr: errw}
	var masked *maskWriter
	if verb == "status" {
		masked = &maskWriter{w: out}
		c.Stdout, c.Stderr = masked, masked
	}
	res, err := a.Runner.Run(ctx, c)
	if masked != nil {
		masked.flush()
	}
	if err != nil {
		return fmt.Errorf("could not run %s's %s: %w", m.Name, verb, err)
	}
	if !res.OK() {
		return fmt.Errorf("%s's %s exited %d", m.Name, verb, res.ExitCode)
	}
	if key != "" && verb == "status" {
		fmt.Fprintf(out, "%s runs on the sealed API key (%s), so a sign-in is not used\n", m.Name, key)
	}
	return nil
}

// SigninOutputMax: the most of a status's answer harness.signin keeps, in bytes.
const SigninOutputMax = 4096

// signinTimeout bounds a status run with no terminal (it asks nothing).
const signinTimeout = 30 * time.Second

// HarnessSignin: harness.signin's answer. Signin false: the harness has no sign-in of its own (it uses provider keys),
// and nothing ran. Output is what its status printed (its output, then its errors), masked, at most SigninOutputMax
// bytes (Truncated when cut); Exit its exit code. Sealed names the subscription provider's sealed key, which wins over
// a sign-in.
type HarnessSignin struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Signin    bool   `json:"signin"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated,omitempty"`
	Exit      int    `json:"exit"`
	Sealed    string `json:"sealed,omitempty"`
}

// Signin runs m's status with no terminal (stdin empty) and keeps its answer, masked and capped.
func (a HarnessAuth) Signin(ctx context.Context, m *ext.Manifest) (*HarnessSignin, error) {
	res := &HarnessSignin{ID: m.ID, Name: m.Name}
	p := m.HarnessProfile()
	if p == nil || p.Auth == nil {
		return res, nil
	}
	res.Signin, res.Sealed = true, a.sealedKey(p)
	if err := a.installed(m, "status"); err != nil {
		return nil, Refused("%v", err)
	}
	name, args := a.Argv(m, "status")
	r, err := a.Runner.Run(ctx, sys.Cmd{Name: name, Args: args, Stdin: strings.NewReader(""), Timeout: signinTimeout})
	if err != nil {
		return nil, fmt.Errorf("could not run %s's status: %w", m.Name, err)
	}
	res.Output, res.Truncated = capText(mask.Tokens(string(r.Stdout)+string(r.Stderr)), SigninOutputMax)
	res.Exit = r.ExitCode
	return res, nil
}

// capText: s cut to at most n bytes on a rune's start, and whether it was cut.
func capText(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}

type maskWriter struct {
	w   io.Writer
	buf []byte
}

func (m *maskWriter) Write(p []byte) (int, error) {
	m.buf = append(m.buf, p...)
	return len(p), nil
}

func (m *maskWriter) flush() { _, _ = io.WriteString(m.w, mask.Tokens(string(m.buf))) }
