package box

// The scratch cleanup: a daily timer in the person's account removes the files of the projects'
// work/project.*/scratch folders not changed for 7 days, then the empty folders as old. A repository's own scratch/
// is never matched. Installed with the account, removed with it.
const (
	ScratchServiceUnit = DevUnitPrefix + "scratch.service"
	ScratchTimerUnit   = DevUnitPrefix + "scratch.timer"
)

// ScratchUnits are the cleanup's units, the timer first (stopped before the service it starts).
func ScratchUnits() []string { return []string{ScratchTimerUnit, ScratchServiceUnit} }
