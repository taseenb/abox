package diag

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/lane"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// The status a person reads: from a client, THIS MACHINE; then the BOX: its harness and how it signs in, what
// the agents do, the runs, the spend, the seven roles' models, the extensions and the configuration; then the problems
// (✗) and warnings (!), each with its command. With -v, Details follows under DETAILS. Every word from the box or a
// file goes through render.Line: on a terminal the text is written with its colours, unfiltered.

// StatusClient is a client's part of the answer, never the box's: this machine's abox, its box registry and its
// ~/.abox/config.json (when there is one), the default box, and the box it reached and how it was chosen.
type StatusClient struct {
	Version string `json:"version"`
	Boxes   string `json:"boxes"`
	Config  string `json:"config,omitempty"`
	Default string `json:"default,omitempty"`
	Box     string `json:"box"`
	Dest    string `json:"dest"`
	// Chosen: how the box was chosen when no -b named it (cli.Env.BoxChosen)
	Chosen string `json:"chosen,omitempty"`
	// Machine names this machine ("Mac"); Home is its home, shown as ~
	Machine string `json:"-"`
	Home    string `json:"-"`
}

// labelWidth: "Extensions", so THIS MACHINE's and the BOX's values line up.
const labelWidth = 10

// stateWidth: an Agents state is padded to it before the command that changes it.
const stateWidth = 29

func (d *StatusData) Human(w io.Writer, r *render.Renderer) {
	_, _ = io.WriteString(w, Render(d, r).Text)
}

func (d *StatusData) Paint(w io.Writer, r *render.Renderer, p ui.Paint) {
	_, _ = io.WriteString(w, RenderPaint(d, r, p).Text)
}

// Render is the status without colour; r names the hints (abox -b BOX VERB through a client), its Width the columns
// and Verbose adds the details.
func Render(d *StatusData, r *render.Renderer) Status {
	return RenderPaint(d, r, ui.Paint{Plain: true})
}

func RenderPaint(d *StatusData, r *render.Renderer, p ui.Paint) Status {
	v := &view{d: d, r: r, p: p}
	if r != nil {
		v.width, v.verbose = r.Width, r.Verbose
	}
	return v.render()
}

type view struct {
	d       *StatusData
	r       *render.Renderer
	p       ui.Paint
	width   int
	verbose bool
	out     []string
	// fails are the problems (✗), warns the warnings (!), each a line with its command; rowProblem: a row said one
	// (agentd not running), so Next follows with no line of its own
	fails, warns []string
	rowProblem   bool
	agentsNow    *StatusAgents
	spendNow     *StatusSpend
}

func clean(s string) string { return render.Line(s) }

func (v *view) hint(verb string) string { return v.r.Hint(true, verb) }

func (v *view) fail(format string, args ...any) {
	v.fails = append(v.fails, fmt.Sprintf(format, args...))
}
func (v *view) warn(format string, args ...any) {
	v.warns = append(v.warns, fmt.Sprintf(format, args...))
}

func (v *view) block(title string, k ui.KV) {
	body := k.Lines(v.inner(), v.p)
	v.out = append(v.out, ui.Section(title, body, v.width, v.p)...)
}

// inner: a section's body width (its two-space indent off), 0 unbounded.
func (v *view) inner() int {
	if v.width <= 0 {
		return 0
	}
	return max(v.width-2, 1)
}

func (v *view) render() Status {
	d := v.d
	if c := d.Client; c != nil {
		v.out = append(v.out, v.p.Heading(ui.Cut(clean(fmt.Sprintf("abox %s on this %s · box %s%s", c.Version, or(c.Machine, "machine"), c.Box, chosen(c))), v.width)), "")
		k := ui.KV{MinLabel: labelWidth}
		k.Add("Client", "abox "+clean(c.Version))
		if c.Boxes != "" {
			boxes := tilde(clean(c.Boxes), c.Home)
			if c.Default != "" {
				boxes += v.p.Muted(" · default: ") + clean(c.Default)
			}
			k.Add("Boxes", boxes)
		}
		if c.Config != "" {
			k.Add("Config", tilde(clean(c.Config), c.Home))
		}
		v.block("THIS MACHINE", k)
		v.out = append(v.out, "")
	}
	title := "BOX  " + clean(or(d.Host, "this machine"))
	if d.Host != "" {
		title += " (this machine)"
	}
	if c := d.Client; c != nil {
		title = "BOX  " + clean(c.Box) + " · " + clean(c.Dest)
	}
	title += " · abox " + clean(d.Version)
	k := ui.KV{MinLabel: labelWidth}
	if d.Manifest.State == "invalid" {
		k.Add("Installed", v.p.Status("fail", "INVALID manifest "+clean(d.Manifest.Path)))
		v.block(title, k)
		return Status{Text: strings.Join(v.out, "\n") + "\n", InvalidManifest: true}
	}
	v.rows(&k)
	v.block(title, k)
	if v.verbose {
		v.out = append(v.out, "", v.p.Heading("DETAILS"))
		v.out = append(v.out, strings.Split(strings.TrimRight(render.Safe(Details(d, v.r)), "\n"), "\n")...)
	}
	rowFails := v.fails // the model's and the units' problems first
	v.fails = nil
	v.notes()
	v.fails = append(v.fails, rowFails...)
	v.out = append(v.out, "")
	for _, f := range v.fails {
		v.out = append(v.out, v.p.Mark(ui.Fail)+" "+f)
	}
	for _, w := range v.warns {
		v.out = append(v.out, v.p.Mark(ui.Warn)+" "+w)
	}
	if len(d.OtherHarnesses) > 0 {
		v.out = append(v.out, v.p.Muted("Each harness: "+v.hint("harness status")))
	}
	switch {
	case len(v.fails) > 0 || v.rowProblem:
		v.out = append(v.out, "Next: "+v.hint("doctor"))
		if !v.verbose {
			v.out = append(v.out, v.p.Muted("More detail: "+v.hint("status -v")))
		}
	case v.verbose:
		v.out = append(v.out, v.p.Muted("Checks: "+v.hint("doctor")))
	default:
		v.out = append(v.out, v.p.Muted("More detail: "+v.hint("status -v")+" · checks: "+v.hint("doctor")))
	}
	return Status{Text: strings.Join(v.out, "\n") + "\n"}
}

// chosen: how a client chose the box, when no -b named it; the default box says so either way.
func chosen(c *StatusClient) string {
	switch {
	case c.Chosen != "" && c.Chosen != "the default box":
		return " (" + c.Chosen + ")"
	case c.Default != "" && c.Default == c.Box:
		return " (default)"
	}
	return ""
}

// tilde: path below home as ~/….
func tilde(path, home string) string {
	if rest, ok := strings.CutPrefix(path, strings.TrimSuffix(home, "/")+"/"); home != "" && ok {
		return "~/" + rest
	}
	return path
}

// boxTilde: the admin's ~/.abox/config.json on the box as that, whatever its home.
func boxTilde(path string) string {
	if path != "" && box.AdminConfigPath(filepath.Dir(filepath.Dir(path))) == path {
		return box.AdminConfigPath("~")
	}
	return path
}

func (v *view) rows(k *ui.KV) {
	d := v.d
	if d.Manifest.State == "missing" {
		k.Add("Installed", v.p.Status("fail", "no")+" (missing "+clean(d.Manifest.Path)+")")
		v.fail("abox is not installed here (no %s). Run %s to check it", clean(d.Manifest.Path), v.hint("doctor"))
	}
	switch h := d.harness(); {
	case h != "" && len(d.OtherHarnesses) > 0: // the installed ones in the names' order, then the default by what it does
		names := slices.Concat([]string{h}, d.OtherHarnesses)
		slices.SortFunc(names, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
		k.Add("Harness", clean(strings.Join(names, ", "))+v.p.Muted(" · runs that name none: ")+clean(h)+v.authWords())
	case h != "":
		k.Add("Harness", clean(h)+v.authWords())
	case d.Harness != nil:
		k.Add("Harness", "none")
	}
	agents, runs, spend := d.summary()
	v.agentsNow, v.spendNow = agents, spend
	if agents != nil {
		k.Add("Agents", v.agents(agents, k.ValueWidth(v.inner())))
	}
	if runs != nil {
		k.AddLines("Runs", append([]string{runsWords(runs)}, v.lanes(k.ValueWidth(v.inner()))...)...)
	}
	if spend != nil {
		k.Add("Spend", v.spendWords(spend))
	}
	if models := v.models(k.ValueWidth(v.inner())); len(models) > 0 {
		k.AddLines("Models", models...)
	}
	if len(d.Extensions) > 0 {
		names := make([]string, 0, len(d.Extensions))
		for _, x := range d.Extensions {
			if x.Failed {
				names = append(names, v.p.Status("fail", "✗ "+clean(x.ID)))
				v.fail("Extension %s failed to apply. Run %s to see why", clean(x.ID), v.hint("ext status "+clean(x.ID)))
				continue
			}
			names = append(names, clean(x.Name))
		}
		k.Add("Extensions", strings.Join(names, v.p.Muted(" · ")))
	}
	for _, n := range d.Needs {
		adds := make([]string, len(n.Providers))
		for i, id := range n.Providers {
			adds[i] = v.hint("ext add " + clean(id))
		}
		add := strings.Join(adds, " or ")
		if add == "" {
			add = v.hint("ext add ID")
		}
		v.warn("This box has no %s, so no work starts. Run %s to add one", n.Thing(), add)
	}
	if c := d.Config; c != nil {
		where := ""
		if d.Client != nil {
			where = " on the box"
		}
		state := map[string]string{"valid": "valid", "invalid": v.p.Status("fail", "INVALID")}[c.State]
		if state == "" {
			state = "missing"
		}
		k.Add("Config", clean(boxTilde(c.Path))+where+" ("+state+")")
		if c.State == "invalid" {
			v.fail("%s%s is not valid. Run %s to see why", clean(boxTilde(c.Path)), where, v.hint("doctor"))
		}
	}
	if d.Manifest.State == "ok" && d.Deployed.State != "present" {
		v.fail("The configuration is not deployed (no %s). Run %s to check it", clean(d.Deployed.Path), v.hint("doctor"))
	}
	if d.Phase == 1 {
		k.Add("Phase", "the foundation only (no runtimes, secrets or units yet)")
		v.fail("Only the foundation is installed. Run %s to check it", v.hint("doctor"))
	}
}

// authWords: how the harness's runs authenticate, after its name.
func (v *view) authWords() string {
	a := v.d.Auth
	if a == nil {
		return ""
	}
	sep := v.p.Muted(" · ")
	providers := make([]string, len(a.Providers))
	for i, id := range a.Providers {
		providers[i] = clean(id)
	}
	switch a.Mode {
	case "sign-in":
		return sep + "signed in (subscription)"
	case "api-key":
		return sep + "API key"
	case "none":
		return sep + v.p.Status("warn", "no key")
	case "keys":
		if len(providers) == 1 {
			return sep + "key: " + providers[0]
		}
		if len(providers) > 1 {
			return sep + "keys: " + strings.Join(providers, ", ")
		}
	}
	return ""
}

// agents: the state, then the command that changes it; width is the value's (0 unbounded).
func (v *view) agents(a *StatusAgents, width int) string {
	doing := make([]string, len(a.Doing))
	for i, s := range a.Doing {
		doing[i] = clean(s)
	}
	dot := func(st string) string { return v.p.Status(st, "●") }
	state, cmd := "", ""
	switch a.State {
	case "working":
		state = dot("ok") + " working"
		if len(doing) > 0 {
			state += ": " + strings.Join(doing, " · ")
		}
	case "idle":
		state = dot("ok") + " idle"
	case "standby":
		state, cmd = dot("warn")+" standby", "end it: "+v.hint("standby off")
		if len(doing) > 0 {
			state += " · still working: " + strings.Join(doing, " · ")
		}
	case "waiting":
		state = dot("warn") + " waiting for " + clean(a.Detail) + ": starts no work"
	case "error":
		state = v.p.Status("fail", "✗ error")
	case "not-running":
		state, cmd = v.p.Status("fail", "✗ not running")+" ("+clean(a.Detail)+")", "start: "+v.hint("doctor --fix")
		v.rowProblem = true
	case "no-status":
		state = dot("") + " no status yet"
	case "needs-root":
		state, cmd = "the run state needs root", "read it: "+v.hint("status")
	default:
		state = dot("") + " " + clean(a.State)
	}
	if cmd == "" {
		return state
	}
	gap := max(stateWidth-ansi.StringWidth(state), 2)
	if width > 0 && ansi.StringWidth(state)+gap+ansi.StringWidth(cmd) > width {
		gap = 2
	}
	return state + strings.Repeat(" ", gap) + v.p.Muted(cmd)
}

// lanes: the runs in flight as rows (internal/lane), only on a terminal wide enough, so a script reads the counts alone.
func (v *view) lanes(width int) []string {
	if v.r == nil || !v.r.Terminal || v.width < lane.MinColumns {
		return nil
	}
	return lane.Rows{Paint: v.p, Width: width, Thread: func(r box.RunStatus) string { return clean(or(r.Thread, "?")) }}.Lines(v.d.daemonDoc().Runs)
}

func runsWords(r *StatusRuns) string {
	parts := []string{fmt.Sprintf("%d running", r.Running)}
	if r.Queued > 0 {
		parts = append(parts, fmt.Sprintf("%d queued", r.Queued))
	}
	if r.Slots > 0 {
		slots := fmt.Sprintf("%d slot", r.Slots)
		if r.Slots != 1 {
			slots += "s"
		}
		switch {
		case r.Problem != "":
			slots += " (one at a time: " + clean(r.Problem) + ")"
		case r.SetBy != "":
			slots += " (set by " + r.SetBy + ")"
		case r.LimitedBy != "":
			slots += " (limited by " + limitWord(clean(r.LimitedBy)) + ")"
		}
		parts = append(parts, slots)
	}
	return strings.Join(parts, " · ")
}

// limitWord: agentd's resource as people write it (RAM, CPU).
func limitWord(s string) string {
	switch s {
	case "ram", "cpu":
		return strings.ToUpper(s)
	}
	return s
}

func (v *view) spendWords(s *StatusSpend) string {
	sep := v.p.Muted(" · ")
	ref := ""
	if m := v.d.Model; m != nil {
		ref = clean(m.Ref)
	}
	switch {
	case s.Mode == "unlimited" && s.Why == "sign-in":
		return "unlimited" + sep + "the harness reports no cost on a sign-in"
	case s.Mode == "unlimited" && s.Why == "no-price":
		return "unlimited" + sep + ref + " has no price"
	case s.Mode == "unlimited":
		return "unlimited" + sep + "the harness reports no cost for " + ref
	}
	line := "today " + ofLimit(s.TodayUSD, s.LimitUSD)
	if s.Mode == "no-limit" {
		line += sep + "no limit"
	}
	switch {
	case s.RunUSD != "":
		line += sep + "this run " + ofLimit(s.RunUSD, s.RunLimitUSD)
	case s.InFlight > 1:
		line += sep + fmt.Sprintf("%d runs in flight", s.InFlight)
	}
	return line
}

// ofLimit: "$0.42 of $15.00", or "$0.42" with no cap.
func ofLimit(spent, limit string) string {
	if limit == "" {
		return render.USDString(spent)
	}
	return render.USDString(spent) + " of " + render.USDString(limit)
}

// models: the seven roles as a table (role, model, variant); a role on the default says "= default", muted.
// With no harness no model can be set: the row says so, and the box's
// needs name the command that adds one.
func (v *view) models(width int) []string {
	d := v.d
	if d.Harness != nil && *d.Harness == "" {
		return []string{"none, because no harness is installed"}
	}
	roles := d.Models
	if len(roles) == 0 {
		if d.Model != nil {
			return []string{"default  " + v.p.Status("fail", "not set")}
		}
		return nil
	}
	t := ui.Table{Columns: []ui.Column{{}, {Flex: true}, {}}}
	for _, r := range roles {
		switch {
		case r.UsesDefault:
			t.Row(clean(r.Role), v.p.Muted("= default"), "")
		case r.Ref == "":
			t.Row(clean(r.Role), v.p.Status("fail", "not set"), "")
		default:
			t.Row(clean(r.Role), clean(r.Ref), clean(r.Variant))
		}
	}
	return t.Lines(width, v.p)
}
