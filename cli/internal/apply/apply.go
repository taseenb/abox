// Package apply holds the steps that bring a box to its configuration. It reaches the machine only through sys.
package apply

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext/hostcall"
	"github.com/taseenb/abox/cli/internal/testhooks"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Box is a facade over jobs sharing its session, paths and state (Config, Harness, Units, Creds), embedded so a
// caller reaches every job through the Box.
type Box struct {
	*Config
	*Harness
	*Units
	*Creds
	Ctx   context.Context
	S     sys.Session
	P     box.Paths
	Src   string
	Store *sys.Credstore
	Cat   *hostcall.Catalog
	// calls: CallExport's Host, answers kept in memory only (a render may carry option values: never on disk)
	calls *hostcall.Host
	// Instance is the instance manifest every apply record is written to.
	Instance *sys.InstanceFile
	// ProbeProgram is the binary a transient probe unit runs, at a path the unit can see.
	ProbeProgram         string
	RecordProbes         bool
	Owners               bool
	SeedModel, SeedSmall *string
	// LookupAccount: nil asks the passwd database; a test gives its sandbox's, so the host's own abox-agent never reaches it.
	LookupAccount box.AccountLookup
	agents        *box.AgentAccount
	dev           *box.DevAccount
	web           *box.WebAccount
	systemd       *int
	// harnessChoice: the installer's harness (UseHarness), which the units render with until a configuration is deployed
	harnessChoice *string
	// systemdCurrent: systemd has read every unit file this Box wrote. False at first, so a Box's first reload always runs.
	systemdCurrent bool
	// enabled: the units this Box enabled (true: --now) and has not since rewritten with other bytes.
	enabled map[string]bool
	// AdminSource: the harness's admin tree to deploy, "" for none
	AdminSource   string
	PromptsSource string
	planAdmin     *AdminSet
	// Extensions converges the configured extensions, after the harness's configuration and before the agent units are
	// rendered; ExtensionsPlan previews it. nil: no extensions.
	Extensions      func(cfg *box.Config) error
	ExtensionsPlan  func(cfg *box.Config) ([]ext.Change, []string)
	ExtensionsCheck func(cfg *box.Config) []string
	// Expect is the digest of the plan this apply follows; when set, a changed input is refused with ErrStale.
	Expect    string
	Restarted []string
	// Reloaded: the units this apply reloaded in place
	Reloaded []string
	// Deferred: the units whose restart waits for the runs in flight (an owed restart)
	Deferred []string
	Backup   string
	Started  bool
	// ServerOwed: the convergence changed what the server runs without changing its inputs (a plugin runtime swapped
	// under a listed folder, an MCP server's files changed under a file it reads at start): the apply restarts the unit
	// holding the plugins.
	ServerOwed bool
	// HarnessesOwed: the other harnesses' units the convergence owes a restart the same way (an MCP server each holds)
	HarnessesOwed []string
}

func (b *Box) Agents() box.AgentAccount {
	if b.agents == nil {
		lookup := b.LookupAccount
		if lookup == nil {
			lookup = func(name string) (box.Account, bool) { return sys.LookupAccount(b.ctx(), b.S.Runner, name) }
		}
		a := box.AgentAccountOf(b.P, b.S.Getenv, lookup)
		b.agents = &a
	}
	return *b.agents
}

func (b *Box) Web() box.WebAccount {
	if b.web == nil {
		lookup := b.LookupAccount
		if lookup == nil {
			lookup = func(name string) (box.Account, bool) { return sys.LookupAccount(b.ctx(), b.S.Runner, name) }
		}
		w := box.WebAccountOf(b.P, b.S.Getenv, lookup)
		b.web = &w
	}
	return *b.web
}

func (b *Box) serviceUID() string {
	lookup := b.LookupAccount
	if lookup == nil {
		lookup = func(name string) (box.Account, bool) { return sys.LookupAccount(b.ctx(), b.S.Runner, name) }
	}
	if a, ok := lookup(b.P.User); ok {
		return a.UID
	}
	return ""
}

// UseAgents and UseWeb give the Box the accounts its caller ensured (the installer), never looked up again.
func (b *Box) UseAgents(a box.AgentAccount) { b.agents = &a }

func (b *Box) UseWeb(w box.WebAccount) { b.web = &w }

// UseHarness gives the Box the harness the installer chose ("" none): before the deployed configuration names one, the
// units it renders (agentd's, the web's) are that harness's, so the configuration's deploy does not rewrite them.
func (b *Box) UseHarness(id string) { b.harnessChoice = &id }

// Rebase gives a Box its holder's current session and paths (the installer's log writer and service account change
// during its run), keeping what the Box remembers.
func (b *Box) Rebase(s sys.Session, p box.Paths) {
	b.S, b.P = s, p
	b.Store.Runner, b.Store.FS, b.Store.Getenv, b.Store.Paths, b.Store.Err = s.Runner, s.FS, s.Getenv, p, s.Err
	b.Cat.Runner, b.Cat.FS, b.Cat.Getenv = s.Runner, s.FS, s.Getenv
}

func New(ctx context.Context, s sys.Session, p box.Paths, root bool) *Box {
	owners := root && !testhooks.Test(s.Getenv)
	src := testhooks.Getenv(s.Getenv, "ABOX_SRC")
	if src == "" {
		src = p.Tree
	}
	inst := &sys.InstanceFile{FS: s.FS, Path: p.Instance, Owners: owners}
	b := &Box{
		Ctx:      ctx,
		S:        s,
		P:        p,
		Src:      src,
		Owners:   owners,
		Instance: inst,
		Store: &sys.Credstore{Ctx: ctx, Runner: s.Runner, FS: s.FS, Getenv: s.Getenv, Paths: p, Err: s.Err, Root: owners,
			Manifest: inst},
		Cat: hostcall.New(ctx, s, p, src),
	}
	// the offline catalog's answers are kept across commands for root beside the export names (status asks it)
	b.Cat.ExportsDir = HostcallExportsDir(p)
	b.Cat.Harness = b.catalogHarness
	b.jobs()
	return b
}

func (b *Box) jobs() {
	b.Config, b.Harness, b.Units, b.Creds = &Config{b}, &Harness{b}, &Units{b}, &Creds{b}
}

// Clone copies the Box with jobs on the copy; never copy a Box by value (its jobs would keep working on the original).
// The store, catalog, account caches and enabled units are copied too.
func (b *Box) Clone() *Box {
	c := *b
	if b.Store != nil {
		c.Store = b.Store.Clone()
	}
	if b.Cat != nil {
		c.Cat = b.Cat.Clone()
		c.Cat.Harness = c.catalogHarness // the clone's paths, not the original's
	}
	if b.calls != nil {
		c.calls = b.calls.Clone()
	}
	c.agents, c.web, c.systemd = clonePtr(b.agents), clonePtr(b.web), clonePtr(b.systemd)
	c.enabled = maps.Clone(b.enabled)
	c.jobs()
	return &c
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// Config is the configuration job: reads, plan, prompts, deploy.
type Config struct{ *Box }

// Harness is the harness job: its rendered config folder, the admin layer, the extensions' plugins.
type Harness struct{ *Box }

// Units is the units job: core units and inputs, unit files, owed restarts, agentd's reloads.
type Units struct{ *Box }

// Creds is the credentials job: a new value staged, probed and committed.
type Creds struct{ *Box }

func (b *Box) ctx() context.Context {
	if b.Ctx != nil {
		return b.Ctx
	}
	return context.Background()
}

// Info is a long line for the admin: on the output, or its details when the command shows steps (sys.DetailsOf).
func (b *Box) Info(format string, args ...any) {
	fmt.Fprintf(sys.DetailsOf(b.S.Out), "   %s\n", fmt.Sprintf(format, args...))
}

func (b *Box) Warn(format string, args ...any) {
	fmt.Fprintf(b.S.Err, "abox: warning: %s\n", fmt.Sprintf(format, args...))
}

// ConfigAt reads the configuration at path; false, with an empty one, when it is missing, not a regular file or not a
// JSON object. Keys Validate refuses for their type read as absent.
func ConfigAt(files sys.FS, path string) (*box.Config, bool) {
	if info, err := files.Stat(path); err != nil || !info.Mode().IsRegular() {
		return box.ConfigFrom(nil), false
	}
	data, err := files.ReadFile(path)
	if err != nil {
		return box.ConfigFrom(nil), false
	}
	doc, err := box.ParseDoc(data)
	if _, isObject := doc.(*box.Object); err != nil || !isObject {
		return box.ConfigFrom(nil), false
	}
	return box.ConfigFrom(doc), true
}

// ReadConfig is ConfigAt, empty when missing.
func ReadConfig(files sys.FS, path string) *box.Config {
	c, _ := ConfigAt(files, path)
	return c
}

// ProviderConfig: the deployed configuration, else the admin's, else the installer's seed, its models read under the
// default harness (a view before any configuration exists, never written; the installer's Box reads them under its
// choice).
func ProviderConfig(files sys.FS, getenv func(string) string, p box.Paths, seedModel, seedSmall *string) *box.Config {
	return providerConfig(files, getenv, p, seedModel, seedSmall, box.DefaultHarness())
}

func providerConfig(files sys.FS, getenv func(string) string, p box.Paths, seedModel, seedSmall *string, harness string) *box.Config {
	paths := []string{p.ConfigDeployed}
	if home := getenv("ABOX_ADMIN_HOME"); home != "" {
		paths = append(paths, box.AdminConfigPath(home))
	}
	for _, f := range paths {
		if c, ok := ConfigAt(files, f); ok {
			return c
		}
	}
	var model, small string
	if seedModel != nil {
		model = *seedModel
	}
	if seedSmall != nil {
		small = *seedSmall
	}
	return box.ConfigFrom(box.SeededConfig(testhooks.Getenv(getenv, "ABOX_SEED_CONFIG"), model, small, harness))
}

func (b *Box) ProviderConfig() *box.Config {
	harness := box.DefaultHarness()
	if b.harnessChoice != nil {
		harness = *b.harnessChoice
	}
	return providerConfig(b.S.FS, b.S.Getenv, b.P, b.SeedModel, b.SeedSmall, harness)
}

func (b *Box) Keys() box.Keys { return box.Keys{Has: b.Store.Has} }

// Record edits the instance manifest: no manifest is no change, an unreadable one an error.
func (b *Box) Record(change func(in *box.Instance) error) error {
	return b.Instance.Edit(change)
}

func (b *Box) WriteRoot(path string, data []byte, mode fs.FileMode) error {
	if info, err := b.S.FS.Stat(filepath.Dir(path)); err != nil || !info.IsDir() {
		return fmt.Errorf("the parent folder of %s is missing. Apply the manifest first", path)
	}
	uid, gid := -1, -1
	if b.Owners {
		uid, gid = 0, 0
	}
	// a unit's file, or a drop-in for one (UNIT.d/NAME.conf): systemd reads it on the next reload
	if dir := filepath.Dir(path); dir == filepath.Clean(b.P.Systemd) || filepath.Dir(dir) == filepath.Clean(b.P.Systemd) && strings.HasSuffix(dir, ".d") {
		if old, err := b.S.FS.ReadFile(path); err != nil || !bytes.Equal(old, data) {
			b.systemdCurrent = false
			delete(b.enabled, filepath.Base(path))
		}
	}
	if err := b.S.FS.WriteFileAs(path, data, mode, uid, gid); err != nil {
		return fmt.Errorf("could not install %s: %w", path, err)
	}
	return nil
}

// ReloadSystemd runs daemon-reload unless systemd has read every unit file this Box wrote since its last one.
func (b *Box) ReloadSystemd() error {
	if b.systemdCurrent {
		return nil
	}
	if err := sys.Systemctl(b.ctx(), b.S.Runner, "daemon-reload"); err != nil {
		return err
	}
	b.systemdCurrent = true
	return nil
}

// Enable runs systemctl enable [--now] unit unless this Box already did and has not rewritten the unit file since; a
// unit that starts on use (its socket's) is never enabled.
func (b *Box) Enable(unit string, now bool) error {
	if was, ok := b.enabled[unit]; ok && (was || !now) || b.startsOnUse(unit) {
		return nil
	}
	args := []string{"enable", unit}
	if now {
		args = []string{"enable", "--now", unit}
	}
	if err := sys.Systemctl(b.ctx(), b.S.Runner, args...); err != nil {
		return err
	}
	if b.enabled == nil {
		b.enabled = map[string]bool{}
	}
	b.enabled[unit] = now
	return nil
}

// Disable runs systemctl disable --now units (a failure is a warning); the next Enable of each runs again.
func (b *Box) Disable(units ...string) {
	for _, u := range units {
		delete(b.enabled, u)
	}
	sys.SystemctlWarn(b.ctx(), b.S.Runner, b.Warn, append([]string{"disable", "--now"}, units...)...)
}

func (b *Box) remove(path string) {
	if err := b.S.FS.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		b.Warn("could not remove %s: %v", path, err)
	}
}

// SourceTree is the tree bin/abox names (ABOX_SRC, the bootstrap's), else the box's: read, never written from.
func SourceTree(getenv func(string) string, p box.Paths) string {
	if src := getenv("ABOX_SRC"); src != "" {
		return src
	}
	return p.Tree
}
