package box

// ReconcileRunID is the run id of agentd's line for a change that ended between runs (runner/src/ledger.ts
// RECONCILE_RUN_ID; cli/testdata/ledger-ids.json holds the two equal). Such a line is no run.
const ReconcileRunID = "reconcile"

// noRunStages are the ledger's stages that are no stage of a run (runner/src/ledger.ts NO_RUN_STAGES;
// cli/testdata/ledger-ids.json holds the two equal). A control answer comes after its run and would stretch its
// duration. The interpreter writes run id "" on a task with no run, and a line after a run's end would stretch it. The
// explorer is a lane beside the runs, each question under its own id, with no run's end: it would read as running.
var noRunStages = map[string]bool{"control": true, "interpret": true, "explore_started": true, "explore_finished": true}

// noRunLine: a line that is no stage of a run: one of noRunStages, a reconcile line (it would read as one run of the
// box, running forever), or a line with no run id (a steer kept on a task with no run; grouped under "" it
// read as a run with no start and no end, running from its own time).
func noRunLine(ev event) bool {
	id := ev.str("run_id")
	return noRunStages[ev.str("stage")] || id == ReconcileRunID || id == ""
}
