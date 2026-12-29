package diag

import (
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
)

// checkPrompts checks the admin's prompt overrides.
func (d *Doctor) checkPrompts() {
	dir := apply.PromptsDeployed(d.p)
	source := ""
	if d.opt.AdminUser != "" && d.opt.AdminHome != "" {
		source = apply.PromptsSourceOf(d.opt.AdminHome)
	}
	_, errDeployed := d.s.FS.Lstat(dir)
	hasSource := false
	if source != "" {
		_, err := d.s.FS.Lstat(source)
		hasSource = err == nil
	}
	if errDeployed != nil && !hasSource {
		return
	}
	defaults, err := apply.PromptDefaults(d.s.FS, d.p.Tree)
	if err != nil {
		d.fail("prompts", err.Error())
		return
	}
	before := len(d.report.Checks)
	deployed, problems, _, err := apply.ReadPrompts(d.s.FS, dir, nil)
	switch {
	case err != nil:
		d.fail("prompts", fmt.Sprintf("cannot read %s, so abox's defaults are in force: %v", dir, err))
		return
	case problems != nil:
		d.fail("prompts", fmt.Sprintf("abox's default prompts are in use: %s. Run sudo abox config sync", problems[0]))
		return
	}
	if source != "" {
		src, problems, _, err := apply.ReadPrompts(d.s.FS, source, defaults)
		switch {
		case err != nil:
			d.warn("prompts", fmt.Sprintf("cannot read %s: %v", source, err))
		case problems != nil:
			d.fail("prompts", fmt.Sprintf("%s. Until you fix it, sudo abox config sync refuses your prompts", problems[0]))
		case !apply.SamePrompts(src, deployed):
			d.warn("prompts drift", "the admin source differs from the deployed configuration. Run sudo abox config sync")
		}
	}
	var yours []string
	for _, s := range box.OverrideStates(deployed, defaults) {
		yours = append(yours, s.Name)
		switch s.State {
		case box.PromptStateChanged:
			d.warn("prompts", fmt.Sprintf("%s: abox's default changed since you wrote yours. See abox prompts diff %s --change, then edit, keep or reset yours",
				s.Name, s.Name))
		case box.PromptStateUnknown:
			d.warn("prompts", fmt.Sprintf("%s: yours, with an unknown base. Run sudo abox prompts keep %s to record abox's current default as its base", s.Name, s.Name))
		}
	}
	if len(d.report.Checks) > before {
		return
	}
	if len(yours) == 0 {
		d.ok("prompts", "abox's defaults (no overrides in "+dir+")")
		return
	}
	d.ok("prompts", fmt.Sprintf("%d of yours in %s: %s", len(yours), dir, strings.Join(yours, ", ")))
}
