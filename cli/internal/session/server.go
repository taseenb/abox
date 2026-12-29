package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Server is the person's harness server: its URL (the TUI's --server), its password's root-only file (each unit's
// LoadCredential= source) and the password's credential name.
type Server struct {
	URL, PasswordPath, Credential string
}

// ServerSpec is what the person's server runs with: the harness's manifest's session.server, resolved for the box.
type ServerSpec struct {
	// ID is the harness's id (its unit, credential and password folder are named from it); Name its display name.
	ID, Name string
	Paths    box.Paths
	Dev      box.DevAccount
	// AgentsHome and AdminHome are hidden from the unit (Sandbox), and Hidden, the other harnesses' paths in Dev's home.
	AgentsHome, AdminHome string
	Hidden                []string
	// ConfigDir is the harness's config folder (/etc/abox/ID); its session/ is the server's (SessionDir).
	ConfigDir string
	// Wrapper is the extension's server program (server.run); Binary is the harness's binary (a newer one restarts the
	// server).
	Wrapper, Binary string
	// Reads are the files the server reads at start (server.reads in SessionDir): a newer one restarts it.
	Reads []string
	// Env is the block's server.env, its placeholders filled, after the core's.
	Env []string
	// ProviderEnv is the core's provider-env (box.ProviderEnvFile); Credentials are the sealed provider keys the agents'
	// harness unit loads (box.CredentialPairs).
	ProviderEnv string
	Credentials []box.CredentialPair
	// Environ is ext.DevEnviron's: HOME, USER, PATH and the extensions' environment for the person, then ABOX_TREE (the
	// opener's, the one line every harness's unit gets: TUI and server).
	Environ []string
}

// Deps are the server's ties to the system; Now, Sleep and Dial are a test's fake clock and port.
type Deps struct {
	FS    sys.FS
	Run   sys.Runner
	Now   func() time.Time
	Sleep func(time.Duration)
	// Dial reports whether something listens on addr.
	Dial func(ctx context.Context, addr string) error
	// Owners is the uid of each listener a connection to addr reaches (sys.ListenOwners).
	Owners func(addr netip.AddrPort) ([]uint32, error)
	// Warn, when set, shows a warning to the person (KeptServerWarning).
	Warn func(format string, a ...any)
	// Starting, when set, is called before the server starts; the func it returns when it answers or fails.
	Starting func() (done func())
}

// WaitBound is how long EnsureServer waits for the server's port.
const WaitBound = 30 * time.Second

const waitStep = 200 * time.Millisecond

// SessionDir is the person's session's config folder in the harness's config folder.
func SessionDir(configDir string) string {
	return filepath.Join(configDir, box.DevSessionConfigDir)
}

// EnsureServer makes the password when missing, starts the person's server when it is not active (or starts
// it again when its password, config, provider-env or binary changed after it started, but for a changed input not
// while another session is attached to it), writes the attached mark, starts the idle timer when it does not run, and
// waits for its port.
func EnsureServer(ctx context.Context, d Deps, s ServerSpec) (Server, error) {
	unit := box.DevServerUnit(s.ID)
	srv := Server{URL: box.DevHarnessURL(), PasswordPath: box.DevPasswordFile(s.Paths, s.ID),
		Credential: box.DevServerPasswordCredential(s.ID)}
	made, err := ensurePassword(d.FS, s.Paths, s.ID)
	if err != nil {
		return srv, err
	}
	active, since := serverState(ctx, d.Run, unit)
	changed := active && !made && changedSince(d.FS, since, inputs(s))
	if changed && Attached(ctx, d.Run, s.ID) {
		// a new password must restart it (no new TUI could sign in), a changed input waits for no one attached
		changed = false
		if d.Warn != nil {
			d.Warn("%s", KeptServerWarning(s.Name))
		}
	}
	if active && (made || changed) {
		if _, err := d.Run.Run(ctx, sys.Cmd{Name: "systemctl", Args: []string{"stop", unit}}); err != nil {
			return srv, fmt.Errorf("could not stop %s: %w", unit, err)
		}
		active = false
	}
	if !active {
		if d.Starting != nil {
			defer d.Starting()()
		}
		res, err := d.Run.Run(ctx, sys.Cmd{Name: "systemd-run", Args: serverArgv(s)})
		if err != nil || res.ExitCode != 0 {
			return srv, fmt.Errorf("could not start %s: %s", unit, failure(res, err))
		}
	}
	// a session opens: the idle window starts again, and the timer that ends it runs (idle.go)
	if err := markAttached(d.FS, s.Paths, s.ID, d.Now()); err != nil {
		return srv, err
	}
	ensureIdleTimer(ctx, d, s)
	return srv, waitPort(ctx, d, s.Dev, unit)
}

// ensurePassword makes root's 0700 folder and, when missing, the password (32 random bytes in hex, 0600); true when
// it made one.
func ensurePassword(f sys.FS, p box.Paths, id string) (bool, error) {
	dir := box.DevPasswordDir(p, id)
	if err := f.EnsureDir(filepath.Dir(dir), 0o755); err != nil {
		return false, err
	}
	if err := f.EnsureDir(dir, 0o700); err != nil {
		return false, err
	}
	if err := f.Chmod(dir, 0o700); err != nil {
		return false, err
	}
	path := box.DevPasswordFile(p, id)
	if info, err := f.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return false, f.Chmod(path, 0o600)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return false, err
	}
	hexed := make([]byte, hex.EncodedLen(len(raw)))
	hex.Encode(hexed, raw)
	secret.Wipe(raw)
	s := secret.New(hexed)
	secret.Wipe(hexed)
	defer s.Destroy()
	if err := f.WriteSecret(path, s, 0o600); err != nil {
		return false, fmt.Errorf("could not write the person's server password in %s", path)
	}
	return true, nil
}

// serverState: whether the unit is active, and since when (zero when unknown).
func serverState(ctx context.Context, run sys.Runner, unit string) (bool, time.Time) {
	res, err := run.Run(ctx, sys.Cmd{Name: "systemctl", Args: []string{"show", "--timestamp=unix", "-p", "ActiveState",
		"-p", "ActiveEnterTimestamp", unit}})
	if err != nil || res.ExitCode != 0 {
		return false, time.Time{}
	}
	active, since := false, time.Time{}
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "ActiveState":
			active = v == "active"
		case "ActiveEnterTimestamp":
			if n, err := strconv.ParseInt(strings.TrimPrefix(v, "@"), 10, 64); err == nil {
				since = time.Unix(n, 0)
			}
		}
	}
	return active, since
}

// inputs: what the server reads at start: the session folder's files it names (Reads), provider-env and the binary.
func inputs(s ServerSpec) []string {
	return append(append([]string{}, s.Reads...), s.ProviderEnv, s.Binary)
}

// changedSince: an input's modification is later than since (an unknown start counts as changed).
func changedSince(f sys.FS, since time.Time, files []string) bool {
	if since.IsZero() {
		return true
	}
	for _, file := range files {
		if info, err := f.Stat(file); err == nil && info.ModTime().After(since) {
			return true
		}
	}
	return false
}

// serverQuiet: the core's environment that keeps every server quiet (no colour, no telemetry), after the block's.
var serverQuiet = []string{"NO_COLOR=1", "DO_NOT_TRACK=1", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1",
	"OTEL_SDK_DISABLED=true"}

// serverArgv is systemd-run's arguments for the person's server.
func serverArgv(s ServerSpec) []string {
	argv := []string{"--unit=" + box.DevServerUnit(s.ID), "--uid=" + s.Dev.User, "--gid=" + s.Dev.Group, "--collect", "--quiet"}
	props := append(Sandbox(s.Dev, s.AgentsHome, s.AdminHome, s.Hidden), box.CredentialsWall(s.Paths.Root, box.DevServerUnit(s.ID))...)
	props = append(props, "WorkingDirectory="+filepath.Join(s.Dev.Home, "work"),
		"LoadCredential="+box.DevServerPasswordCredential(s.ID)+":"+box.DevPasswordFile(s.Paths, s.ID))
	for _, c := range s.Credentials {
		props = append(props, "LoadCredentialEncrypted="+c.Name+":"+c.File)
	}
	argv = append(argv, properties(props)...)
	env := append(devEnv(s.Environ, s.Dev),
		"ABOX_HARNESS_PORT="+strconv.Itoa(box.DevHarnessPort),
		"ABOX_PROVIDER_ENV="+s.ProviderEnv)
	env = append(append(env, s.Env...), serverQuiet...)
	argv = append(argv, environment(env)...)
	return append(argv, "--", s.Wrapper)
}

// devEnv: ext.DevEnviron's lines with HOME and USER the person's whatever they hold.
func devEnv(environ []string, dev box.DevAccount) []string {
	out := []string{"HOME=" + dev.Home, "USER=" + dev.User}
	for _, kv := range environ {
		if k, _, _ := strings.Cut(kv, "="); k != "HOME" && k != "USER" {
			out = append(out, kv)
		}
	}
	return out
}

// waitPort waits, at most WaitBound, for the server's port, and proves that the person's account holds it: the TUI
// sends the server's password to whatever listens there.
func waitPort(ctx context.Context, d Deps, dev box.DevAccount, unit string) error {
	deadline := d.Now().Add(WaitBound)
	for {
		if err := d.Dial(ctx, box.DevHarnessAddr()); err == nil {
			if held, err := heldByPerson(d, dev); err != nil || held {
				return err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.Now().Before(deadline) {
			return fmt.Errorf("%s did not listen on %s within %s. Run sudo abox journal --unit session to see why",
				unit, box.DevHarnessAddr(), WaitBound)
		}
		d.Sleep(waitStep)
	}
}

// failure: a failed command's reason, its standard error's last line when it has one.
func failure(res sys.Result, err error) string {
	if err != nil {
		return err.Error()
	}
	lines := strings.Split(strings.TrimSpace(string(res.Stderr)), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	return "exit status " + strconv.Itoa(res.ExitCode)
}
