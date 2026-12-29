package creds

import (
	"fmt"
	"sort"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (w *World) Box() *apply.Box { return w.ab }

// OpEffects applies an extension op's checked answer: each seal (one of id's credentials), then set (id's options in
// the admin's configuration), then one config sync, which restarts or notifies its services. A value never reaches an
// output or a log. It reports what landed, a failure's too, for the op's audit line.
func (w *World) OpEffects(id string, seal map[string]secret.Secret, set map[string]any) (sealed, written []string, err error) {
	names := make([]string, 0, len(seal))
	for name := range seal {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		owner, err := engine.CredentialOwner(w.e.FS, w.p, name)
		if err != nil || owner != id {
			return sealed, nil, fmt.Errorf("%s is not extension %s's credential", name, id)
		}
		if err := w.store.Seal(name, seal[name]); err != nil {
			return sealed, nil, err
		}
		sealed = append(sealed, name)
		w.ab.ForgetProbe(name)
		w.info("%s sealed (extension %s's op)", name, id)
	}
	if len(set) > 0 {
		if err := w.setOptions(id, set); err != nil {
			return sealed, nil, err
		}
		for k := range set {
			written = append(written, k)
		}
		sort.Strings(written)
	}
	if (len(seal) > 0 || len(set) > 0) && w.unitInstalled("abox-agentd.service") && !w.applyConfig() {
		return sealed, written, fmt.Errorf("the configuration was not applied. Run sudo abox config sync")
	}
	return sealed, written, nil
}

// setOptions writes set's keys into the admin's extensions.ID, as auth use does.
func (w *World) setOptions(id string, set map[string]any) error {
	a, st, data, err := w.adminConfig()
	if err != nil {
		return err
	}
	doc, err := box.ParseDoc(data)
	root, isObject := doc.(*box.Object)
	if err != nil || !isObject {
		return fmt.Errorf("could not edit %s: it is not a JSON object", a.File)
	}
	entry, _ := box.EditConfig(root).ExtensionEntry(id)
	options, ok := entry.(*box.Object)
	if !ok {
		return fmt.Errorf("%s has no extension %s", a.File, id)
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		options.Set(k, set[k])
	}
	uid, gid := -1, -1
	if u, g, ok := sys.FileOwner(st); ok {
		uid, gid = u, g
	}
	if err := w.e.FS.WriteFileAs(a.File, box.Format(doc), st.Mode().Perm(), uid, gid); err != nil {
		return fmt.Errorf("could not edit %s: %w", a.File, err)
	}
	for _, k := range keys {
		w.info("%s: extensions.%s.%s set (extension %s's op)", a.File, id, k, id)
	}
	return nil
}
