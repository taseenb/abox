package sessioncmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/session"
	"github.com/taseenb/abox/cli/internal/sys"
)

// ensureServer starts the person's server when needed (a test's stands in).
var ensureServer = session.EnsureServer

// StartingServer: the wait's words while the person's server of the harness named name starts.
func StartingServer(name string) string { return "Starting your " + name + " server on the box…" }

// statsBound: how long the server may take to answer the session's cost.
const statsBound = 5 * time.Second

// openSession runs the session as the harness's manifest's session block says: its server started when it has one and
// the TUI attached to it, else the TUI alone in the folder; the box's sealed key for the block's provider when the
// store holds it; then the session's cost, from the server's stats or from the person's file.
func openSession(ctx context.Context, e *cli.Env, o Opened, m *ext.Manifest, name string) (int, Cost, error) {
	s, p, id := m.HarnessProfile().Session, o.Paths, m.ID
	configDir := apply.HarnessConfigDir(p, id)
	fill := strings.NewReplacer("{{config_dir}}", configDir, "{{home}}", o.Dev.Home)
	environ := append(append([]string{}, o.Environ...), "ABOX_TREE="+p.Tree)
	hidden := apply.HiddenFrom(e.Session.FS, p, id, o.Dev.Home)
	tui := session.TUISpec{ID: id, Dev: o.Dev, AgentsHome: o.AgentsHome, AdminHome: o.AdminHome, Hidden: hidden, Root: p.Root,
		Wrapper: filepath.Join(apply.CatalogDir(p.Tree), id, s.TUI.Run), Environ: environ, FolderArg: s.TUI.FolderArg,
		Env: filled(fill, s.TUI.Env)}
	if s.Bind != "" {
		tui.Bind = session.SessionDir(configDir) + ":" + s.Bind
	}
	if s.Key != "" {
		tui.Key = sealedKey(ctx, e, p, s.Key)
	}
	var srv *session.Server
	if s.Server != nil {
		started, err := startServer(ctx, e, o, s.Server, id, name, configDir, fill, environ)
		if err != nil {
			return 0, Cost{}, err
		}
		srv = &started
	}
	var before []byte
	if s.Cost != nil && s.Cost.HomeJSON != nil {
		before = homeObject(o, s.Cost.HomeJSON)
	}
	var from time.Time
	if srv != nil && s.Cost != nil && s.Cost.Server != nil {
		from = e.Now()
	}
	cmd := session.TUI(srv, tui, o.dir(), o.Args, o.Term)
	tell(ctx, e, p, cmd.Unit, session.PresenceOf(name, o.Unit, e.Now()))
	defer session.Untell(e.Session.FS, p.Root, cmd.Unit)
	code, err := runOnTerminal(ctx, e, cmd)
	if err != nil {
		return 0, Cost{}, err
	}
	switch {
	case s.Cost == nil:
		return code, Cost{}, nil
	case srv != nil && s.Cost.Server != nil:
		return code, serverCost(ctx, e, *srv, s.Cost.Server, o.dir(), from, e.Now()), nil
	case s.Cost.HomeJSON != nil:
		return code, homeCost(o, s.Cost.HomeJSON, s.Key != "" && tui.Key == nil, before), nil
	}
	return code, Cost{}, nil
}

// tell: the session's presence, for the web UI's drawing. Without the web account, or when it cannot be written, there is
// none: the session opens all the same.
func tell(ctx context.Context, e *cli.Env, p box.Paths, unit string, who session.Presence) {
	web := box.WebAccountOf(p, e.Getenv, func(name string) (box.Account, bool) { return sys.LookupAccount(ctx, e.Runner, name) })
	id, ok := sys.LookupGroupID(ctx, e.Runner, web.Group)
	gid, err := strconv.Atoi(id)
	if !ok || err != nil {
		return
	}
	_ = session.Tell(e.Session.FS, p.Root, unit, gid, who)
}

// filled: the block's NAME=VALUE lines, their placeholders filled.
func filled(fill *strings.Replacer, env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		out = append(out, fill.Replace(kv))
	}
	return out
}

// startServer: the person's server of the block's server, started when needed (its password, its port check).
func startServer(ctx context.Context, e *cli.Env, o Opened, sv *ext.SessionServer, id, name, configDir string,
	fill *strings.Replacer, environ []string) (session.Server, error) {
	p := o.Paths
	spec := session.ServerSpec{ID: id, Name: name, Paths: p, Dev: o.Dev, AgentsHome: o.AgentsHome, AdminHome: o.AdminHome,
		Hidden:    apply.HiddenFrom(e.Session.FS, p, id, o.Dev.Home),
		ConfigDir: configDir, Wrapper: filepath.Join(apply.CatalogDir(p.Tree), id, sv.Run),
		Binary: packagePath(p, id, sv.Binary), ProviderEnv: apply.ProviderEnvFileAt(e.Session.FS, p, id), Environ: environ,
		Env: filled(fill, sv.Env)}
	for _, r := range sv.Reads {
		spec.Reads = append(spec.Reads, filepath.Join(session.SessionDir(configDir), r))
	}
	if sv.Keys {
		if cfg, deployed := apply.ConfigAt(e.Session.FS, p.ConfigDeployed); deployed {
			spec.Credentials = box.CredentialPairs(cfg.ForHarness(id), apply.New(ctx, e.Session, p, true).Keys(), p.Credstore)
		}
	}
	deps := session.Deps{FS: e.Session.FS, Run: e.Runner, Now: e.Now, Sleep: time.Sleep, Dial: dialTCP, Warn: e.Warnf,
		Owners:   func(a netip.AddrPort) ([]uint32, error) { return sys.ListenOwners(e.Session.FS, a) },
		Starting: func() func() { return waitLine(e)(StartingServer(name)) }}
	return ensureServer(ctx, deps, spec)
}

// packagePath: a packages' path of the block (/opt/abox/ID/REL) in the box's tree.
func packagePath(p box.Paths, id, path string) string {
	return filepath.Join(p.Tree, id, strings.TrimPrefix(path, ext.AuthPackageDir(id)))
}

// sealedKey: the box's sealed key for provider, nil when the store has none. The store decides, not the
// configuration's models: a sealed key is the box's choice of a key over a sign-in.
func sealedKey(ctx context.Context, e *cli.Env, p box.Paths, provider string) *box.CredentialPair {
	keys := apply.New(ctx, e.Session, p, true).Keys()
	if !keys.HasKey(provider) {
		return nil
	}
	cred := keys.CredName(provider)
	return &box.CredentialPair{Name: cred, File: filepath.Join(p.Credstore, box.CredentialFile(cred))}
}

// runOnTerminal runs the TUI attached to this process's terminal, unbounded. The signals that the terminal's keys send are
// the TUI's: abox's own stop on Ctrl-C does not end it. A terminal that is gone (a closed window, a dropped connection) or
// a stop from outside ends it, and its unit with it.
func runOnTerminal(ctx context.Context, e *cli.Env, c session.Command) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err // stopped before there was a TUI
	}
	out, errOut := e.TermOut, e.TermErr
	if out == nil {
		out = e.Out
	}
	if errOut == nil {
		errOut = e.Err
	}
	lasting := context.WithoutCancel(ctx)
	there, release := signal.NotifyContext(lasting, syscall.SIGHUP, syscall.SIGTERM)
	defer release()
	res, err := e.Runner.Run(there, sys.Cmd{Name: c.Name, Args: c.Args, Stdin: e.In, Stdout: out, Stderr: errOut})
	if there.Err() != nil {
		// nobody reads a word of this: the unit may have ended with its terminal already
		_ = sys.Systemctl(lasting, e.Runner, "stop", c.Unit)
	}
	if err != nil {
		return 0, fmt.Errorf("could not run the session's terminal: %w", err)
	}
	return res.ExitCode, nil
}

func dialTCP(ctx context.Context, addr string) error {
	var d net.Dialer
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return c.Close()
}

// statsClient asks the person's server (a test's points at its own).
var statsClient = &http.Client{Timeout: statsBound}

// serverCost: the server's cost for [from, to] (GET the block's path with from and to in milliseconds), as the block's
// user with the server's password, the number at the block's at; not reported on any failure.
func serverCost(ctx context.Context, e *cli.Env, srv session.Server, c *ext.CostServer, folder string, from, to time.Time) Cost {
	password, err := e.Session.FS.ReadFile(srv.PasswordPath)
	if err != nil {
		return Cost{}
	}
	defer clear(password)
	ctx, cancel := context.WithTimeout(ctx, statsBound)
	defer cancel()
	u, err := url.Parse(srv.URL + c.Path)
	if err != nil {
		return Cost{}
	}
	q := u.Query()
	q.Set("from", strconv.FormatInt(from.UnixMilli(), 10))
	q.Set("to", strconv.FormatInt(to.UnixMilli()+1, 10))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Cost{}
	}
	req.SetBasicAuth(c.User, strings.TrimSpace(string(password)))
	res, err := statsClient.Do(req)
	if err != nil {
		return Cost{}
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return Cost{}
	}
	var answer any
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&answer); err != nil {
		return Cost{}
	}
	for _, key := range c.At {
		if key == "{folder}" {
			key = folder
		}
		object, ok := answer.(map[string]any)
		if !ok {
			return Cost{}
		}
		answer = object[key]
	}
	if usd, ok := answer.(float64); ok && usd >= 0 {
		return Cost{USD: usd, Known: true}
	}
	return Cost{}
}

// homeCost: the cost at the block's place in the person's file, as root reads it through the home's opener, when the
// session changed the object holding it: a sign-in may be a Console account, which is billed. An object the session
// left as it was (before) holds an earlier session's cost, so it is not reported: signed in (no sealed key loaded), the
// session is then covered by the subscription.
func homeCost(o Opened, c *ext.CostFile, signedIn bool, before []byte) Cost {
	home, err := sys.OpenHome(o.Dev.Home, -1, -1)
	if err != nil {
		return Cost{}
	}
	defer func() { _ = home.Close() }()
	if after := session.HomeObject(home, o.Dev, c.File, c.At, o.dir()); after != nil && !bytes.Equal(before, after) {
		usd, known, _ := session.HomeCost(home, o.Dev, c.File, c.At, o.dir(), false)
		return Cost{USD: usd, Known: known}
	}
	if signedIn {
		return Cost{Note: session.CostSubscription}
	}
	return Cost{}
}

// homeObject: the object holding the cost before the session (nil when unread).
func homeObject(o Opened, c *ext.CostFile) []byte {
	home, err := sys.OpenHome(o.Dev.Home, -1, -1)
	if err != nil {
		return nil
	}
	defer func() { _ = home.Close() }()
	return session.HomeObject(home, o.Dev, c.File, c.At, o.dir())
}
