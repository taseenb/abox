package life

import (
	"bytes"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// checkOutside: the target release's binary checks each outside extension before the hand-over and the snapshot, so
// an older release never takes over a box that has them. An unreadable answer is a refusal.
func (u *Upgrade) checkOutside(source string) error {
	if !hasOutside(u.S.FS, u.P) {
		return nil
	}
	to := VersionOf(u.S.FS, source)
	// the target's own binary, as its bin/abox finds it, told which tree it is (ABOX_SRC, as bin/abox sets it)
	plan, ok := BinaryPlan(u.Ctx, u.S, source, u.Test, runtime.GOARCH)
	bin, isDist := strings.CutPrefix(plan, "dist ")
	if !ok || !isDist {
		if ok {
			plan = "there is no abox binary for this machine in " + source + "/dist"
		}
		return fmt.Errorf("abox %s cannot check this box's outside extensions: %s. Nothing was changed", to, plan)
	}
	u.info("checking the outside extensions with abox %s", to)
	var answer bytes.Buffer
	res, err := u.S.Runner.Run(u.Ctx, sys.Cmd{Name: bin, Args: []string{"ext", "validate", "--installed", "--json"},
		Env: []string{"ABOX_SRC=" + source}, Unset: []string{"ABOX_COLOR"}, Stdout: &answer, Stderr: u.errw(), Timeout: sys.TimeoutCaptured})
	var v struct {
		OK         bool              `json:"ok"`
		Extensions *[]ext.Validation `json:"extensions"`
	}
	if err != nil || (res.ExitCode != 0 && res.ExitCode != 1) || json.Unmarshal(answer.Bytes(), &v) != nil || v.Extensions == nil {
		return fmt.Errorf("abox %s cannot check this box's outside extensions. Nothing was changed. Remove them "+
			"first with sudo abox ext remove ID, or upgrade to a release that supports them", to)
	}
	var failing []ext.Validation
	for _, e := range *v.Extensions {
		if e.OK {
			u.info("outside extension %s %s: ok", e.ID, e.Version)
		} else {
			failing = append(failing, e)
		}
		for _, p := range e.Problems {
			fmt.Fprintf(u.errw(), "abox: %s\n", p)
		}
		// what passes with a warning (a provider built for an older contract revision): said, refusing nothing
		for _, w := range e.Warnings {
			fmt.Fprintf(u.errw(), "abox: warning: outside extension %s: %s\n", e.ID, w)
		}
	}
	if !v.OK || res.ExitCode != 0 {
		return outsideRefusal(to, failing)
	}
	return nil
}

func outsideRefusal(to string, failing []ext.Validation) error {
	const tail = ". Or upgrade to a release that supports "
	if len(failing) == 0 {
		return fmt.Errorf("an outside extension does not pass abox %s's checks. Nothing was changed. Update it with sudo abox ext "+
			"update ID, or remove it with sudo abox ext remove ID"+tail+"it", to)
	}
	names, rules := make([]string, 0, len(failing)), []string{}
	for _, e := range failing {
		names = append(names, strings.TrimSpace(e.ID+" "+e.Version))
		if len(e.Problems) > 0 {
			rules = append(rules, e.Problems[0])
		}
	}
	subject, it, id, them := "outside extension "+names[0]+" does", "it", failing[0].ID, "it"
	if len(failing) > 1 {
		subject, it, id, them = "outside extensions "+strings.Join(names, ", ")+" do", "each", "ID", "them"
	}
	why := ""
	if len(rules) > 0 {
		why = " (" + strings.Join(rules, "; ") + ")"
	}
	return fmt.Errorf("%s not pass abox %s's checks%s. Nothing was changed. Update %s to a version that passes with sudo abox "+
		"ext update %s --ref REF, or remove %s with sudo abox ext remove %s"+tail+"%s", subject, to, why, it, id, it, id, them)
}

func hasOutside(files sys.FS, p box.Paths) bool {
	entries, err := files.ReadDir(box.OutsideCatalog(p))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			return true
		}
	}
	return false
}
