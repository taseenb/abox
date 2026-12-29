package life

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// extensionsAndKeys: the keys of the harnesses beside the default are asked once the file names their models, before the
// apply that renders their units (the credentials step came before, and asked the default's only).
func (a *AdminConfig) extensionsAndKeys(file string) error {
	if err := a.extensions(file); err != nil || a.Keys == nil {
		return err
	}
	if c, ok := apply.ConfigAt(a.S.FS, file); !ok || len(c.HeldHarnesses()) < 2 {
		return nil
	}
	return a.Keys(file)
}

// besideTheDefault: with harnesses added beside the install's (Others), the file names the install's its default (the
// root harness) when this run added it, and each one added is asked its default model on a
// terminal, checked on its own catalog. An empty answer leaves it with none, which the closing
// and the doctor say; one whose model --option gave is not asked, and its model is checked the same way,
// on a terminal or not.
func (a *AdminConfig) besideTheDefault(edit *box.ConfigDoc, cat ext.Catalog, added []string) error {
	if a.Harness != "" && slices.Contains(added, a.Harness) { // each add settled the root harness on the first one there
		if kept := box.ConfigFrom(edit.Doc()).Harness; kept != "" && kept != a.Harness {
			a.info("Runs that name no harness now use %s. %s, which the kept configuration named, stays installed",
				harnessName(cat, a.Harness), harnessName(cat, kept))
		}
		edit.SetHarness(a.Harness)
	}
	if len(a.Others) == 0 {
		return nil
	}
	for _, id := range a.Others {
		if !slices.Contains(added, id) {
			continue
		}
		name := harnessName(cat, id)
		if given := box.ConfigFrom(edit.Doc()).ForHarness(id).Models.Default; given != "" {
			// --option's model, said when its catalog lacks it, with or without a terminal
			a.onCatalog(edit, id, name, given)
			continue
		}
		if a.NonInteractive || a.Prompt == nil {
			continue
		}
		for range 3 {
			answer, err := a.Prompt.Ask(fmt.Sprintf("%s's default model, provider/model (empty: none for now): ", name))
			if errors.Is(err, sys.ErrInterrupted) {
				return err
			}
			if answer = strings.TrimSpace(answer); err != nil || answer == "" {
				break
			}
			if !box.ModelRefOK(answer) {
				a.info("%q is not a model: it is provider/model or provider/model#variant", answer)
				continue
			}
			if a.onCatalog(edit, id, name, answer) {
				edit.SetHarnessModel(id, answer)
				break
			}
		}
	}
	return nil
}

// onCatalog: whether harness id's own catalog has model ref, else it says why; a catalog that does not answer leaves
// the check to the box's start.
func (a *AdminConfig) onCatalog(edit *box.ConfigDoc, id, name, ref string) bool {
	cat := a.catalogOf
	if cat == nil {
		cat = a.Box.CatalogOf
	}
	why, checked := box.ModelMissing(box.ConfigFrom(edit.Doc()), cat(id), ref)
	switch {
	case !checked:
		a.info("%s could not be checked against %s's catalog. The box checks it when it starts", ref, name)
	case why != "":
		a.info("%s", why)
		return false
	}
	return true
}

// harnessName: the harness's manifest name, else its id.
func harnessName(cat ext.Catalog, id string) string {
	if cat[id] != nil && cat[id].Name != "" {
		return cat[id].Name
	}
	return id
}
