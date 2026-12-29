package task

import (
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
)

// `abox tasks TASK` shows the lead's session, the budget, the pause and the handoffs kept; `abox tasks TASK --handoff
// N` prints one handoff, field by field. agentd masked the words when it stored them; they are printed as they are
// (made safe for a terminal), never coloured from their text.

// writeLongRun writes the session, budget and pause lines of a task's detail.
func writeLongRun(w io.Writer, v ops.TaskView) {
	if s := v.Session; s != nil {
		fmt.Fprintf(w, "  session %d · %s of %s\n", s.N, tokens(s.Tokens), tokens(s.Point))
	}
	if b := v.Budget; b != nil {
		fmt.Fprintf(w, "  budget  %s of %s\n", render.USD(b.SpentUSD), render.USD(b.LimitUSD))
	}
	if p := v.Paused; p != nil {
		line := "by " + render.Line(p.By)
		if p.Reason == "limit" {
			line = "at the session limit"
		}
		fmt.Fprintf(w, "  paused  %s\n", line)
	}
}

// tokens: "182k" from 182,000 (rounded), the count itself under a thousand.
func tokens(n int) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%dk", (n+500)/1000)
}

// writeHandoffs writes the table of a task's handoffs, newest first.
func writeHandoffs(w io.Writer, r *render.Renderer, list []ops.HandoffLine) {
	if len(list) == 0 {
		return
	}
	fmt.Fprintln(w)
	table := render.Table{Indent: "  "}
	table.Row("HANDOFF", "AGE", "REASON", "RUN", "GOAL")
	for i := len(list) - 1; i >= 0; i-- {
		h := list[i]
		table.Row(fmt.Sprint(h.N), r.Age(h.At), render.Line(box.PauseWords(h.Reason)), render.Line(h.Run), render.Line(h.Goal))
	}
	_ = table.Write(w)
}

// Handoff is one stored handoff of a task.
type Handoff struct {
	Task string `json:"task"`
	ops.StoredHandoff
}

func (h Handoff) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "Handoff %d of %s\n", h.N, render.Line(h.Task))
	fmt.Fprintf(w, "  session  %d\n", h.Session)
	fmt.Fprintf(w, "  time     %s\n", render.Line(h.At))
	fmt.Fprintf(w, "  run      %s\n", render.Line(h.Run))
	fmt.Fprintf(w, "  reason   %s\n", render.Line(box.PauseWords(h.Reason)))
	f := h.Fields
	fmt.Fprintf(w, "\nGoal\n")
	for _, line := range strings.Split(strings.TrimSpace(f.Goal), "\n") {
		fmt.Fprintf(w, "  %s\n", render.Line(line))
	}
	for _, list := range []struct {
		head  string
		items []string
	}{
		{"Done", f.Done}, {"Next", f.Next}, {"Decisions", f.Decisions}, {"Findings", f.Findings}, {"Pitfalls", f.Pitfalls},
		{"Checks", f.Checks}, {"Questions", f.Questions}, {"Don'ts", f.Donts}, {"Unfinished", f.Unfinished},
	} {
		if len(list.items) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s\n", list.head)
		for _, item := range list.items {
			fmt.Fprintf(w, "  - %s\n", render.Line(strings.TrimSpace(item)))
		}
	}
}
