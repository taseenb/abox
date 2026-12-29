package diag

import (
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
)

// checkVisibility refreshes the visibility cache, then warns when the enabled repositories are public and private both.
func (d *Doctor) checkVisibility() {
	st := d.deployedInfo()
	if !st.exists || !st.ok {
		return
	}
	enabled := st.cfg.EnabledRepoSlugs()
	if len(enabled) == 0 {
		return
	}
	found := map[string]string{}
	for _, slug := range enabled {
		if r, ok := d.hostRepo(slug); ok && r.err == nil && r.st.Exists && r.st.Private != nil {
			found[strings.ToLower(slug)] = map[bool]string{true: "private", false: "public"}[*r.st.Private]
		}
	}
	if d.root && len(found) > 0 {
		if err := d.newBox(io.Discard).RecordVisibility(found); err != nil {
			d.note(fmt.Sprintf("abox: warning: could not record the repositories' visibility: %v\n", err))
		}
	}
	known := apply.KnownVisibility(d.s.FS, d.p)
	for k, v := range found {
		known[k] = v
	}
	public, private := box.VisibilityMix(enabled, known)
	var unknown []string
	for _, s := range enabled {
		if known[strings.ToLower(s)] == "" {
			unknown = append(unknown, s)
		}
	}
	switch {
	case len(public) > 0 && len(private) > 0:
		d.warn("repository visibility", fmt.Sprintf("%s Public: %s; private: %s.", box.VisibilityWarning,
			strings.Join(public, ", "), strings.Join(private, ", ")))
	case len(public)+len(private) == 0:
	default:
		kind := "public"
		if len(private) > 0 {
			kind = "private"
		}
		detail := "every enabled repository is " + kind
		if len(unknown) > 0 {
			detail = "every enabled repository the repo host answered for is " + kind + " (not known: " + strings.Join(unknown, ", ") + ")"
		}
		d.ok("repository visibility", detail)
	}
}
