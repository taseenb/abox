package creds

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/picker"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// chooseModels is the installer's choice of default and small model, before the keys are asked (Installer.Models). It
// only seeds a NEW configuration (references, not secrets). The default may be skipped (the box installs, warns and
// starts no work); with nobody to ask and no model given, it is.
func (w *World) chooseModels(nonInteractive bool) error {
	const later = "sudo abox model set default <provider/model>"
	if home := w.e.Getenv("ABOX_ADMIN_HOME"); home != "" {
		if existing, ok := apply.ConfigAt(w.e.FS, box.AdminConfigPath(home)); ok {
			if m := existing.Models.Default; m != "" {
				w.info("default model: %s (the existing configuration is kept)", m)
				return nil
			}
		}
	}
	// a seed already carrying a default model (ABOX_SEED_CONFIG) counts as given
	if *w.seedModel == "" {
		if seed := testhooks.Getenv(w.e.Getenv, "ABOX_SEED_CONFIG"); seed != "" {
			if doc, err := box.ParseDoc([]byte(seed)); err == nil {
				if m, _ := box.FieldOf(doc, "model").(string); m != "" {
					w.info("default model: %s (seeded)", m)
					return nil
				}
			}
		}
	}
	if *w.seedModel != "" {
		if !w.checkRef(*w.seedModel, "default model") {
			w.warn("the installation goes on. Run %s later to fix it", later)
		}
		if *w.seedSmall != "" {
			w.checkRef(*w.seedSmall, "small model")
		}
		return nil
	}
	if !nonInteractive && w.term != nil {
		return w.pickModels(later)
	}
	if nonInteractive || !sys.PromptAvailable(w.e.Getenv, w.e.Prompt) {
		w.warn("no default model was given (--model PROVIDER/MODEL). The installation goes on, but no work starts until you set one. Run %s", later)
		return nil
	}
	// the intro goes where the questions are asked (the prompter's terminal), with the first: the installer's own
	// streams are its details there
	intro := `
Models. abox runs its agents on a model you choose, through the harness's providers.
  default model   needed before any work can start; you may skip it now and set it later
  small model     optional and cheaper; used for session titles
Write a model as provider/model (the provider's id as the catalog names it, a slash, the model's id).
`
	ask := func(question string) (string, error) {
		question, intro = intro+question, ""
		answer, err := w.e.Prompt.Ask(question)
		if errors.Is(err, sys.ErrInterrupted) {
			return "", flow.Exit(130)
		}
		if err != nil {
			return "", nil
		}
		return answer, nil
	}
	for attempt := 1; ; attempt++ {
		answer, err := ask("Which model is the default (Enter to skip)? ")
		if err != nil {
			return err
		}
		if answer == "" {
			w.warn("no default model is set. The installation goes on, but no work starts until you run %s", later)
			return nil
		}
		if w.checkRef(answer, "default model") {
			*w.seedModel = answer
			break
		}
		if attempt >= 3 {
			w.warn("no valid default model after 3 tries. Run %s later to set one", later)
			return nil
		}
	}
	for attempt := 1; attempt <= 3; attempt++ {
		answer, err := ask("Which model is the small one (optional, Enter for none)? ")
		if err != nil {
			return err
		}
		if answer == "" {
			return nil
		}
		if w.checkRef(answer, "small model") {
			*w.seedSmall = answer
			return nil
		}
	}
	w.warn("no valid small model after 3 tries. Run sudo abox model set small <provider/model> later to set one")
	return nil
}

func (w *World) checkRef(ref, what string) bool {
	if !box.ValidModelRef(ref) {
		if strings.Contains(ref, "#") {
			w.warn("%s '%s' is not a model reference. Use provider/model or provider/model#variant", what, ref)
		} else {
			w.warn("%s '%s' is not a model reference. Use provider/model", what, ref)
		}
		return false
	}
	cfg := w.config()
	info := box.LookupModel(cfg, w.cat(), ref)
	switch {
	case info.Found == nil:
		w.info("%s %s could not be checked against the harness's catalog. The box checks it when it starts", what, ref)
	case *info.Found:
		if err := w.checkVariant(cfg, ref, info, what); err != nil {
			w.warn("%s %s: %s", what, ref, err)
			return false
		}
		w.info("%s %s: %s", what, ref, info.PriceText())
		for _, n := range info.Notes(ref) {
			w.warn("%s", strings.TrimPrefix(n, "warning: "))
		}
	default:
		w.warn("%s %s: %s", what, ref, info.NotFoundText(ref))
		return false
	}
	return true
}

type terminal struct {
	in  io.Reader
	out io.Writer
}

// pickModels: abox model's picker for default and small; the choices are seeds (keys asked after).
func (w *World) pickModels(later string) error {
	// the intro above the picker, on its terminal (the installer's own streams are its details there)
	fmt.Fprint(w.term.out, "\nModels. abox runs its agents on a model you choose from the harness's catalog: the default model (needed\n"+
		"before any work starts) and an optional small one (session titles). Enter on a role searches, s saves, q skips.\n")
	ask := func(_ context.Context, q box.CatalogQuery) (*box.ModelCatalog, error) { return w.muted().Catalog(q) }
	roles := []picker.Role{{Name: "default"}, {Name: "small", Clear: true}}
	t := picker.Term{In: w.term.in, Out: w.term.out, Terminal: true, Getenv: w.e.Getenv}
	choices, err := picker.Run(w.ctx, t, picker.Options{Roles: roles, Ask: ask, Harness: w.HarnessName(), Debounce: 250 * time.Millisecond})
	if errors.Is(err, picker.ErrCancelled) {
		w.warn("no default model is set. The installation goes on, but no work starts until you run %s", later)
		return nil
	}
	if err != nil {
		return err
	}
	for _, c := range choices {
		switch {
		case c.Role == "default" && w.checkRef(c.Ref, "default model"):
			*w.seedModel = c.Ref
		case c.Role == "small" && w.checkRef(c.Ref, "small model"):
			*w.seedSmall = c.Ref
		}
	}
	if *w.seedModel == "" {
		w.warn("no default model is set. The installation goes on, but no work starts until you run %s", later)
	}
	return nil
}
