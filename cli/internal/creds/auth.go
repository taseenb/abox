package creds

import (
	"fmt"
	"io"
	"sort"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/render"
)

type Credential struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Sealed   bool   `json:"sealed"`
	File     string `json:"file,omitempty"`
	Owner    string `json:"owner,omitempty"` // the installed extension that declares it
	Size     int64  `json:"size,omitempty"`  // the sealed file's bytes
	Provider string `json:"provider,omitempty"`
	Unused   bool   `json:"unused,omitempty"` // a provider key no model or extension uses
	// NotUsed: the options that leave an extension's credential unused ("auth app"), its manifest's when unmet.
	NotUsed string `json:"not_used,omitempty"`
	Seal    string `json:"seal,omitempty"` // an extension's credential: the command that seals it
}

type AuthStatus struct {
	Credentials []Credential `json:"credentials"`
	KeyMode     string       `json:"key_mode,omitempty"`
}

func (s *AuthStatus) Human(w io.Writer, _ *render.Renderer) {
	for _, c := range s.Credentials {
		switch {
		case c.Unused:
			fmt.Fprintf(w, "  %-45s sealed  %s (no model uses it)\n", c.Label, c.File)
		case c.NotUsed != "" && c.Sealed:
			fmt.Fprintf(w, "  %-45s sealed  %s (not used with %s)\n", c.Label, c.File, c.NotUsed)
		case c.NotUsed != "":
			fmt.Fprintf(w, "  %-45s not used (%s)\n", c.Label, c.NotUsed)
		case c.Sealed:
			fmt.Fprintf(w, "  %-45s sealed  %s\n", c.Label, c.File)
		case c.Provider != "":
			fmt.Fprintf(w, "  %-45s MISSING  (sudo abox provider login %s)\n", c.Label, c.Provider)
		default:
			fmt.Fprintf(w, "  %-45s MISSING\n", c.Label)
		}
	}
	if s.KeyMode != "" {
		fmt.Fprintf(w, "  %-45s %s\n", "Sealing key", s.KeyMode)
	}
}

func (w *World) sealed(name, label string) Credential {
	c := Credential{Name: name, Label: label, Sealed: w.store.Has(name)}
	if c.Sealed {
		c.File = box.CredentialFile(name)
		if info, err := w.e.FS.Stat(w.store.File(name)); err == nil {
			c.Size = info.Size()
		}
	}
	return c
}

// status: each installed extension's declared credentials, then the providers' keys.
func (w *World) status() *AuthStatus {
	s := &AuthStatus{}
	listed := map[string]bool{}
	cfg := w.config()
	uses, _ := engine.CredentialUses(w.e.FS, w.p, cfg)
	names := make([]string, 0, len(uses))
	for name := range uses {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		u := uses[name]
		c := w.sealed(name, fmt.Sprintf("Extension %s's %s", u.Owner, name))
		c.Owner, c.NotUsed, c.Seal = u.Owner, u.NotUsed, u.Seal
		s.Credentials = append(s.Credentials, c)
		listed[name] = true
	}
	keys := w.keys()
	for _, id := range apply.ModelProviders(cfg, w.extModels(cfg)) {
		if !box.ValidProviderID(id) {
			continue
		}
		name := keys.CredName(id)
		if listed[name] {
			continue
		}
		cred := w.sealed(name, fmt.Sprintf("Provider %s key (%s)", id, name))
		cred.Provider = id
		s.Credentials = append(s.Credentials, cred)
		listed[name] = true
	}
	for _, name := range w.store.Sealed() {
		if !listed[name] {
			cred := w.sealed(name, fmt.Sprintf("Provider key (%s)", name))
			cred.Provider, cred.Unused = keys.CredProvider(name), true
			s.Credentials = append(s.Credentials, cred)
			listed[name] = true
		}
	}
	if info, err := w.e.FS.Stat(w.p.Instance); err == nil && info.Mode().IsRegular() {
		s.KeyMode = "unknown"
		if in, err := box.LoadInstance(w.e.FS, w.p.Instance); err == nil && in.Secrets.Key != nil {
			s.KeyMode = *in.Secrets.Key
		}
	}
	return s
}

func (w *World) Status() *AuthStatus { return w.status() }

// Set seals name, an installed extension's declared credential.
func (w *World) Set(name, secretFile string) error { return w.setExtension(name, secretFile) }

// setExtension seals name, a credential an installed extension declares, replacing one already sealed (the admin's
// value: abox never generates one over the data it guards), then applies the configuration so the extension converges.
func (w *World) setExtension(name, secretFile string) error {
	id, err := engine.CredentialOwner(w.e.FS, w.p, name)
	if err != nil {
		return err
	}
	// a credential its extension's op tests and seals: refused before any value is read
	if err := engine.SetByRefusal(w.e.FS, w.p, name); err != nil {
		return err
	}
	if _, err := w.deployed(); err != nil {
		return err
	}
	if err := w.load(secretFile); err != nil {
		return err
	}
	defer w.forget()
	value, err := w.newValue(name, nil)
	if err != nil {
		return err
	}
	replaced := w.store.Has(name)
	err = w.store.Seal(name, value)
	value.Destroy()
	if err != nil {
		return err
	}
	w.ab.ForgetProbe(name)
	w.forget()
	said := fmt.Sprintf("%s sealed (extension %s's)", name, id)
	if replaced {
		said = fmt.Sprintf("%s replaced (extension %s's)", name, id)
	}
	w.info("%s", said)
	if w.e.Progress != nil {
		w.e.Progress.Say(said)
	}
	if !w.unitInstalled("abox-agentd.service") {
		w.info("the services are not installed yet. The installer will use the credential")
		if w.e.Progress != nil {
			w.e.Progress.Warn("the services are not installed yet. The installer will use the credential")
		}
		return nil
	}
	w.applyConfig()
	return nil
}
