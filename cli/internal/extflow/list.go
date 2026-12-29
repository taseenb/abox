package extflow

import (
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/render"
)

type List struct {
	Extensions []Entry `json:"extensions"`
	// SourceNeedsRoot: an outside extension's source is root's to read.
	SourceNeedsRoot bool `json:"-"`
}

func (l *List) Human(w io.Writer, _ *render.Renderer) {
	// the header names each column; its words set the columns' least widths
	idW, verW, stW, riskW, provW := len("ID"), len("VERSION"), 9, len("RISK"), len("PROVIDES")
	for _, x := range l.Extensions {
		idW = max(idW, len(x.ID))
		verW = max(verW, len(x.VersionWord()))
		stW = max(stW, len(render.Line(x.StateWord())))
		riskW = max(riskW, len(render.Line(x.RiskWord())))
		provW = max(provW, len(render.Line(x.ProvidesWord())))
	}
	pending, available, broken := false, false, false
	if len(l.Extensions) > 0 {
		fmt.Fprintf(w, "%-*s  %-*s  %-*s  %-7s  %-*s  %-*s  %s\n", idW, "ID", verW, "VERSION", stW, "STATE", "ORIGIN", riskW, "RISK", provW, "PROVIDES", "NAME")
	}
	for _, x := range l.Extensions {
		st := x.State()
		pending = pending || st == "added" || st == "removing" || st == "failed"
		available = available || st == "available"
		broken = broken || st == StatusBroken
		name := render.Line(x.Name)
		if len(x.Requires) > 0 {
			name += " (requires " + strings.Join(x.Requires, ", ") + ")"
		}
		if x.Problem != "" {
			name = render.Line(x.Problem)
		}
		fmt.Fprintf(w, "%-*s  %-*s  %-*s  %-7s  %-*s  %-*s  %s\n", idW, x.ID, verW, render.Line(x.VersionWord()), stW,
			render.Line(x.StateWord()), x.Origin, riskW, render.Line(x.RiskWord()), provW, render.Line(x.ProvidesWord()), name)
	}
	if pending {
		fmt.Fprintln(w, "\nRun sudo abox config sync to apply the configuration.")
	}
	if available {
		fmt.Fprintln(w, "\nRun sudo abox ext add ID to add one.")
	}
	if broken {
		fmt.Fprintln(w, "\nRun sudo abox ext remove ID to delete the tree of a broken one.")
	}
	if l.SourceNeedsRoot {
		fmt.Fprintln(w, "\nRun sudo abox ext list to see the source of an outside one.")
	}
}

func (x Entry) VersionWord() string {
	switch {
	case x.Installed == "":
		return x.Version
	case x.Installed != x.Version:
		return x.Installed + "->" + x.Version
	}
	return x.Installed
}

// Changed: what an extension verb changed (extcmd says it).
type Changed struct {
	ID      string   `json:"id"`
	Action  string   `json:"action"`
	Also    []string `json:"also,omitempty"`
	Applied bool     `json:"applied"`
	Deleted []string `json:"deleted,omitempty"`
	Targets []string `json:"targets,omitempty"`
	// NotConnected: an added extension's connect command while it is not connected yet
	NotConnected string `json:"not_connected,omitempty"`
}
