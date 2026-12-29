package diag

import (
	"fmt"

	"github.com/taseenb/abox/cli/internal/box"
)

// checkRoleModels: each configured model is one the harness's catalog cat can run; only a problem is said. label: the
// harness's name; prefix: the row names' ("" the default harness's, "ID " another's).
func (d *Doctor) checkRoleModels(cfg *box.Config, cat box.Catalog, label, prefix string) {
	if cat == nil {
		return
	}
	for _, m := range cfg.ModelsConfigured() {
		info := box.LookupModel(cfg, cat, m.Ref)
		problem := ""
		switch {
		case info.Found == nil:
			continue
		case !*info.Found:
			problem = info.NotFoundText(m.Ref)
		default:
			problem = box.CheckVariant(cfg, cat, m.Ref, info).Problem
		}
		if problem != "" {
			d.fail(prefix+"model "+m.Kind, fmt.Sprintf("%s cannot run on %s: %s. Choose another with sudo abox model", m.Ref, label, problem))
		}
	}
}
