package life

import (
	"github.com/taseenb/abox/cli/internal/apply"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// finalCheckUnits: the units the final check settles, the harness's (its manifest's) first.
func (in *Install) finalCheckUnits() []string {
	units := []string{"abox-agentd.service", "abox-web.service"}
	if h := apply.HarnessUnitAt(in.S.FS, in.p); h != "" {
		units = append([]string{h}, units...)
	}
	return units
}

const settleFor = 60 * time.Second

// finalCheck is the final doctor. needrestart can restart units under it, so when it fails while a unit was restarted
// (a new InvocationID) or is changing, the units settle and it runs once more. A unit whose NRestarts grew failed on
// its own: the install's failure. Test mode runs the doctor once.
func (in *Install) finalCheck(doctor func() bool) bool {
	if in.Test {
		return doctor()
	}
	in.settleUnits()
	before := in.runs()
	if doctor() {
		return true
	}
	restarted, failing := in.restartedUnits(before)
	if failing || len(restarted) == 0 {
		return false
	}
	in.settleUnits()
	for _, unit := range restarted {
		if in.unitState("ActiveState", unit) != "active" {
			return false
		}
	}
	in.info("%s was restarted while the doctor ran. The doctor runs again now that it is active", strings.Join(restarted, ", "))
	return doctor()
}

func (in *Install) unitState(property, unit string) string {
	res, err := in.session().Runner.Run(in.ctx(), sys.Cmd{Name: "systemctl", Args: []string{"show", "-p", property, "--value", unit}, Timeout: sys.TimeoutSystemctl})
	if err != nil || !res.OK() {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

func changing(state string) bool {
	switch state {
	case "activating", "deactivating", "reloading", "refreshing":
		return true
	}
	return false
}

func (in *Install) settleUnits() {
	sleep := sleepOr(in.Sleep)
	said := map[string]bool{}
	for waited := time.Duration(0); waited < settleFor; waited += time.Second {
		busy := false
		for _, unit := range in.finalCheckUnits() {
			if state := in.unitState("ActiveState", unit); changing(state) {
				busy = true
				if !said[unit] {
					said[unit] = true
					doing := "stopping or reloading"
					if state == "activating" {
						doing = "starting"
					}
					in.info("waiting for %s, which systemd is %s", unit, doing)
				}
			}
		}
		if !busy || (in.Stop != nil && in.Stop.Err() != nil) {
			return
		}
		sleep(time.Second)
	}
}

type unitRun struct {
	id       string
	restarts int
}

func (in *Install) unitRun(unit string) unitRun {
	n, _ := strconv.Atoi(in.unitState("NRestarts", unit))
	return unitRun{id: in.unitState("InvocationID", unit), restarts: n}
}

func (in *Install) runs() map[string]unitRun {
	runs := map[string]unitRun{}
	for _, unit := range in.finalCheckUnits() {
		runs[unit] = in.unitRun(unit)
	}
	return runs
}

func (in *Install) restartedUnits(before map[string]unitRun) (units []string, failing bool) {
	for _, unit := range in.finalCheckUnits() {
		now := in.unitRun(unit)
		if now.restarts > before[unit].restarts {
			failing = true
		}
		if now.id != before[unit].id || changing(in.unitState("ActiveState", unit)) {
			units = append(units, unit)
		}
	}
	return units, failing
}
