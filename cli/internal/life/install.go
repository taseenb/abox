package life

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/ext/hostcall"
	"github.com/taseenb/abox/cli/internal/hostpkg"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The installer: install.sh runs `abox install --source TREE` with ABOX_INSTALL_BOX=1.
//
// What it prints, which an upgrade relies on (it runs the target release's installer as a child with
// --non-interactive, and may add -v, nothing else):
//   - quiet by default: standard output holds a line per step (✓, ! or ✗, the step's warning on its own line; a
//     spinner on a terminal), then a summary of two lines and "log: PATH"; run by an upgrade (ABOX_UPGRADE_SNAPSHOT
//     set) the summary is the upgrade's and only the log line stays. Warnings ("abox: warning: ...") and errors go to
//     standard error; a failure prints the error, the failing step's details under "Details:", then the log's path and
//     what to run next. The log (/var/log/abox/install-STAMP.log) holds every line but the step lines.
//   - -v (--verbose): every line of the log on standard output too, as it comes, beside the step lines (its warnings
//     among them, not again on standard error; no Details: on a failure).
//   - --client-term (a client's, never typed): the spinner's starts and stops go to standard error for the client's
//     terminal to draw (ui.Decode), as every command that shows its steps does.
//   - --check prints the preflight's rows (the plan) and one line; nothing changes.

const InstallUsage = `usage: sudo ./install.sh [options]

Installs abox on this machine: its accounts, the tool tree under /opt/abox, sealed credentials,
~/.abox/config.json, the agentd daemon (paused until you resume it), the agents' harness and the
release's default extensions. It prints a line per step; the log in /var/log/abox has every line.

  --check                 check the host and print the plan; change nothing
  --admin-user USER       the sudo-capable admin account (default: SUDO_USER)
  --repos LIST            owner/repo slugs, comma-separated: the repositories the agents work on
  --credential NAME=PATH  seal NAME from the file PATH (- once: standard input); repeatable.
                          NAME: a credential an added extension declares, or provider_<id>
  --option ID.KEY=VALUE   set an option of an extension the install adds; repeatable
  --model PROVIDER/MODEL  the default model (without one, no work starts)
  --small-model P/M       the small model (session titles)
  --ext ID                add the extension ID and what it requires; repeatable.
                          none: add no extension but the harness, not even the release's defaults.
                          --harness none leaves the harness out too. Add one later with
                          sudo abox ext add ID
  --harness ID[,ID]       the harnesses to add, of the release's (none: no work starts).
                          Runs that name no harness use the first. Without the flag, the
                          install asks which; with no terminal, it adds the release's fallback
  --non-interactive       never ask
  --log PATH              write the install log to PATH
  -v, --verbose           print every line of the log here too
  -h, --help              show this help

Hosts: Ubuntu 24.04/26.04 or Debian 12/13, with systemd and apt, on x86_64 or aarch64.
Examples:
  sudo ./install.sh --check
  sudo ./install.sh --repos acme/api --ext docker
  sudo ./install.sh --non-interactive --repos acme/api,acme/web
`

type InstallOptions struct {
	Help, Check, NonInteractive, Verbose bool
	NoReposWizard                        bool
	// ClientTerm: --client-term, a client's: its terminal draws the spinner (relayed on standard error)
	ClientTerm bool
	// Harness: --harness ID, the harness of runs that name none ("" asked on a terminal, else the release's fallback;
	// ext.HarnessNone none)
	AdminUser, Repos, Model, SmallModel, Source, Log, Harness string
	Exts                                                      []string
	// Harnesses: --harness ID,ID's others, added too
	Harnesses []string
	// NoDefaults: --ext none, no extension added, not even the release's defaults
	NoDefaults bool
	// Credentials: --credential NAME=PATH, in order; Options: --option ID.KEY=VALUE
	Credentials []GivenCredential
	Options     []GivenOption
	SourceSet   bool
}

// GivenCredential is --credential NAME=PATH ("-": standard input).
type GivenCredential struct{ Name, Path string }

// GivenOption is --option ID.KEY=VALUE (KEY dotted for an object's property).
type GivenOption struct{ ID, Key, Value string }

var givenName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

var ErrInstallUsage = errors.New("usage")

func ParseInstallArgs(args []string) (InstallOptions, error) {
	var o InstallOptions
	value := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("%w: %s needs a value (try --help)", ErrInstallUsage, name)
		}
		*i++
		return args[*i], nil
	}
	var err error
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--check":
			o.Check = true
		case "--admin-user":
			o.AdminUser, err = value(&i, a)
		case "--repos":
			o.Repos, err = value(&i, a)
		case "--credential":
			var v string
			if v, err = value(&i, a); err == nil {
				name, path, ok := strings.Cut(v, "=")
				if !ok || !givenName.MatchString(name) || path == "" {
					return o, fmt.Errorf("%w: --credential takes NAME=PATH (PATH a file, or - for standard input), got '%s' (try --help)", ErrInstallUsage, v)
				}
				o.Credentials = append(o.Credentials, GivenCredential{Name: name, Path: path})
			}
		case "--option":
			var v string
			if v, err = value(&i, a); err == nil {
				key, val, ok := strings.Cut(v, "=")
				id, k, dotted := strings.Cut(key, ".")
				if !ok || !dotted || id == "" || k == "" {
					return o, fmt.Errorf("%w: --option takes ID.KEY=VALUE, got '%s' (try --help)", ErrInstallUsage, v)
				}
				o.Options = append(o.Options, GivenOption{ID: id, Key: k, Value: val})
			}
		case "--model", "--small-model", "--harness":
			*map[string]*string{"--model": &o.Model, "--small-model": &o.SmallModel, "--harness": &o.Harness}[a], err = value(&i, a)
		case "--non-interactive":
			o.NonInteractive = true
		case "--no-repos-wizard":
			o.NoReposWizard = true
		case "--ext":
			var id string
			if id, err = value(&i, a); err == nil && id == ext.HarnessNone {
				o.NoDefaults = true
			} else if err == nil {
				o.Exts = append(o.Exts, id)
			}
		case "--source":
			o.Source, err = value(&i, a)
			o.SourceSet = true
		case "--verbose", "-v":
			o.Verbose = true
		case "--client-term":
			o.ClientTerm = true
		case "--log":
			o.Log, err = value(&i, a)
		case "-h", "--help":
			o.Help = true
			return o, nil
		default:
			return o, fmt.Errorf("%w: unknown argument: %s (try --help)", ErrInstallUsage, a)
		}
		if err != nil {
			return o, err
		}
	}
	seen, stdin := map[string]bool{}, 0
	for _, c := range o.Credentials {
		if seen[c.Name] {
			return o, fmt.Errorf("%w: --credential %s is given twice (try --help)", ErrInstallUsage, c.Name)
		}
		seen[c.Name] = true
		if c.Path == "-" {
			stdin++
		}
	}
	if stdin > 1 {
		return o, fmt.Errorf("%w: only one --credential can read standard input (-) (try --help)", ErrInstallUsage)
	}
	if o.NoDefaults && len(o.Exts) > 0 {
		return o, fmt.Errorf("%w: --ext none adds no extension, so it cannot go with --ext %s. Give one of them (try --help)", ErrInstallUsage, o.Exts[0])
	}
	return o, harnessList(&o)
}

// harnessList splits --harness ID,ID: the first is the default, the others are added beside it. Each is
// an id once; none is no list's.
func harnessList(o *InstallOptions) error {
	ids := strings.Split(o.Harness, ",")
	if len(ids) < 2 {
		return nil
	}
	for i, id := range ids {
		switch {
		case id == "":
			return fmt.Errorf("%w: --harness takes ID or ID,ID, got '%s' (try --help)", ErrInstallUsage, o.Harness)
		case id == ext.HarnessNone:
			return fmt.Errorf("%w: --harness none adds no harness, so it cannot go in a list with others (try --help)", ErrInstallUsage)
		case slices.Contains(ids[:i], id):
			return fmt.Errorf("%w: --harness names %s twice (try --help)", ErrInstallUsage, id)
		}
	}
	o.Harness, o.Harnesses = ids[0], ids[1:]
	return nil
}

// exts: --ext's extensions and the harnesses added beside the default (--harness ID,ID).
func (o InstallOptions) exts() []string {
	out := slices.Clone(o.Exts)
	for _, id := range o.Harnesses {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

var validModelFlag = box.ValidModelRef

type Install struct {
	Ctx               context.Context
	S                 sys.Session
	Root, Test        bool
	Src, Exe, Version string
	Opts              InstallOptions
	Stdin             io.Reader
	Prompt            sys.Prompter
	Sleep             func(time.Duration)
	Stop              context.Context
	AptBusy           func() (sys.AptHolder, bool)
	Creds             Credentials
	// Progress shows the run's steps, a line each (a spinner on a terminal), and makes it quiet: S.Out gets the step
	// lines and the summary, the details (banners, info lines, tables, what the children print) go to the log, to
	// S.Out too with Opts.Verbose, and the failing step's under "Details:". nil: every line on S.Out.
	Progress StepProgress

	p          box.Paths
	out        io.Writer // what the run says: sys.Detailed(its visible lines, detail); both reach the log once it starts
	detail     io.Writer // the details (nil until Run: the details of out)
	errs       io.Writer // standard error once the log started (output)
	log        io.Writer // the install log, once it started
	pre        lockedBuffer
	held       lockedBuffer // quiet: the running step's details, printed under Details: when it fails
	logFile    string
	logStarted bool
	refused    []refusal                // the extensions whose credentials did not pass their test
	unready    []refusal                // the extensions not connected yet, and the command that connects each
	doctorWarn int                      // the warnings of the install's last doctor
	given      map[string]secret.Secret // --credential's values, read once, sealed by the credentials step
	inst       *sys.InstanceFile
	pkgs       *hostpkg.Packages // the host packages step's, which the tool tree's harness packages go on with
	hs         *harnessState     // the harness this install adds (harnessID)
	runtime    *Runtime          // the tool tree's, which the smoke runs

	// the run's state; what crosses to the children is childEnv's
	admin, adminHome          string
	nonInteractive            string // ABOX_NON_INTERACTIVE ("0" or "1") once the admin is checked
	path                      string // PATH with the tree's Node first, once it is installed
	service, agents, dev, web *ServiceAccount
	seedModel, seedSmall      string
	catalogKey                string
	systemd                   *int // the version the preflight read
	b                         *apply.Box
}

func (in *Install) ctx() context.Context {
	if in.Ctx != nil {
		return in.Ctx
	}
	return context.Background()
}

// getenv is the environment as the run's children see it, so in-process code reads what a child would.
func (in *Install) getenv(k string) string {
	for _, kv := range in.childEnv() {
		if key, v, _ := strings.Cut(kv, "="); key == k {
			return v
		}
	}
	return in.S.Getenv(k)
}

// session is the run's session for its helpers and children: what they print is the run's details (and their
// warnings stay visible on standard error, errw).
func (in *Install) session() sys.Session {
	s := in.S
	s.Getenv = in.getenv
	s.Runner = exported{Runner: in.S.Runner, env: in.childEnv}
	s.Out = in.details()
	if in.logStarted {
		s.Err = in.errw()
	}
	return s
}

func (in *Install) aptBusy() func() (sys.AptHolder, bool) {
	if in.AptBusy != nil {
		return in.AptBusy
	}
	return func() (sys.AptHolder, bool) { return sys.AptBusy(in.p.Root) }
}

func sleepOr(sleep func(time.Duration)) func(time.Duration) {
	if sleep != nil {
		return sleep
	}
	return time.Sleep
}

// info writes a line of the details: in the log once it started.
func (in *Install) info(format string, args ...any) {
	details := in.details()
	fmt.Fprintf(details, "   %s\n", fmt.Sprintf(format, args...))
}

func (in *Install) warn(format string, args ...any) {
	fmt.Fprintf(in.errw(), "abox: warning: %s\n", fmt.Sprintf(format, args...))
}

func (in *Install) paths() error {
	p, err := box.PathsFromEnv(in.getenv, func(name string) (box.Account, bool) {
		return sys.LookupAccount(in.ctx(), in.S.Runner, name)
	})
	if err != nil {
		return err
	}
	in.p = p
	return nil
}

func VersionBefore(version string, major, minor, patch int) bool {
	core, _, _ := strings.Cut(version, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return false
	}
	var n [3]int
	for i, part := range parts {
		v, err := strconv.Atoi(part)
		if err != nil || v < 0 {
			return false
		}
		n[i] = v
	}
	want := [3]int{major, minor, patch}
	for i := range n {
		if n[i] != want[i] {
			return n[i] < want[i]
		}
	}
	return false
}

// box is the run's one Box (its memos last the run).
func (in *Install) box() *apply.Box {
	s := in.session()
	if in.b == nil {
		in.b = apply.New(in.ctx(), s, in.p, in.Root)
		if in.systemd != nil {
			in.b.UseSystemdVersion(*in.systemd)
		}
	} else {
		in.b.Rebase(s, in.p)
	}
	b := in.b
	b.Instance = in.instance()
	b.Store.Manifest = b.Instance
	b.ProbeProgram = in.Exe
	b.Src = in.Src
	b.Cat.CacheKey = in.catalogKey
	b.SeedModel, b.SeedSmall = &in.seedModel, &in.seedSmall
	if in.agents != nil {
		b.UseAgents(box.AgentAccount{User: in.agents.Name, Group: in.agents.Group, UID: in.agents.UID, Home: in.agents.Home})
	}
	if in.web != nil {
		b.UseWeb(box.WebAccount{User: in.web.Name, Group: in.web.Group, UID: in.web.UID})
	}
	return b
}

// shareCatalog: one key for the run's catalog answers, so the harness is asked once.
func (in *Install) shareCatalog() {
	in.catalogKey = testhooks.Getenv(in.S.Getenv, "ABOX_CATALOG_CACHE_KEY")
	if in.catalogKey == "" {
		in.catalogKey = strconv.Itoa(os.Getpid())
	}
}

// instance: the run's one store of the manifest.
func (in *Install) instance() *sys.InstanceFile {
	if in.inst == nil || in.inst.Path != in.p.Instance {
		in.inst = &sys.InstanceFile{FS: in.session().FS, Path: in.p.Instance, Owners: !in.Test}
	}
	return in.inst
}

func stamp(s sys.Session) string { return s.Now().UTC().Format("2006-01-02T15:04:05Z") }

// exported gives every child childEnv; a Cmd.Env set on purpose (a clean environment) still wins.
type exported struct {
	sys.Runner
	env   func() []string
	clean bool
}

func (r exported) with(c sys.Cmd) sys.Cmd {
	if c.EmptyEnv {
		return c
	}
	if c.CleanEnv || len(c.SecretEnv) > 0 {
		if !r.clean {
			return c
		}
		var keep []string
		for _, kv := range r.env() {
			if k, _, _ := strings.Cut(kv, "="); slices.Contains(sys.CleanEnvKeys, k) {
				keep = append(keep, kv)
			}
		}
		c.Env = append(keep, c.Env...)
		return c
	}
	c.Env = append(r.env(), c.Env...)
	return c
}

func (r exported) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	return r.Runner.Run(ctx, r.with(c))
}

func (r exported) Start(ctx context.Context, c sys.Cmd) (sys.Process, error) {
	return r.Runner.Start(ctx, r.with(c))
}

// childEnv is the one list of what crosses to the run's children besides the process's environment (docs/security.md).
func (in *Install) childEnv() []string {
	var env []string
	add := func(k, v string) {
		if v != "" {
			env = append(env, k+"="+v)
		}
	}
	add("ABOX_ADMIN_USER", in.admin)
	add("ABOX_ADMIN_HOME", in.adminHome)
	add("ABOX_NON_INTERACTIVE", in.nonInteractive)
	add("PATH", in.path)
	if !testhooks.On {
		return env
	}
	if a := in.service; a != nil {
		add("ABOX_USER", a.Name)
		add("ABOX_UID_NUM", a.UID)
		add("ABOX_GROUP", a.Group)
		add("ABOX_HOME", a.Home)
	}
	if a := in.agents; a != nil {
		add(box.AgentUserEnv, a.Name)
		add(box.AgentUIDEnv, a.UID)
		add(box.AgentGroupEnv, a.Group)
		add(box.AgentHomeEnv, a.Home)
	}
	if a := in.dev; a != nil {
		add(box.DevUserEnv, a.Name)
		add(box.DevUIDEnv, a.UID)
		add(box.DevGroupEnv, a.Group)
		add(box.DevHomeEnv, a.Home)
	}
	if a := in.web; a != nil {
		add(box.WebUserEnv, a.Name)
		add(box.WebUIDEnv, a.UID)
		add(box.WebGroupEnv, a.Group)
	}
	add("ABOX_CATALOG_CACHE_KEY", in.catalogKey)
	return env
}

func (in *Install) stopped() bool { return in.Stop != nil && in.Stop.Err() != nil }

// withCreds: none starts after a signal, and one ending after it is the signal's (no recovery prompt must follow).
func (in *Install) withCreds(op func(c apply.CredCall) error) error {
	if in.Creds == nil {
		return errors.New("this installer has no credential operations")
	}
	if in.stopped() {
		return sys.ErrInterrupted
	}
	// a signal ends the probe's systemd-run, but its clean-up (stopping the unit that holds the decrypted credential)
	// still runs: not the installer's StopAfter runner
	ctx, base := in.ctx(), in.S.Runner
	if in.Stop != nil {
		ctx = in.Stop
	}
	s := in.session()
	s.Runner = exported{Runner: sys.PastStop(base), env: in.childEnv, clean: true}
	err := op(apply.CredCall{Ctx: ctx, S: s, Exe: in.Exe, CatalogKey: in.catalogKey, SeedModel: in.seedModel,
		SeedSmall: in.seedSmall})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sys.ErrInterrupted) || in.stopped():
		return sys.ErrInterrupted
	}
	return apply.ErrSaid
}

func (in *Install) Run() int {
	in.output()
	defer RemoveBootstrapBuild(in.S.FS, in.S.Getenv)
	if in.Opts.Help {
		fmt.Fprint(in.S.Out, InstallUsage)
		return 0
	}
	return in.finish(in.run())
}

func (in *Install) run() error {
	o := in.Opts
	in.shareCatalog()
	for _, f := range []struct{ name, value string }{{"--model", o.Model}, {"--small-model", o.SmallModel}} {
		if f.value != "" && !validModelFlag(f.value) {
			return badModel(f.name, f.value)
		}
	}
	if err := in.modelNeedsHarness(); err != nil {
		return err
	}
	if cat, _ := apply.Catalog(in.session().FS, in.Src, in.p); len(cat) > 0 {
		for _, id := range o.exts() {
			if cat[id] == nil {
				return ext.UnknownID(id, cat.IDs())
			}
		}
		if err := in.checkGiven(cat); err != nil {
			return err
		}
	}
	in.seedModels()
	if !in.Test && !in.Root {
		return errors.New("run with sudo")
	}
	switch sudo := in.S.Getenv("SUDO_USER"); {
	case o.AdminUser != "":
		in.admin = o.AdminUser
	case sudo != "" && sudo != "root":
		in.admin = sudo
	default:
		in.admin = in.S.Getenv("ABOX_ADMIN_USER")
	}
	admin := in.admin
	if o.Verbose {
		in.info("verbose mode (xtrace is disabled: it would trace secrets)")
	}
	if err := in.paths(); err != nil {
		return err
	}
	// nobody but root and the admin may be able to change the tree root installs from, or what root copies from it
	// later could be swapped while it runs; from here the tree is its real path, the one checked
	real, err := TrustedSource(in.S.FS, in.getenv, in.p.Home, in.Src, serviceGroups(in.ctx(), in.S.Runner, in.p.User))
	if err != nil {
		return err
	}
	// as root on a box, the extensions' code reads the tree from a sandbox of its own: a tree it cannot read would fail
	// the install at its configuration, so it is refused here, before any change
	if os.Geteuid() == 0 && in.p.Root == "" {
		// the homes the call hides by name, and the admin's: the instance that names it is not written yet
		homes := hostcall.SandboxHomes(in.p, in.S.FS, in.getenv, in.S.Runner)
		if a, ok := sys.LookupAccount(in.ctx(), in.S.Runner, in.admin); ok && filepath.IsAbs(a.Home) && filepath.Clean(a.Home) != "/" {
			homes = append(homes, filepath.Clean(a.Home))
		}
		if err := SandboxReadable(in.S.FS, in.Src, real, homes); err != nil {
			return err
		}
	}
	in.Src = real
	if o.Check {
		if pf := in.preflight(admin, in.out); pf.fail > 0 {
			return errors.New("the preflight failed. Fix the failures above and run the install again")
		}
		fmt.Fprintln(in.out, "The check passed. Nothing was changed.")
		return nil
	}

	// the admin must be explicit: SUDO_USER or --admin-user, never guessed
	if admin == "" {
		return errors.New("could not find the admin account. Run the install with sudo from the admin account, or pass --admin-user")
	}
	entry, ok := sys.LookupPasswd(in.ctx(), in.S.Runner, admin)
	if !ok {
		return fmt.Errorf("admin account %s does not exist", admin)
	}
	if admin == "root" {
		return errors.New("the admin account must be a user who can run sudo, not root. Pass --admin-user")
	}
	in.adminHome = entry.Home
	if err := in.keptOptions(); err != nil {
		return err
	}
	in.hs = nil // asked again: the admin's kept configuration may name the box's harness (boxHarness)
	in.nonInteractive = map[bool]string{true: "1", false: "0"}[o.NonInteractive]
	if err := in.askHarnesses(); err != nil {
		return err
	}

	if err := in.checkHost(admin); err != nil {
		return err
	}
	return in.install(in.steps())
}

// install is the run once its preflight passed: the log starts, apt is free, the given credentials are read, then the
// steps and the closing.
func (in *Install) install(steps []Step) error {
	if err := in.startLogging(); err != nil {
		return err
	}
	in.info("preflight passed")
	if err := in.wait("Waiting for apt and dpkg", func() error {
		return engine.WaitForApt(in.aptBusy(), sleepOr(in.Sleep), in.Stop, in.info)
	}); err != nil {
		return err
	}
	in.held.Reset()

	if err := in.readGiven(); err != nil {
		return err
	}
	defer in.forgetGiven()
	// a manifest that is not abox/instance@1 stops the install instead of being overwritten (every provenance record
	// lost)
	if fileIn(in.S.FS, in.p.Instance) {
		data, err := in.S.FS.ReadFile(in.p.Instance)
		var m *box.Instance
		if err == nil {
			m, err = box.ReadInstance(data)
		}
		switch {
		case err != nil:
			return fmt.Errorf("%s is not a valid abox/instance@1 file: %v. abox will not overwrite it. Move it aside and run the install again", in.p.Instance, err)
		case !m.Valid():
			return fmt.Errorf("%s is not a valid abox/instance@1 file. abox will not overwrite it. Move it aside and run the install again", in.p.Instance)
		}
	}

	if err := in.runSteps(steps); err != nil {
		return err
	}
	in.closing(*in.service)
	return nil
}

func (in *Install) instanceManifest() error {
	inst := in.instance()
	if err := inst.Init(in.admin, in.adminHome, stamp(in.session()), sys.RandomUUID); err != nil {
		return err
	}
	return inst.Edit(func(m *box.Instance) error {
		m.AddPath(in.p.Tree, "tree")
		m.AddPath(in.p.Etc, "tree")
		m.AddPath(in.p.LogDir, "dir")
		m.AddPath(in.p.StateDir, "dir")
		return nil
	})
}

func (in *Install) accounts() error {
	acct := &Account{Ctx: in.ctx(), S: in.session(), P: in.p, Box: in.box(), Test: in.Test, Out: in.details(), Err: in.errw(), Sleep: in.Sleep}
	sa, err := acct.Ensure(in.instance())
	if err != nil {
		return err
	}
	in.service = &sa
	in.p.User, in.p.UID, in.p.Group, in.p.Home = sa.Name, sa.UID, sa.Group, sa.Home
	acct.P = in.p
	agents := NewAgentsAccount(acct)
	aa, err := agents.EnsureAgents(in.instance())
	if err != nil {
		return err
	}
	in.agents = &aa
	da, err := NewDevAccount(acct).EnsureDev(in.instance(), sa, aa)
	if err != nil {
		return err
	}
	in.dev = &da
	wa, err := NewWebAccount(acct).EnsureWeb(in.instance(), sa, aa)
	if err != nil {
		return err
	}
	in.web = &wa
	return nil
}

func (in *Install) directories() error {
	if err := in.box().ManifestInstall(false); err != nil {
		return err
	}
	in.info("tool and service directories converged")
	return nil
}

func (in *Install) hostPackages() error {
	in.pkgs = &hostpkg.Packages{Ctx: in.ctx(), S: in.session(), P: in.p, Box: in.box(), Inst: in.instance(), Test: in.Test}
	return in.pkgs.Base()
}

func (in *Install) toolTree() error {
	if err := in.box().ManifestInstall(true); err != nil {
		return err
	}
	r := &Runtime{Ctx: in.ctx(), S: in.session(), P: in.p, Box: in.box(), Inst: in.instance(), Test: in.Test, Src: in.Src,
		Exe: in.Exe, Version: in.Version}
	in.runtime = r
	if err := r.Node(); err != nil {
		return err
	}
	in.path = r.NodeBin() + ":" + in.getenv("PATH")
	r.S = in.session()
	for _, step := range []func() error{r.Runner, r.Tools, in.removeBuild, r.Web, r.Config} {
		if err := step(); err != nil {
			return err
		}
	}
	k := in.pkgs
	k.S, k.Box = in.session(), in.box()
	return in.harnessPackages(k)
}

func (in *Install) smoke() error { return in.runtime.Smoke() }

// services: agentd's and the web's units render before the configuration is deployed, so with the installer's harness
// (the configuration's deploy then leaves them as they are).
func (in *Install) services() *Services {
	b := in.box()
	b.UseHarness(in.harnessID())
	return &Services{Ctx: in.ctx(), S: in.session(), P: in.p, Box: b, Inst: in.instance(), Test: in.Test, Src: in.Src,
		Sleep: in.Sleep, Stop: in.Stop, Progress: in.Progress}
}

func (in *Install) adminConfig() error {
	o := in.Opts
	ac := &AdminConfig{Ctx: in.ctx(), S: in.session(), P: in.p, Box: in.box(), Inst: in.instance(), Root: in.Root, Test: in.Test,
		Admin: in.admin, AdminHome: in.adminHome, SeedModel: in.seedModel, SeedSmall: in.seedSmall, Repos: o.Repos,
		NonInteractive: o.NonInteractive, Exts: o.exts(), NoDefaults: o.NoDefaults, Harness: in.harnessID(), Others: o.Harnesses,
		Options: o.Options, Prompt: in.Prompt, Keys: in.keysBeside}
	return ac.Run()
}

func (in *Install) finalizeManifest() error {
	if err := in.instance().Edit(func(m *box.Instance) error {
		m.AddFile(in.p.Instance, "file", "")
		m.Finalize()
		return nil
	}); err != nil {
		return err
	}
	in.info("inventory written to %s", in.p.Instance)
	return nil
}

func (in *Install) finalVerification() error {
	timedOut := false
	// its counts from its JSON; its report (standard error, and its own log) is the step's details
	doctor := func() bool {
		s := in.session()
		report := &lockedBuffer{}
		res, err := s.Runner.Run(in.ctx(), sys.Cmd{Name: filepath.Join(in.p.Bin, "abox"), Args: []string{"doctor", "--after-install", "--json"},
			Stdout: report, Stderr: s.Err, Timeout: sys.TimeoutDoctor})
		timedOut = errors.Is(err, context.DeadlineExceeded)
		in.doctorWarn = doctorWarnings(report.Bytes())
		return err == nil && res.OK()
	}
	if !in.finalCheck(doctor) {
		if timedOut {
			return fmt.Errorf("the doctor did not finish within %d minutes after the install and was stopped. Run sudo abox doctor", int(sys.TimeoutDoctor.Minutes()))
		}
		return errors.New("the doctor found failures after the install. Run sudo abox doctor --fix")
	}
	return nil
}

// preflight runs the read-only preflight, its rows on out.
func (in *Install) preflight(admin string, out io.Writer) *Preflight {
	pf := &Preflight{Ctx: in.ctx(), S: in.session(), P: in.p, Root: in.Root, Test: in.Test, Src: in.Src, Admin: admin,
		Exts: in.Opts.exts(), Harness: in.harnessID(), Out: out}
	pf.Run()
	in.held.Reset() // the rows are no step's details: a failure names them
	in.systemd = pf.Systemd
	if in.systemd != nil && in.b != nil {
		in.b.UseSystemdVersion(*in.systemd)
	}
	return pf
}

func (in *Install) startLogging() error {
	dir := in.p.LogDir
	if in.Test {
		_ = in.S.FS.EnsureDir(dir, 0o750)
	} else if err := in.box().EnsureOwnedDir(dir, "root", in.logGroup(), 0o750); err != nil {
		return err
	}
	file := in.Opts.Log
	if file == "" {
		file = filepath.Join(dir, "install-"+in.S.Now().UTC().Format("20060102T150405Z")+".log")
	}
	if !filepath.IsAbs(file) {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		file = wd + "/" + file
	}
	// a directory that is there keeps its mode and owner (/tmp, the admin's home, /var/log)
	if parent := filepath.Dir(file); !dirIn(in.S.FS, parent) {
		if err := in.S.FS.EnsureDir(parent, 0o755); err != nil {
			return err
		}
	}
	// --log PATH never truncates through a link at its name
	w, err := in.S.FS.CreateWriter(file, 0o640)
	if err != nil {
		return fmt.Errorf("could not open the install log %s: %w", file, err)
	}
	if !in.Test {
		if g, ok := sys.LookupGroupID(in.ctx(), in.S.Runner, in.logGroup()); ok {
			if gid, err := strconv.Atoi(g); err == nil {
				if err := in.S.FS.Lchown(file, 0, gid); err != nil {
					return err
				}
			}
		}
	}
	if err := swapLink(in.S.FS, file, filepath.Join(dir, "latest.log")); err != nil {
		return err
	}
	in.pruneLogs(dir)
	in.logFile = file
	in.logStarted = true
	// the details said before it (the preflight's rows) open the log
	_, _ = w.Write(in.pre.Bytes())
	in.pre.Reset()
	in.log = w
	in.output()
	in.info("log: %s", file)
	return nil
}

func (in *Install) logGroup() string {
	if g := in.getenv("ABOX_LOG_GROUP"); g != "" {
		return g
	}
	if _, ok := sys.LookupGroupID(in.ctx(), in.S.Runner, "adm"); ok {
		return "adm"
	}
	return "root"
}

func (in *Install) pruneLogs(dir string) {
	entries, err := in.S.FS.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(name, "install-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		if info, err := e.Info(); err == nil && in.S.Now().Sub(info.ModTime()) > 31*24*time.Hour {
			_ = in.S.FS.Remove(filepath.Join(dir, name))
		}
	}
}

const credentialLimit = 64 << 10

// readGiven reads each --credential once, as root; an empty or unreadable one stops the install before any step.
func (in *Install) readGiven() error {
	for _, c := range in.Opts.Credentials {
		var r io.Reader = in.Stdin
		if c.Path != "-" {
			f, err := in.S.FS.Open(c.Path)
			if err != nil {
				return fmt.Errorf("--credential %s: %s is not readable", c.Name, c.Path)
			}
			defer func() { _ = f.Close() }()
			r = f
		}
		v, err := secret.FromReader(r, credentialLimit)
		if err != nil {
			return fmt.Errorf("--credential %s: could not read %s (at most %d KiB)", c.Name, c.Path, credentialLimit>>10)
		}
		trimmed := v.TrimNewlines()
		v.Destroy()
		if trimmed.Len() == 0 {
			return fmt.Errorf("--credential %s: %s is empty", c.Name, c.Path)
		}
		if in.given == nil {
			in.given = map[string]secret.Secret{}
		}
		in.given[c.Name] = trimmed
	}
	return nil
}

func (in *Install) forgetGiven() {
	for _, v := range in.given {
		v.Destroy()
	}
	in.given = nil
}

// checkGiven refuses, before anything runs, a --credential or --option no added extension declares, and an --option
// whose value has not its option's format: later it would stop the install after its configuration is written.
func (in *Install) checkGiven(cat ext.Catalog) error {
	adds := in.adds(cat)
	var declared []string
	for _, id := range adds {
		for name, c := range cat[id].Credentials {
			if c.Supplied {
				declared = append(declared, name)
			}
		}
	}
	slices.Sort(declared)
	for _, c := range in.Opts.Credentials {
		if slices.Contains(declared, c.Name) {
			continue
		}
		if id, ok := strings.CutPrefix(c.Name, "provider_"); ok && box.ValidProviderID(id) {
			continue
		}
		return fmt.Errorf("--credential %s: no extension that this install adds uses it. They use %s. A model provider's key is named provider_<id>",
			c.Name, strings.Join(declared, ", "))
	}
	for _, o := range in.Opts.Options {
		if !slices.Contains(adds, o.ID) {
			return fmt.Errorf("--option %s.%s: %s is not an extension this install adds (%s)", o.ID, o.Key, o.ID, strings.Join(adds, ", "))
		}
		opts := box.NewObject()
		if err := ext.SetOption(cat[o.ID], opts, o.Key, o.Value); err != nil {
			return fmt.Errorf("--option %s.%s: %v", o.ID, o.Key, err)
		}
		if p := ext.BadFormat(cat[o.ID], opts); p != nil {
			if p.Format == "model-ref" {
				return badModel("--option "+o.ID+"."+p.Key, fmt.Sprint(p.Value))
			}
			return fmt.Errorf("--option %s.%s: %v", o.ID, p.Key, p.Err)
		}
	}
	return nil
}

func (in *Install) removeBuild() error {
	in.Exe = filepath.Join(in.p.Bin, "abox")
	RemoveBootstrapBuild(in.S.FS, in.S.Getenv)
	return nil
}

func (in *Install) models() error {
	if h, err := in.harness(); err == nil && h.id == "" {
		return nil // no harness: no place for a model, so none is asked
	}
	return in.withCreds(func(c apply.CredCall) error {
		model, small, err := in.Creds.Models(c, in.seedModel, in.seedSmall, in.Opts.NonInteractive)
		if err != nil {
			return err
		}
		in.seedModel, in.seedSmall = model, small
		return nil
	})
}

// credentials seals each --credential, then acquires the rest. An extension's credentials not given here are its own
// to ask for: the box installs without them.
func (in *Install) credentials() error {
	o := apply.AcquireOptions{NonInteractive: in.Opts.NonInteractive}
	for _, c := range in.Opts.Credentials {
		stdin := in.given[c.Name].Reader() // the value, handed to the operation as its standard input
		if err := in.withCreds(func(call apply.CredCall) error {
			call.Exts = in.addedOptions()
			return in.Creds.Seal(call, c.Name, stdin)
		}); err != nil {
			return err
		}
		o.Given = append(o.Given, c.Name)
	}
	if err := in.withCreds(func(c apply.CredCall) error { return in.Creds.Acquire(c, o) }); err != nil {
		return err
	}
	return in.withCreds(in.Creds.Status)
}

// validate runs each installed extension's test op: a credential that does not pass is said and the install goes on (the daemon
// is paused).
func (in *Install) validate() error {
	cat, _ := apply.Catalog(in.session().FS, in.Src, in.p)
	s := in.session()
	for _, id := range cat.IDs() {
		if _, ok := cat[id].Ops["test"]; !ok || !in.extensionInstalled(id) {
			continue
		}
		cfg := apply.ProviderConfig(s.FS, in.getenv, in.p, nil, nil)
		options := ext.ConfiguredOptions(cat[id], cfg)
		if setup := engine.NotConnected(s.FS, in.p, cfg, id); setup != "" { // not a refusal: nothing to test yet
			fmt.Fprintf(in.details(), "extension %s: not connected yet. Run %s\n", id, setup)
			in.unready = append(in.unready, refusal{id: cmp.Or(cat[id].Name, id), seal: setup})
			continue
		}
		res, err := s.Runner.Run(in.ctx(), sys.Cmd{Name: filepath.Join(in.p.Bin, "abox"), Args: []string{"auth", "test", id},
			Stdout: s.Out, Stderr: s.Err, Timeout: sys.TimeoutTool})
		switch {
		case errors.Is(err, sys.ErrInterrupted) || in.stopped():
			return sys.ErrInterrupted
		case err == nil && res.OK():
			in.info("extension %s: its credentials pass the test. Run sudo abox auth test %s to test them again", id, id)
		default:
			// a detail: the step's line says it (validateSaid)
			fmt.Fprintf(in.details(), "%sextension %s: its credentials did not pass the test (above). If they are wrong, seal others (%s, or the extension's page), then run sudo abox auth test %s\n",
				warningMark, id, sealHint(cat[id], options), id)
			in.refused = append(in.refused, refusal{id: id, seal: sealShort(cat[id], options)})
		}
	}
	return in.validateRest()
}

func sealHint(m *ext.Manifest, options map[string]any) string {
	var cmds []string
	for _, c := range sealCommands(m, options) {
		cmds = append(cmds, "sudo abox "+c)
	}
	if len(cmds) == 0 {
		return "abox ext op " + m.ID
	}
	return strings.Join(cmds, " or ")
}

func (in *Install) extensionInstalled(id string) bool {
	m, err := box.LoadInstance(in.S.FS, in.p.Instance)
	if err != nil {
		return false
	}
	state, err := ext.StateOf(m)
	if err != nil {
		return false
	}
	inst, ok := state[id]
	return ok && inst.Status == ext.StatusInstalled
}
