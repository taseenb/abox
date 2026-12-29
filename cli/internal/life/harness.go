package life

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/hostpkg"
	"github.com/taseenb/abox/cli/internal/sys"
)

// harnessState: --harness, else the release's default; id "" with --harness none.
type harnessState struct {
	id  string
	m   *ext.Manifest
	def string // the release's default (install.json's), for the quiet closing's none line
	// fellBack: no --harness, no question answered and no harness on the box: the install took def
	fellBack bool
	// harnesses: the catalog's harnesses, which the doctor's no-harness warning names too (ext.NoHarness)
	harnesses []string
}

// said: the closing's Harness line. With none, the doctor only warns, so the line names what starts work: adding one
// of the catalog's harnesses.
func (h *harnessState) said() string {
	if h == nil || h.id == "" {
		return "none (no work starts until you add one: " + ext.AddCommand(h.addable()) + ")"
	}
	return h.m.Name + " (the extension " + h.id + ")"
}

// addable: the harnesses a box with none may add, the catalog's (the release's default when it names none).
func (h *harnessState) addable() []string {
	if h == nil {
		return nil
	}
	if len(h.harnesses) == 0 && h.def != "" {
		return []string{h.def}
	}
	return h.harnesses
}

// chosenFor: the closing's line when the install took the fallback (no --harness and no terminal to ask on): the
// harness it added and how to add the others; "" otherwise.
func (h *harnessState) chosenFor() string {
	if h == nil || !h.fellBack {
		return ""
	}
	others := slices.DeleteFunc(slices.Clone(h.harnesses), func(id string) bool { return id == h.id })
	if len(others) == 0 {
		return ""
	}
	return fmt.Sprintf("No harness was chosen, so the install added %s. Add another with %s\n", h.m.Name, ext.AddCommand(others))
}

// managed: the closing's line for the admin's own harness files, "" for another harness or none.
func (h *harnessState) managed(etc string) string {
	if h == nil || !ext.ServesPort(h.m) {
		return ""
	}
	return "  Managed:  " + filepath.Join(etc, h.id) + " (root-owned " + h.m.Name + " config)\n"
}

func (in *Install) harness() (*harnessState, error) {
	if in.hs != nil {
		return in.hs, nil
	}
	cat, problems := apply.Catalog(in.S.FS, in.Src, in.p)
	if problems != nil {
		return nil, fmt.Errorf("the extension catalog has problems: %s", strings.Join(problems, "; "))
	}
	installs, problems := apply.Installs(in.S.FS, in.Src, cat)
	if problems != nil {
		return nil, fmt.Errorf("the installer's choices have problems: %s", strings.Join(problems, "; "))
	}
	id := in.Opts.Harness
	fellBack := false
	switch {
	case id == ext.HarnessNone:
		id = ""
	case id == "" && in.boxHarness(cat) != "":
		// a box that runs one (an upgrade, a reinstall) keeps it, also one that the installer does not offer
		id = in.boxHarness(cat)
	case id == "" && in.configured():
		// its admin chose none, removed the last one, or runs one that this release does not have
	case id == "":
		id, fellBack = installs.DefaultHarness(), true
	case !slices.Contains(installs.Harnesses(), id):
		return nil, fmt.Errorf("--harness %s: not one of the release's harnesses (%s, or %s)", id,
			strings.Join(installs.Harnesses(), ", "), ext.HarnessNone)
	}
	for _, other := range in.Opts.Harnesses {
		if !slices.Contains(installs.Harnesses(), other) {
			return nil, fmt.Errorf("--harness %s: %s is not one of the release's harnesses (%s)", in.Opts.Harness+","+
				strings.Join(in.Opts.Harnesses, ","), other, strings.Join(installs.Harnesses(), ", "))
		}
	}
	in.hs = &harnessState{id: id, m: cat[id], def: installs.DefaultHarness(), harnesses: cat.ProvidersOf(ext.HarnessContract),
		fellBack: fellBack && id != ""}
	return in.hs, nil
}

// modelNeedsHarness refuses --model and --small-model with --harness none before anything changes: a model is the
// harness's option, and with no harness it has no place. It names the release's harnesses.
func (in *Install) modelNeedsHarness() error {
	o := in.Opts
	if o.Harness != ext.HarnessNone {
		return nil
	}
	for _, f := range []struct{ name, value string }{{"--model", o.Model}, {"--small-model", o.SmallModel}} {
		if f.value == "" {
			continue
		}
		ids := box.HarnessIDs()
		if cat, _ := apply.Catalog(in.session().FS, in.Src, in.p); len(cat) > 0 {
			if installs, problems := apply.Installs(in.session().FS, in.Src, cat); problems == nil {
				ids = installs.Harnesses()
			}
		}
		return fmt.Errorf("%s: no harness is installed with --harness none, so no model can be set. Add one first with --harness %s",
			f.name, strings.Join(ids, " or --harness "))
	}
	return nil
}

// boxHarness: the default harness of the box's configuration, one of cat's: the deployed copy's (an upgrade, a
// repair), else the admin's own that an uninstall kept (a reinstall: no release default is added beside it); "" none.
func (in *Install) boxHarness(cat ext.Catalog) string {
	for _, path := range []string{in.p.ConfigDeployed, in.keptAdminConfig()} {
		if path == "" {
			continue
		}
		if c, ok := apply.ConfigAt(in.S.FS, path); ok && slices.Contains(cat.Harnesses(), c.Harness) {
			return c.Harness
		}
	}
	return ""
}

// configured: the box has a deployed configuration, which says what it runs: an upgrade adds no harness to it.
func (in *Install) configured() bool {
	_, ok := apply.ConfigAt(in.S.FS, in.p.ConfigDeployed)
	return ok
}

// keptAdminConfig: the admin's ~/.abox/config.json once the admin's home is known; "" before.
func (in *Install) keptAdminConfig() string {
	if in.adminHome == "" {
		return ""
	}
	return box.AdminConfigPath(in.adminHome)
}

func (in *Install) harnessID() string {
	if h, err := in.harness(); err == nil {
		return h.id
	}
	return ""
}

// harnessPackages fetches the harness's pinned npm packages with the tool tree: the catalog asks its binary before any
// service runs.
func (in *Install) harnessPackages(k *hostpkg.Packages) error {
	h, err := in.harness()
	if err != nil || h.id == "" || h.m.Packages == nil || len(h.m.Packages.Npm) == 0 {
		return err
	}
	arch := in.dpkgArch()
	for _, n := range h.m.Packages.Npm {
		name, integrity, ok := n.For(arch)
		if !ok {
			return fmt.Errorf("the harness %s: %s has no build for this box (%s)", h.id, n.Name, arch)
		}
		if _, err := k.Npm(hostpkg.NpmPin{Name: name, Version: n.Version, Integrity: integrity,
			To: filepath.Join(in.p.Root, n.Dir())}); err != nil {
			return err
		}
	}
	return nil
}

func (in *Install) dpkgArch() string {
	res, err := in.S.Runner.Run(in.ctx(), sys.Cmd{Name: "dpkg", Args: []string{"--print-architecture"}, Timeout: sys.TimeoutQuick})
	if arch := ""; err == nil && res.OK() {
		if arch = strings.TrimSpace(string(res.Stdout)); arch != "" {
			return arch
		}
	}
	if in.Test {
		return "amd64"
	}
	return ""
}

// keysBeside asks for the keys of the harnesses beside the default in file, the admin's configuration.
func (in *Install) keysBeside(file string) error {
	return in.withCreds(func(c apply.CredCall) error {
		return in.Creds.Acquire(c, apply.AcquireOptions{NonInteractive: in.Opts.NonInteractive, Beside: file})
	})
}

// validateRest: each harness's default model and its key, or the harness's own sign-in (the installer's last check).
// With no harness there is no place for a model: the closing line names the harness to add, so nothing is said here.
func (in *Install) validateRest() error {
	b := in.box()
	cfg := b.ProviderConfig()
	id := cfg.DefaultProviderID()
	said := "" // the provider whose missing key the default's own line names: none with a key or a sign-in
	if id != "" && !(box.ValidProviderID(id) && b.Keys().HasKey(id)) && !cfg.SignIn(id) {
		said = id
	}
	for _, other := range cfg.HeldHarnesses() {
		if other != cfg.Harness {
			in.validateBeside(b, cfg.ForHarness(other), said)
		}
	}
	switch {
	case cfg.Harness == "":
	case id == "":
		in.warn("no model is configured, so no work starts. Set one with sudo abox model set default <provider/model>")
	case box.ValidProviderID(id) && b.Keys().HasKey(id):
		in.info("model key present")
	case cfg.SignIn(id):
		in.info("the harness runs its models on its own sign-in. Check it with abox %s", box.SigninStatusVerb(cfg.Harness))
	default:
		in.warn("the default model's provider %s has no key, so no work starts. Add one with sudo abox provider login %s", id, id)
	}
	return nil
}

// validateBeside: validateRest for a harness beside the default, whose configuration is hc; said: the provider
// whose missing key the default's own line names ("" none).
func (in *Install) validateBeside(b *apply.Box, hc *box.Config, said string) {
	name := hc.Harness
	if m := apply.HarnessManifest(in.S.FS, in.p, hc.Harness); m != nil && m.Name != "" {
		name = m.Name
	}
	switch id := hc.DefaultProviderID(); {
	case id == "":
		in.warn("%s has no model, so it runs nothing. Set one with sudo abox model set --harness %s default <provider/model>", name, hc.Harness)
	case box.ValidProviderID(id) && b.Keys().HasKey(id):
		in.info("%s: model key present", name)
	case hc.SignIn(id):
		in.info("%s runs its models on its own sign-in. Check it with abox %s", name, box.SigninStatusVerb(hc.Harness))
	case id != said:
		in.warn("%s's default model's provider %s has no key, so its runs do not start. Add one with sudo abox provider login %s", name, id, id)
	}
}
