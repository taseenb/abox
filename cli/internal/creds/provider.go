package creds

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/render"
)

type Provider struct {
	ID         string `json:"id"`
	Credential string `json:"credential"`
	Sealed     bool   `json:"sealed"`
	// SignIn: no key is sealed and the harness runs the provider on its own sign-in, with no extension's model on it
	// (doctor's rule): no key is missing
	SignIn   bool     `json:"sign_in,omitempty"`
	Users    []string `json:"users"`     // default model, small model, role NAME, an extension's name
	EnvNames []string `json:"env_names"` // what the server exports the key under; empty: not usable with one key
}

type ProviderList struct {
	Providers []Provider `json:"providers"`
	// harness: the box's harness's name, whose catalog names the variables; "" with several, each with its own catalog
	harness string
	several bool
}

func (l *ProviderList) Human(w io.Writer, _ *render.Renderer) {
	catalog := "the harness's catalog"
	switch {
	case l.several:
		catalog = "its harness's catalog"
	case l.harness != "":
		catalog = "the " + l.harness + " catalog"
	}
	fmt.Fprintf(w, "Model providers (each has one sealed API key; %s names its variable):\n", catalog)
	if len(l.Providers) == 0 {
		fmt.Fprintln(w, "  none: no model is configured and no key is sealed")
		fmt.Fprintf(w, "  %s\n", noModelHint)
		return
	}
	for _, p := range l.Providers {
		state := "key MISSING"
		switch {
		case p.Sealed:
			state = "key sealed"
		case p.SignIn:
			state = "sign-in"
		}
		users := strings.Join(p.Users, ", ")
		if users == "" {
			users = "not used by a model"
		}
		names := strings.Join(p.EnvNames, ",")
		if names == "" {
			names = "not usable with one key"
		}
		fmt.Fprintf(w, "  %-22s %-12s %-38s (%s)\n", p.ID, state, users, names)
		if !p.Sealed && !p.SignIn {
			fmt.Fprintf(w, "  %-22s %s\n", "", "Run sudo abox provider login "+p.ID+" to add its key")
		}
	}
}

// users: what runs on provider id's key: cfg's models, then each installed extension whose model runs on it, by name.
func (w *World) users(cfg *box.Config, id string, uses []apply.ModelUse) []string {
	users := []string{}
	if u := cfg.ProviderUsers(id); u != "" {
		users = strings.Split(u, ", ")
	}
	return append(users, apply.ModelUsers(uses, id)...)
}

func (w *World) extModels(cfg *box.Config) []apply.ModelUse {
	return w.ab.InstalledModels(cfg, w.ab.Cat)
}

func (w *World) Providers() *ProviderList {
	uses := w.extModels(w.boxConfig())
	keys := w.keys()
	ids := w.modelProviders(uses)
	for _, cred := range w.store.Sealed() {
		if id := keys.CredProvider(cred); id != "" {
			ids = append(ids, id)
		}
	}
	l := &ProviderList{Providers: []Provider{}}
	if l.several = len(w.views()) > 1; !l.several {
		if m := apply.ActiveHarnessManifest(w.e.FS, w.p); m != nil {
			l.harness = m.Name
		}
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		cred := keys.CredName(id)
		sealed := keys.Has(cred)
		users, signIn := w.usersOf(id, uses)
		l.Providers = append(l.Providers, Provider{ID: id, Credential: cred, Sealed: sealed, SignIn: !sealed && signIn, Users: users,
			EnvNames: w.envNames(id)})
	}
	return l
}

// probeArgs: the test of provider id's key at the first endpoint a harness calls it at, on the models that go there: that
// harness's, and another's only at the same endpoint. models: the configuration that `model set` just edited, for its
// harness alone (nil: the box's). nil: no harness calls it at an API abox can test.
func (w *World) probeArgs(models *box.Config, id, cred string) []string {
	views := w.viewsFor(id)
	if models != nil {
		own := w.views()[0]
		views = []view{{own.id, models, own.cat}}
	}
	base, ids := "", []string{}
	for _, v := range views {
		at := v.endpoint(id)
		if at == "" || base != "" && at != base {
			continue
		}
		base = at
		for _, m := range v.cfg.ProviderModelIDs(id) {
			if !slices.Contains(ids, m) {
				ids = append(ids, m)
			}
		}
	}
	if base == "" {
		return nil
	}
	args := []string{"llm", "--credential", cred, "--base-url", base}
	for _, m := range ids {
		args = append(args, "--model", m)
	}
	return args
}

func (w *World) testProviders(only string) (bool, error) {
	var ids []string
	if only != "" {
		if !box.ValidProviderID(only) {
			return false, fmt.Errorf("'%s' is not a provider id", only)
		}
		ids = []string{only}
	} else {
		ids = w.modelProviders(w.extModels(w.boxConfig()))
	}
	if len(ids) == 0 {
		w.info("no model is configured, so there is no provider key to test. %s", noModelHint)
		if w.e.Progress != nil {
			w.e.Progress.Warn("no model is configured, so there is no provider key to test. " + noModelHint)
		}
		return true, nil
	}
	ok := true
	for _, id := range ids {
		keys := w.keys()
		if !keys.HasKey(id) {
			w.warn("provider %s has no sealed key. Run sudo abox provider login %s", id, id)
			if only != "" {
				ok = false
			}
			continue
		}
		cred := keys.CredName(id)
		args := w.probeArgs(nil, id, cred)
		if args == nil {
			w.ab.SetUntestable(cred, "abox cannot test this provider's API. It is checked when a model runs")
			w.info("provider %s: the key is sealed. abox cannot test this provider's API, so the key is first checked when a model runs", id)
			if w.e.Progress != nil {
				w.e.Progress.Warn(id + "'s key is sealed. abox cannot test its API, so the key is first checked when a model runs")
			}
			continue
		}
		passed := w.e.Step("Testing "+id+"'s key", func() (bool, string) {
			if !w.probe(cred, w.store.File(cred), nil, args...) {
				return false, id + "'s key failed its test" + w.probeNote(cred, ": ")
			}
			if w.untested(cred) {
				return true, id + "'s key is sealed, not tested"
			}
			return true, id + "'s key works"
		})
		if !passed {
			ok = false
		} else if w.untested(cred) && w.e.Progress != nil {
			w.e.Progress.Warn(w.probeNote(cred, "") + ". Choose a model of " + id + ", then run sudo abox provider test " + id)
		} else if note := w.probeNote(cred, ""); note != "" && w.e.Progress != nil {
			// a key that works with a warning: no balance for this model
			w.e.Progress.Warn(strings.TrimSuffix(note, ".") + ". Run sudo abox provider test " + id + " to test it again")
		}
	}
	return ok, nil
}

// probeNote: the last probe's note on credential name after sep ("" when none).
func (w *World) probeNote(name, sep string) string {
	if r, ok := w.LastProbe(name); ok && r.Note != "" {
		return sep + r.Note
	}
	return ""
}

func (w *World) TestProviders(only string) (bool, error) { return w.testProviders(only) }

type loginOptions struct {
	secretFile string
	test       bool
	// models: the configuration the key is tested on (`model set` passes the admin's); nil: the box's
	models *box.Config
}

func (w *World) Login(id, secretFile string, test bool) error {
	return w.login(id, loginOptions{secretFile: secretFile, test: test})
}

func hasBlock(cfg *box.Config, id string) bool {
	for _, p := range cfg.Providers {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (w *World) login(id string, o loginOptions) error {
	if !box.ValidProviderID(id) {
		return fmt.Errorf("'%s' is not a provider id. A provider id uses lower-case letters, digits, '.' and '-'", id)
	}
	// a harness's own catalog says which providers it runs
	runs, err := w.runnable(id)
	if err != nil {
		return err
	}
	keys := w.keys()
	cred := keys.CredName(id)
	hadKey := keys.Has(cred)
	if err := w.load(o.secretFile); err != nil {
		return err
	}
	defer w.forget()
	aliases := []string{"provider_" + id}
	var probe []string
	if o.test {
		probe = w.probeArgs(o.models, id, cred)
	}
	switch {
	case probe != nil && hadKey:
		ok, err := w.replace(id, cred, "rotated", aliases, nil, probe...)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the new key for provider %s failed its test. The previous key is still active", id)
		}
	case probe != nil:
		ok, err := w.replace(id, cred, "sealed", aliases, nil, probe...)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the key for provider %s failed its test, so nothing was sealed", id)
		}
	default:
		if o.test {
			w.info("abox cannot test provider %s's API, so the key is stored without a test", id)
		} else {
			w.info("--no-test: the key is stored without a test")
		}
		if err := w.setUntested(cred, aliases); err != nil {
			return err
		}
		if w.e.Progress != nil && o.test {
			w.e.Progress.Say(id + "'s key is sealed. abox cannot test its API")
		} else if w.e.Progress != nil {
			w.e.Progress.Say(id + "'s key sealed, not tested")
		}
		// the last probe was the previous key's
		if o.test {
			w.ab.SetUntestable(cred, "abox cannot test this provider's API. It is checked when a model runs")
		} else {
			w.ab.ForgetProbe(cred)
		}
	}
	w.forget()
	w.reload(id, hadKey, w.modelHint(runs.id))
	w.info("provider %s: key sealed (%s)", id, cred)
	return nil
}

// reload: a replaced key also restarts the harness server and agentd, which read keys only at start. hint: how to set a
// model, said when no harness's model uses the provider.
func (w *World) reload(id string, hadKey bool, hint string) {
	cfg := w.boxConfig()
	used := referencedByAny(cfg, id) || len(apply.ModelUsers(w.extModels(cfg), id)) > 0
	if !used {
		// the admin's configuration may name the provider before it is deployed (`model set` just edited it)
		if a, err := w.e.Admin(w.ctx, w.p); err == nil {
			if admin, ok := apply.ConfigAt(w.e.FS, a.File); ok {
				used = referencedByAny(admin, id)
			}
		}
	}
	if !used {
		w.info("provider %s has a key, but no model uses it yet. %s", id, hint)
		if w.e.Progress != nil {
			w.e.Progress.Warn("no model uses " + id + " yet. " + hint)
		}
		return
	}
	if !w.unitInstalled("abox-agentd.service") {
		w.info("the services are not installed yet. The installer will use the key")
		return
	}
	// the key's ciphertext is a credentials input of both units (ext.CoreUnits): the apply restarts them (or owes the
	// server a restart) when their records say what they started with; without a record it compares with its own start,
	// which already holds the key, so they restart here
	before := w.coreBox()
	harness := apply.HarnessUnitAt(before.S.FS, before.P)
	recorded := (harness == "" || before.CoreUnitRecorded(harness)) && before.CoreUnitRecorded("abox-agentd.service")
	if !w.applyConfig() {
		return
	}
	if hadKey && !recorded {
		w.restartForKey(id)
	}
}

// coreBox: the apply's box with the last config sync's paths.
func (w *World) coreBox() *apply.Box {
	b := w.ab.Clone()
	if w.applyPaths != nil {
		b.P = *w.applyPaths
	}
	return b
}

// restartForKey: the server and agentd read keys only at start; units without a record restart here (and are recorded).
// With runs in flight the server's restart is owed (apply.Box.RestartOwedUnits); the old key serves them meanwhile.
func (w *World) restartForKey(id string) {
	b := w.coreBox()
	if n := b.RunsInFlightNow(); n > 0 {
		err := b.OweServerRestart("provider " + id + "'s new key")
		if err == nil {
			w.info("%s", apply.ServerRestartWaits(n))
			return
		}
		w.warn("could not record that the harness server needs a restart (%v). Restarting it now", err)
	}
	harness, port := apply.HarnessUnitAt(b.S.FS, b.P), apply.HarnessServesPort(w.e.FS, b.P)
	switch {
	case harness == "":
		w.info("restarting agentd to load the new key")
	case port:
		w.info("restarting the harness server and agentd to load the new key")
	default:
		w.info("restarting %s and agentd to load the new key", harness)
	}
	if harness != "" {
		if w.restart(harness) {
			b.RecordCoreUnit(harness)
		}
		// a harness that serves the box's port is waited for; another has none
		if port && !w.waitForServer() {
			w.warn("%s is not listening on port %d. Run sudo abox doctor", harness, w.p.HarnessPort)
		}
		b.ForgetOwed(apply.OwedUnit{Unit: harness})
	}
	if w.restart("abox-agentd.service") {
		b.RecordCoreUnit("abox-agentd.service")
	}
}

func (w *World) Logout(id string) error {
	if !box.ValidProviderID(id) {
		return fmt.Errorf("'%s' is not a provider id", id)
	}
	cfg := w.config()
	keys := w.keys()
	cred := keys.CredName(id)
	if !keys.Has(cred) {
		return fmt.Errorf("provider %s has no sealed key", id)
	}
	// every harness of the configuration runs its models on the key, but a subscription harness (id its subscription's
	// provider), which runs them on its own sign-in once the key is gone, default or not
	users, signIns := []string{}, []string{}
	for _, h := range cfg.HeldHarnesses() {
		u := cfg.ForHarness(h).ProviderUsers(id)
		if u == "" {
			continue
		}
		if box.Harnesses().SubscriptionOf(h) != id {
			users = append(users, harnessUsers(cfg, h, u)...)
			continue
		}
		signIns = append(signIns, h)
	}
	users = append(users, apply.ModelUsers(w.extModels(cfg), id)...)
	if len(users) > 0 {
		return fmt.Errorf("provider %s is still used by %s. Point those models at another provider first. Run sudo abox model set default|small|abox <provider/model>", id, strings.Join(users, ", "))
	}
	if err := w.store.Remove(cred); err != nil {
		return err
	}
	w.ab.ForgetProbe(cred)
	w.info("provider %s: key removed (%s)", id, cred)
	if w.e.Progress != nil {
		w.e.Progress.Say(id + "'s key removed (" + cred + ")")
	}
	for _, h := range signIns {
		w.info("%s's runs now use its own sign-in. Run sudo abox %s to check it", h, box.SigninStatusVerb(h))
		if w.e.Progress != nil {
			w.e.Progress.Warn(h + "'s runs now use its own sign-in. Run sudo abox " + box.SigninStatusVerb(h) + " to check it")
		}
	}
	if len(signIns) > 0 {
		// its unit loads the sealed keys: rendered again without this one
		w.applyConfig()
	}
	return nil
}

// harnessUsers: harness h's uses u (ProviderUsers' list), the default's as they are, another's named by its id.
func harnessUsers(cfg *box.Config, h, u string) []string {
	uses := strings.Split(u, ", ")
	if h == cfg.Harness {
		return uses
	}
	for i := range uses {
		uses[i] = h + "'s " + uses[i]
	}
	return uses
}
