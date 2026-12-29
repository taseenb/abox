package creds

import (
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
)

// view: the box's configuration as one of its harnesses reads it, with that harness's catalog.
type view struct {
	id  string
	cfg *box.Config
	cat box.Catalog
}

// views: what the provider verbs look at, since a provider's key serves every harness: each harness the configuration
// holds, the default first; after ForHarness, that one only. A box with no harness has one view, its extensions'.
func (w *World) views() []view {
	cfg := w.boxConfig()
	if w.harness != "" {
		return []view{{w.harness, cfg.ForHarness(w.harness), w.cat()}}
	}
	out := []view{{cfg.Harness, cfg, w.ab.CatalogOf("")}}
	for _, h := range cfg.HeldHarnesses() {
		if h != cfg.Harness {
			out = append(out, view{h, cfg.ForHarness(h), w.ab.CatalogOf(h)})
		}
	}
	return out
}

// viewsFor: views, those whose models run on provider id first: their catalog says how its key is read and tested.
func (w *World) viewsFor(id string) []view {
	var used, rest []view
	for _, v := range w.views() {
		if v.cfg.ProviderUsers(id) != "" {
			used = append(used, v)
		} else {
			rest = append(rest, v)
		}
	}
	return append(used, rest...)
}

// endpoint: where the view's harness calls provider id, when abox can test a key there; "" otherwise. A harness calls its
// subscription's provider at that provider's own API: the baseURL of the admin's providers block is not for it.
func (v view) endpoint(id string) string {
	cfg := v.cfg
	if v.cfg.SignIn(id) {
		cfg = &box.Config{}
	}
	if !box.ProbeStyleOpenAI(cfg, v.cat, id) {
		return ""
	}
	base, _ := box.Endpoint(cfg, v.cat, id)
	return base
}

// runnable: the view that can run provider id on one sealed key; the refusal when none can, one that knows the
// provider before one that does not.
func (w *World) runnable(id string) (view, error) {
	var refused, unknown error
	views := w.viewsFor(id)
	for _, v := range views {
		if !hasBlock(v.cfg, id) {
			if _, answers := v.cat.Ask(box.CatalogQuery{}); !answers {
				if refused == nil {
					refused = fmt.Errorf("the harness's catalog is not available, so provider %s cannot be checked. Is the harness installed?", id)
				}
				continue
			}
			if !box.CatalogKnows(v.cat, id) {
				unknown = fmt.Errorf("unknown provider '%s'. It is not in the harness's catalog, and the providers section of config.json has no entry for it. A custom provider needs an entry there, with settings.baseURL, env and models", id)
				continue
			}
		}
		_, err := box.ProviderEnvNames(v.cfg, v.cat, id)
		if err == nil {
			return v, nil
		}
		if refused == nil {
			refused = err
		}
	}
	if refused == nil {
		refused = unknown
	}
	return views[0], refused
}

// envNames: the variables provider id's key is exported under, as the first view that names them; none: not usable
// with one key.
func (w *World) envNames(id string) []string {
	for _, v := range w.viewsFor(id) {
		if names, err := box.ProviderEnvNames(v.cfg, v.cat, id); err == nil {
			return names
		}
	}
	return []string{}
}

// modelProviders: the providers every view's models name, then the extensions', each once.
func (w *World) modelProviders(uses []apply.ModelUse) []string {
	var out []string
	add := func(ids []string) {
		for _, id := range ids {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	views := w.views()
	for _, v := range views {
		add(v.cfg.Referenced())
	}
	add(apply.ModelProviders(views[0].cfg, uses))
	return out
}

// usersOf: what runs on provider id's key, on every view (another harness's use named by its id), then the extensions;
// signIn: no key is missing, since each harness that uses it runs it on its own sign-in and no extension does.
func (w *World) usersOf(id string, uses []apply.ModelUse) (users []string, signIn bool) {
	cfg := w.boxConfig()
	users, signIn = []string{}, true
	for _, v := range w.views() {
		if u := v.cfg.ProviderUsers(id); u != "" {
			users = append(users, harnessUsers(cfg, v.id, u)...)
			signIn = signIn && v.cfg.SignIn(id)
		}
	}
	exts := apply.ModelUsers(uses, id)
	return append(users, exts...), signIn && len(users) > 0 && len(exts) == 0
}

// referencedByAny: a model of any harness cfg holds runs on provider id.
func referencedByAny(cfg *box.Config, id string) bool {
	return slices.ContainsFunc(append(cfg.HeldHarnesses(), ""), func(h string) bool {
		return slices.Contains(cfg.ForHarness(h).Referenced(), id)
	})
}

// modelHint: how to set harness h's default model ("" and the box's default need no --harness).
func (w *World) modelHint(h string) string {
	if h == "" || h == w.boxConfig().Harness {
		return noModelHint
	}
	return strings.Replace(noModelHint, "model set ", "model set --harness "+h+" ", 1)
}

// acquireBeside asks for the keys of the harnesses beside the default in file, the admin's configuration: the install
// adds them after its credentials step, which asked for the default's. A provider is not asked twice, but one
// that a harness runs on its own sign-in was not needed there: another harness still needs its key.
func (w *World) acquireBeside(file string, nonInteractive bool) error {
	cfg, ok := apply.ConfigAt(w.e.FS, file)
	if !ok {
		return nil
	}
	var asked []string
	for _, h := range cfg.HeldHarnesses() {
		hc := cfg.ForHarness(h)
		for _, id := range hc.Referenced() {
			if slices.Contains(asked, id) {
				continue
			}
			if !hc.SignIn(id) {
				asked = append(asked, id)
			}
			if h == cfg.Harness {
				continue // the credentials step asked it
			}
			if err := w.acquireProvider(hc, id, nonInteractive); err != nil {
				return err
			}
		}
	}
	return nil
}
