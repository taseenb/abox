package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (e *Extensions) hook(m *ext.Manifest, role string, options map[string]any, args ...string) error {
	rel := m.HookPath(role)
	c, err := e.sandboxed(m, role, e.hookEnv(m, role, options), args)
	if err != nil {
		return fmt.Errorf("hook %s: %w", rel, err)
	}
	c.Stdout, c.Stderr = e.S.Out, e.S.Err
	start := time.Now()
	res, err := e.S.Runner.Run(e.Ctx, c)
	if err != nil {
		return e.stopped(fmt.Errorf("hook %s: %w", rel, err))
	}
	if !res.OK() {
		if c.Timeout > 0 && time.Since(start) >= c.Timeout {
			return fmt.Errorf("hook %s took longer than %s and was stopped", rel, c.Timeout)
		}
		return e.stopped(fmt.Errorf("hook %s failed (exit %d)", rel, res.ExitCode))
	}
	return nil
}

const sandboxPath = "PATH=/usr/sbin:/usr/bin:/sbin:/bin"

func (e *Extensions) sandboxed(m *ext.Manifest, role string, env ext.HookEnv, args []string) (sys.Cmd, error) {
	s, err := e.sandbox(m)
	if err != nil {
		return sys.Cmd{}, err
	}
	exec := m.HookCommand(e.P.Tree, role)
	if role == ext.HookBackup || role == ext.HookRestore {
		if err := e.homeData(m, role, &s); err != nil {
			return sys.Cmd{}, err
		}
	}
	switch dump := role == ext.HookBackup || role == ext.HookRestore; {
	case dump && len(args) == 1:
		s.Dump = args[0]
		exec = append(exec, ext.SandboxDump)
	case len(args) > 0:
		return sys.Cmd{}, fmt.Errorf("a sandboxed %s hook takes no argument", role)
	}
	e.hooks++
	c := sandboxRun(fmt.Sprintf("abox-hook-%s_%s-%d-%d", m.ID, role, os.Getpid(), e.hooks), m, s, env, exec)
	c.Timeout = time.Duration(ext.SandboxRuntimeMax)*time.Second + CheckGrace
	return c, nil
}

// hookEnv: what root-run extension code (a hook or command check) gets besides PATH.
func (e *Extensions) hookEnv(m *ext.Manifest, role string, options map[string]any) ext.HookEnv {
	opts, _ := json.Marshal(options)
	agents := e.agentsAccount()
	return ext.HookEnv{ID: m.ID, Dir: m.Dir, Options: string(opts), Role: role, AgentsUser: agents.User,
		AgentsUID: agents.UID, Home: agents.Home, Arch: e.arch(), Images: ext.ImagesEnv(m), Models: e.modelsEnv(m, options),
		Provides: ext.ProvidesEnv(m, e.P.Root), Compose: m.ComposeProject(),
		ComposeFile: m.ComposePath(), Harness: m.HasAgentsProvider(), SealedKeys: e.sealedHarnessKeys(m)}
}

// sealedHarnessKeys: the names of harness m's provider keys that are sealed (a check tells an API key from a sign-in).
func (e *Extensions) sealedHarnessKeys(m *ext.Manifest) []string {
	if !m.HasAgentsProvider() || e.B == nil {
		return nil
	}
	var out []string
	for _, pair := range box.CredentialPairs(e.B.ProviderConfigOf(m.ID), e.B.Keys(), e.P.Credstore) {
		if e.sealed(pair.Name) {
			out = append(out, pair.Name)
		}
	}
	return out
}

// sandboxRun: the systemd-run command for root-run extension code: a transient unit with the extension's sandbox and the
// hooks' environment. systemd expands $ in command words ($$ is one $), so each word is escaped to arrive as is.
func sandboxRun(unit string, m *ext.Manifest, s ext.Sandbox, env ext.HookEnv, exec []string) sys.Cmd {
	words := slices.Clone(exec)
	for i := 1; i < len(words); i++ {
		words[i] = strings.ReplaceAll(words[i], "$", "$$")
	}
	return sys.Cmd{Name: "systemd-run", Args: sys.TransientArgs(sys.Transient{Unit: unit, Properties: ext.SandboxProfile(m, s),
		Setenv: append([]string{sandboxPath}, env.List()...), Exec: words})}
}

// CheckRole is what ABOX_HOOK says to a command check.
const CheckRole = "check"

// CheckGrace is how much longer than a hook's or check's own RuntimeMaxSec= its systemd-run is waited for.
const CheckGrace = 5 * time.Second

// CommandCheck is the systemd-run command of installed extension m's n-th command check, as `sudo abox doctor` runs it:
// like m's hooks (sandbox, network, Docker access, environment with ABOX_HOOK=check), words filled as a service's, but
// data folders bound read-only, the files it reads copied in (checkReads) and RuntimeMaxSec= the check's timeout
// (Timeout is CheckGrace longer). It changes nothing on the box; done removes the copies once it ran. Its unit is
// abox-check-ID_N-PID.
func (e *Extensions) CommandCheck(m *ext.Manifest, n int, options map[string]any) (c sys.Cmd, done func(), err error) {
	in := ext.RenderInput{Values: e.values(options), Tree: e.P.Tree, Root: e.P.Root}
	argv, err := m.CheckArgv(n, in)
	if err != nil {
		return sys.Cmd{}, nil, err
	}
	manifest, err := e.instance()
	if err != nil {
		return sys.Cmd{}, nil, err
	}
	host, err := e.host(manifest)
	if err != nil {
		return sys.Cmd{}, nil, err
	}
	s := ext.SandboxOf(e.P, m, host)
	s.Check, s.RuntimeMax = true, m.Checks[n].CommandTimeout()
	done = func() {}
	if reads := m.Checks[n].Reads; len(reads) > 0 {
		if s.Reads, done, err = e.checkReads(reads); err != nil {
			return sys.Cmd{}, nil, err
		}
	}
	c = sandboxRun(fmt.Sprintf("abox-check-%s_%d-%d", m.ID, n, os.Getpid()), m, s, e.hookEnv(m, CheckRole, options), argv)
	c.Timeout = time.Duration(s.RuntimeMax)*time.Second + CheckGrace
	return c, done, nil
}

// checkReads copies each file of the agents' home a check reads (~/REL), as root through the home: a regular file of
// ext.ProbeReadMax bytes at most, its last name never a link, into a fresh root-only folder, each bound read-only at its
// own path (COPY:PATH). The check reads what was there, never a file the agents swap in after; a missing one is not
// bound (missing there too); a link, a folder or a larger file is the error.
func (e *Extensions) checkReads(reads []string) ([]string, func(), error) {
	home := e.agentsAccount().Home
	if home == "" {
		return nil, nil, fmt.Errorf("the check reads the agents' home, and the agents have none")
	}
	h, err := sys.OpenHome(home, -1, -1)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, func() {}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = h.Close() }()
	if err := e.S.FS.EnsureDir(e.P.StateDir, 0o755); err != nil {
		return nil, nil, err
	}
	e.removeStaleReads()
	dir, err := e.S.FS.MkdirTemp(e.P.StateDir, checkReadsPrefix)
	if err != nil {
		return nil, nil, err
	}
	done := func() { _ = e.S.FS.RemoveAll(dir) }
	var binds []string
	for i, r := range reads {
		at := filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(r, "~/")))
		if strings.ContainsFunc(at, func(c rune) bool { return c == ':' || unicode.IsSpace(c) }) {
			// systemd splits BindReadOnlyPaths= on whitespace and reads a ':' as the bind's options: never a host path
			done()
			return nil, nil, fmt.Errorf("the check reads %s: not a plain path (letters, digits, '.', '_', '-' and '/')", r)
		}
		if _, err := h.Lstat(at); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		data, err := h.ReadRegularLimit(at, ext.ProbeReadMax)
		if err != nil {
			done()
			return nil, nil, fmt.Errorf("the check reads %s: %w", r, err)
		}
		copied := filepath.Join(dir, strconv.Itoa(i))
		if err := e.S.FS.WriteFile(copied, data, 0o600); err != nil {
			done()
			return nil, nil, err
		}
		binds = append(binds, copied+":"+at)
	}
	return binds, done, nil
}

// checkReadsPrefix names checkReads' folders in the state dir.
const checkReadsPrefix = ".check-reads-"

// removeStaleReads removes the copies of a check that never removed them (a doctor killed while its check ran): each
// .check-reads-* folder older than the longest check's bound. A running check's folder is younger.
func (e *Extensions) removeStaleReads() {
	entries, err := e.S.FS.ReadDir(e.P.StateDir)
	if err != nil {
		return
	}
	bound := time.Duration(ext.ProbeTimeoutMax)*time.Second + CheckGrace
	for _, en := range entries {
		if !en.IsDir() || !strings.HasPrefix(en.Name(), checkReadsPrefix) {
			continue
		}
		dir := filepath.Join(e.P.StateDir, en.Name())
		if info, err := e.S.FS.Lstat(dir); err == nil && e.S.Now().Sub(info.ModTime()) > bound {
			_ = e.S.FS.RemoveAll(dir)
		}
	}
}

// CommandCheckOf is diag.DoctorOptions.CommandCheck on box b with catalog cat.
func CommandCheckOf(ctx context.Context, b *apply.Box, cat ext.Catalog, m *ext.Manifest, n int, options map[string]any) (sys.Cmd, func(), error) {
	e := NewExtensions(ctx, b, nil)
	e.Cat = cat
	return e.CommandCheck(m, n, options)
}

func (e *Extensions) instance() (*box.Instance, error) {
	data, err := e.S.FS.ReadFile(e.P.Instance)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", e.P.Instance, err)
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", e.P.Instance, err)
	}
	return in, nil
}

func (e *Extensions) sandbox(m *ext.Manifest) (ext.Sandbox, error) {
	in, err := e.instance()
	if err != nil {
		return ext.Sandbox{}, err
	}
	host, err := e.host(in)
	if err != nil {
		return ext.Sandbox{}, err
	}
	s := ext.SandboxOf(e.P, m, host)
	return s, e.dataDirs(m, s.DataDirs, in)
}

// sandboxOf: m's sandbox, making nothing.
func (e *Extensions) sandboxOf(m *ext.Manifest) (ext.Sandbox, error) {
	in, err := e.instance()
	if err != nil {
		return ext.Sandbox{}, err
	}
	host, err := e.host(in)
	if err != nil {
		return ext.Sandbox{}, err
	}
	return ext.SandboxOf(e.P, m, host), nil
}

// host: what the box adds to m's sandbox; a systemd version it cannot read is the error (only a read is kept).
func (e *Extensions) host(in *box.Instance) (ext.SandboxHost, error) {
	if e.B != nil {
		return e.B.SandboxHost(in)
	}
	if e.systemd == nil {
		v, err := sys.SystemdVersion(e.Ctx, e.S.Runner)
		if err != nil {
			return ext.SandboxHost{}, err
		}
		e.systemd = &v
	}
	agents := box.AgentAccountOf(e.P, e.S.Getenv, func(name string) (box.Account, bool) { return sys.LookupAccount(e.Ctx, e.S.Runner, name) })
	return apply.SandboxHostOf(e.P, *e.systemd, agents.Home, in, apply.ResolvConf(e.S.FS, e.P)), nil
}

// refreshSandboxes re-renders every installed extension's system units at every config sync: a unit's text depends on
// its manifest and the host (systemd's PrivatePIDs=, hidden homes, the tree's Node), and a hand edit is put back. Other
// extensions' add/remove/purge never change it, so those do not call it. A changed unit is written, restarted if
// running, and its new inputs recorded. An extension not yet applied is left to its converge.
func (e *Extensions) refreshSandboxes(desired ext.Desired) error {
	state, err := e.State()
	if err != nil {
		return err
	}
	var restart []string
	services := map[string]string{} // a changed socket's service
	inputs := map[string]map[string]string{}
	for _, id := range state.IDs() {
		inst, m := state[id], e.Cat[id]
		// written, and restarted only if running
		if m == nil || !inst.Settled() || len(m.ServiceUnits()) == 0 || ext.Hash(desired[id]) != inst.OptionsHash {
			continue
		}
		if digest, err := e.digest(id); err != nil || digest != inst.Digest {
			continue
		}
		in, err := e.renderInput(m, desired[id], true)
		if isModelError(err) {
			// a model that no longer resolves leaves the units as they are (the doctor says it)
			e.B.Warn("extension %s: %v. Its units were not changed", id, err)
			continue
		}
		if err != nil {
			return err
		}
		units, err := m.RenderAll(in)
		if err != nil {
			return fmt.Errorf("extension %s: %w", id, err)
		}
		changed, err := e.writeUnitFiles(units)
		if err != nil {
			return err
		}
		restart = append(restart, changed...)
		for _, u := range changed {
			if service, ok := m.SocketService(u); ok {
				services[u] = service
			}
		}
		if len(changed) > 0 && len(inst.Inputs) > 0 {
			now, err := e.startedInputs(id, m, units)
			if err != nil {
				return fmt.Errorf("extension %s: %w", id, err)
			}
			inputs[id] = now
		}
	}
	if len(restart) == 0 {
		return nil
	}
	if err := sys.Systemctl(e.Ctx, e.S.Runner, "daemon-reload"); err != nil {
		return err
	}
	for _, u := range restart {
		// as in startUnits: a running service stops while its socket restarts
		service, socket := services[u]
		running := socket && sys.Systemctl(e.Ctx, e.S.Runner, "is-active", "--quiet", service) == nil
		if running && sys.Systemctl(e.Ctx, e.S.Runner, "stop", service) != nil || sys.Systemctl(e.Ctx, e.S.Runner, "try-restart", u) != nil || running && sys.Systemctl(e.Ctx, e.S.Runner, "start", service) != nil {
			return e.stopped(fmt.Errorf("could not restart %s with its new sandbox", u))
		}
	}
	for _, id := range sortedKeys(inputs) {
		if err := e.update(id, func(inst *ext.Installed) {
			if inst.Inputs == nil {
				inst.Inputs = map[string]string{}
			}
			for _, u := range restart {
				if v, ok := inputs[id][u]; ok {
					inst.Inputs[u] = v
				}
			}
		}); err != nil {
			return err
		}
	}
	return nil
}
