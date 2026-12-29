package task

import (
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
)

// `abox tasks TASK` shows the task's decision log and its open round, the explorer's question on its thread, the
// messages read as talk between people, and a done task abox still follows. agentd masked the words when it stored
// them; they are printed as text (made safe for a terminal), never coloured from their text.

// decisionsShown: the newest entries the log shows; a line counts the rest.
const decisionsShown = 20

// exploreOf: what the explorer does on the task's thread, for beside its state ("" when nothing).
func exploreOf(e *ops.TaskExplore) string {
	switch {
	case e == nil:
		return ""
	case e.Capped:
		return "question waiting for the day's budget"
	case e.State == "running":
		return "answering"
	}
	return "question queued"
}

// stateLine: the state, then a done task's follow and the explorer's state.
func stateLine(t ops.TaskDetail) string {
	words := stateOf(t.TaskView)
	if t.Followed {
		words += " · followed until closed"
	}
	if e := exploreOf(t.Explore); e != "" {
		words += " · " + e
	}
	return words
}

// writeDecisions writes the log, the newest 20 oldest first, and the open round.
func writeDecisions(w io.Writer, log *ops.TaskDecisions) {
	if log == nil || len(log.Decisions) == 0 {
		return
	}
	asked := map[int]string{}
	for _, c := range log.Confirm {
		asked[c.N] = c.Now
	}
	fmt.Fprintf(w, "\nDecisions\n")
	list := log.Decisions
	if len(list) > decisionsShown {
		fmt.Fprintf(w, "  (%d earlier not shown)\n", len(list)-decisionsShown)
		list = list[len(list)-decisionsShown:]
	}
	for _, d := range list {
		line := fmt.Sprintf("%d. %s: ", d.N, render.Line(d.Topic))
		if d.Answer == nil {
			line += "open"
		} else {
			line += render.Line(*d.Answer)
			var who []string
			for _, word := range []string{d.How, d.Person} {
				if word != "" {
					who = append(who, render.Line(word))
				}
			}
			if len(who) > 0 {
				line += " (" + strings.Join(who, ", ") + ")"
			}
		}
		if now, ok := asked[d.N]; ok {
			line += " · change asked: " + render.Line(now) + " (waiting for yes or no)"
		}
		fmt.Fprintf(w, "  %s\n", line)
	}
	if r := log.Round; r != nil && len(r.Open) > 0 {
		fmt.Fprintf(w, "  round %d: waiting for answers to %s\n", r.N, numbers(r.Open))
	}
}

// numbers: "4", "4 and 5", "4, 5 and 6".
func numbers(ns []int) string {
	words := make([]string, len(ns))
	for i, n := range ns {
		words[i] = fmt.Sprint(n)
	}
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// writeChatter writes the messages read as talk between people: each one's person and age, newest first.
func writeChatter(w io.Writer, r *render.Renderer, list []ops.TaskChatter) {
	if len(list) == 0 {
		return
	}
	fmt.Fprintf(w, "\nRead, no action: talk between people\n")
	for i := len(list) - 1; i >= 0; i-- {
		fmt.Fprintf(w, "  %s  %s\n", render.Line(list[i].By), r.Age(list[i].At))
	}
}
