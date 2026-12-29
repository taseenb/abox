package diag

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// `abox harness status`: a block per installed harness, by id, the default marked by what it does. Compact, it says the version,
// the service, the credential, the default model and today's activity; in full (an ID, or -v: Checked) it adds the
// pins, the person's server, every role's model, the wiring and the doctor's rows about it that are not ok. A cheap
// fact gone wrong (no model, a missing key, a failed or missing service) is a line after the blocks, and Next names
// the full view of that harness.

func (st *HarnessStatus) Human(w io.Writer, r *render.Renderer) {
	_, _ = io.WriteString(w, RenderHarnessStatus(st, r, ui.Paint{Plain: true}))
}

func (st *HarnessStatus) Paint(w io.Writer, r *render.Renderer, p ui.Paint) {
	_, _ = io.WriteString(w, RenderHarnessStatus(st, r, p))
}

type harnessView struct {
	r     *render.Renderer
	p     ui.Paint
	width int
	out   []string
	// problems: a line each, with its fix; next: the harness whose full view says more
	problems []string
	next     string
}

// RenderHarnessStatus is the text of st; r names the hints (a client's) and its Width the columns.
func RenderHarnessStatus(st *HarnessStatus, r *render.Renderer, p ui.Paint) string {
	v := &harnessView{r: r, p: p}
	if r != nil {
		v.width = r.Width
	}
	if len(st.Harnesses) == 0 {
		adds := make([]string, 0, len(box.HarnessIDs()))
		for _, id := range box.HarnessIDs() {
			adds = append(adds, v.hint("ext add "+id))
		}
		return "This box has no harness. Run " + strings.Join(adds, " or ") + " to add one\n"
	}
	for i, h := range st.Harnesses {
		if i > 0 {
			v.out = append(v.out, "")
		}
		v.block(h, st.Checked)
	}
	v.out = append(v.out, "")
	for _, line := range v.problems {
		v.out = append(v.out, line)
	}
	switch {
	case v.next != "" && !st.Checked:
		v.out = append(v.out, "Next: "+v.hint("harness status "+v.next))
	case !st.Checked:
		v.out = append(v.out, v.p.Muted("More detail: "+v.hint("harness status -v")))
	}
	if v.out[len(v.out)-1] == "" {
		v.out = v.out[:len(v.out)-1]
	}
	return strings.Join(v.out, "\n") + "\n"
}

func (v *harnessView) hint(verb string) string { return v.r.Hint(true, verb) }

func (v *harnessView) inner() int {
	if v.width <= 0 {
		return 0
	}
	return max(v.width-2, 1)
}

// problem: a line about harness h; full names that the full view of h says more.
func (v *harnessView) problem(mark ui.Mark, h HarnessState, text string, full bool) {
	v.problems = append(v.problems, v.p.Mark(mark)+" "+clean(h.Name)+": "+text)
	if full && v.next == "" {
		v.next = h.ID
	}
}

func (v *harnessView) block(h HarnessState, full bool) {
	title := clean(h.Name) + " (" + clean(h.ID) + ")"
	if h.Default {
		title += " · for runs that name none"
	}
	k := ui.KV{MinLabel: labelWidth}
	k.Add("Version", or(clean(h.Version), "not recorded"))
	k.Add("Service", v.unit(h, h.Service, !full)) // in full, the doctor's rows say a unit's problem
	if full {
		k.Add("Server", v.unit(h, h.Server, false)+v.p.Muted(" · your sessions' server"))
	}
	k.Add("Credential", v.credential(h))
	if full {
		k.AddLines("Models", v.roles(h)...)
		k.AddLines("Pins", v.pins(h)...)
	} else {
		k.Add("Model", v.defaultModel(h))
	}
	k.Add("Activity", activity(h))
	if full {
		k.Add("Plugins", or(clean(strings.Join(h.Plugins, ", ")), "none"))
		k.Add("MCP", or(clean(strings.Join(h.MCPServers, ", ")), "none"))
		if len(h.Unwired) > 0 {
			k.Add("Not wired", clean(strings.Join(h.Unwired, ", "))+v.p.Muted(" · they give "+clean(h.Name)+" nothing"))
		}
	}
	v.out = append(v.out, ui.Section(title, k.Lines(v.inner(), v.p), v.width, v.p)...)
	for _, c := range h.Checks {
		mark := ui.Warn
		if c.Status == StatusFail {
			mark = ui.Fail
		}
		v.problems = append(v.problems, v.p.Mark(mark)+" "+clean(c.Name)+": "+clean(c.Detail))
	}
	for _, provider := range h.MissingKeys {
		if !slices.ContainsFunc(h.Checks, func(c Check) bool { return c.Name == "provider "+provider }) {
			v.problem(ui.Warn, h, "no key for "+clean(provider)+". Run "+v.hint("provider login "+provider), false)
		}
	}
	if !full && h.Credential == nil { // in full, the doctor's model row says it
		v.problem(ui.Warn, h, "no model, so it runs nothing. Run "+v.hint("model set --harness "+h.ID+" default <provider/model>"), true)
	}
}

// unit: a unit's state, coloured; with say, failed or missing is a problem.
func (v *harnessView) unit(h HarnessState, u HarnessUnit, say bool) string {
	switch u.State {
	case "active":
		if u.MemoryBytes > 0 { // below 2^63: sys.UnitMemory
			return v.p.Status("ok", "active") + ", " + render.Bytes(int64(u.MemoryBytes))
		}
		return v.p.Status("ok", "active")
	case "idle":
		return "idle (starts on use)"
	case "failed":
		if say {
			v.problem(ui.Fail, h, clean(u.Unit)+" failed. Run "+v.hint("doctor")+" to see why", true)
		}
		return v.p.Status("fail", "failed")
	case "missing":
		if say {
			v.problem(ui.Fail, h, "its unit is missing. Run "+v.hint("config sync")+" to write it", true)
		}
		return v.p.Status("fail", "missing")
	}
	return clean(u.State)
}

// credential: what its runs use (authWords' words), from the configuration; no key is read. On a sign-in, its end
// from the harness's file (Signin): a sign-in that ended or a harness not signed in is a problem, said once (in full,
// the doctor's provider row says it).
func (v *harnessView) credential(h HarnessState) string {
	a := h.Credential
	if a == nil {
		return v.p.Muted("none (no model)")
	}
	switch a.Mode {
	case "sign-in":
		return v.signin(h)
	case "api-key":
		return "API key"
	case "none":
		return v.p.Status("warn", "no key")
	}
	providers := make([]string, len(a.Providers))
	for i, id := range a.Providers {
		providers[i] = clean(id)
	}
	if len(providers) == 1 {
		return "key: " + providers[0]
	}
	return "keys: " + strings.Join(providers, ", ")
}

// signin: a sign-in's words, with its end when the harness's file says it.
func (v *harnessView) signin(h HarnessState) string {
	s := h.Signin
	if s == nil {
		return "signed in (subscription)"
	}
	said := slices.ContainsFunc(h.Checks, func(c Check) bool {
		return len(h.Credential.Providers) > 0 && c.Name == "provider "+h.Credential.Providers[0]
	})
	login := "Run " + v.hint("harness login "+h.ID)
	switch s.State {
	case "until":
		return "signed in (subscription) until " + signinDate(s.EndsAt)
	case "ended":
		if !said {
			v.problem(ui.Warn, h, "its sign-in ended on "+signinDate(s.EndsAt)+". "+login, false)
		}
		return v.p.Status("warn", "sign-in ended on "+signinDate(s.EndsAt))
	case "none":
		if !said {
			v.problem(ui.Warn, h, "it is not signed in. "+login, false)
		}
		return v.p.Status("warn", "not signed in")
	}
	return "signed in (subscription)"
}

func (v *harnessView) defaultModel(h HarnessState) string {
	if len(h.Models) == 0 || h.Models[0].Ref == "" {
		return v.p.Status("warn", "not set")
	}
	m := h.Models[0]
	return strings.TrimSpace(clean(m.Ref) + " " + clean(m.Variant))
}

// roles: each role's model, "= default" for one on the default.
func (v *harnessView) roles(h HarnessState) []string {
	t := ui.Table{Columns: []ui.Column{{}, {Flex: true}, {}}}
	for _, r := range h.Models {
		switch {
		case r.UsesDefault:
			t.Row(clean(r.Role), v.p.Muted("= default"), "")
		case r.Ref == "":
			t.Row(clean(r.Role), v.p.Status("warn", "not set"), "")
		default:
			t.Row(clean(r.Role), clean(r.Ref), clean(r.Variant))
		}
	}
	lines := t.Lines(0, v.p)
	if len(lines) == 0 {
		return []string{v.p.Muted("none")}
	}
	return lines
}

// pins: each pinned package, and the version installed when it is not the pin's.
func (v *harnessView) pins(h HarnessState) []string {
	if len(h.Pins) == 0 {
		return []string{v.p.Muted("none")}
	}
	out := make([]string, 0, len(h.Pins))
	for _, p := range h.Pins {
		line := clean(p.Name) + " " + clean(p.Version)
		switch {
		case p.Installed == "":
			line += " · " + v.p.Status("fail", "not installed")
		case !p.Pinned:
			line += " · " + v.p.Status("warn", "installed "+clean(p.Installed))
		}
		out = append(out, line)
	}
	return out
}

// activity: the sessions open on it, its runs now and ended today, and today's spend.
func activity(h HarnessState) string {
	parts := []string{count(h.Sessions, "session open", "sessions open", "no session open")}
	runs := count(h.Runs.Running, "run now", "runs now", "no run now")
	if h.Runs.EndedToday > 0 {
		runs += fmt.Sprintf(", %d ended today", h.Runs.EndedToday)
	}
	return strings.Join(append(parts, runs, render.USD(h.Runs.SpendToday)+" today"), " · ")
}

func count(n int, one, many, none string) string {
	switch n {
	case 0:
		return none
	case 1:
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
