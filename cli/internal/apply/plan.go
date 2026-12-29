package apply

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The plan as data: what applying a configuration would change, read by every face (`config sync --json`, the web's
// plan panel). Its digest names what was planned: an apply given it (Box.Expect) refuses a changed input (ErrStale).

var ErrStale = errors.New("the configuration changed since its plan. Plan it again")

const (
	PlanNew        = "new"
	PlanIdentical  = "identical"
	PlanLayoutOnly = "layout-only"
	PlanChanged    = "changed"
)

const planDiffMax = 60

type Plan struct {
	Source     string        `json:"source"`
	BaseDigest string        `json:"base_digest"`
	Digest     string        `json:"digest,omitempty"`
	Valid      bool          `json:"valid"`
	Problems   []box.Problem `json:"problems"`
	Deployed   string        `json:"deployed,omitempty"`
	State      string        `json:"state,omitempty"`
	Diff       []string      `json:"diff"`
	Repos      struct {
		Added   []string `json:"added"`
		Removed []string `json:"removed"`
	} `json:"repos"`
	// Projects: the names of the projects added, removed and changed (members or fields) against the deployed file.
	Projects struct {
		Added   []string `json:"added"`
		Removed []string `json:"removed"`
		Changed []string `json:"changed"`
	} `json:"projects"`
	Visibility *PlanVisibility `json:"visibility,omitempty"`
	Admin      *PlanAdmin      `json:"admin,omitempty"`
	Prompts    *PlanPrompts    `json:"prompts,omitempty"`
	Harness    PlanHarness     `json:"harness"`
	// Harnesses: the other harnesses' sections, the configuration's beside its default (none: left out)
	Harnesses       []PlanHarness `json:"harnesses,omitempty"`
	Slots           *PlanSlots    `json:"slots,omitempty"`
	Units           []UnitAction  `json:"units"`
	Extensions      []ext.Change  `json:"extensions"`
	ExtensionErrors []string      `json:"extension_errors,omitempty"`

	said []string
	read string
}

type PlanVisibility struct {
	Public  []string `json:"public"`
	Private []string `json:"private"`
}

type PlanAdmin struct {
	Source  string            `json:"source"`
	Present bool              `json:"present"`
	Changes []PlanLayerChange `json:"changes"`
}

type PlanLayerChange struct {
	Op   string `json:"op"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type PlanSlots struct {
	From int `json:"from"`
	To   int `json:"to"`
}

func (b *Config) PlanFor(source string) *Plan {
	p := &Plan{Source: source}
	data, err := b.S.FS.ReadFile(source)
	if err != nil {
		p.fail("", fmt.Sprintf("no admin configuration at %s. Run the installer first", source), "ERROR: no admin configuration at "+source+". Run the installer first")
		return p.lists()
	}
	return b.planData(source, source, data).lists()
}

func (b *Config) PlanStaged(name, staged string) *Plan {
	data, err := b.S.FS.ReadFile(staged)
	if err != nil {
		p := &Plan{Source: name}
		p.fail("", fmt.Sprintf("could not read the staged configuration: %v", err), "ERROR: could not read the staged configuration")
		return p.lists()
	}
	return b.planData(name, staged, data).lists()
}

// lists sets every list of the plan so its JSON has [] for nothing, never null.
func (p *Plan) lists() *Plan {
	for _, l := range []*[]string{&p.Diff, &p.Repos.Added, &p.Repos.Removed, &p.Projects.Added, &p.Projects.Removed,
		&p.Projects.Changed} {
		if *l == nil {
			*l = []string{}
		}
	}
	p.Harness.lists()
	for i := range p.Harnesses {
		p.Harnesses[i].lists()
	}
	if p.Problems == nil {
		p.Problems = []box.Problem{}
	}
	if p.Extensions == nil {
		p.Extensions = []ext.Change{}
	}
	if p.Units == nil {
		p.Units = []UnitAction{}
	}
	for i := range p.Units {
		if p.Units[i].Why == nil {
			p.Units[i].Why = []string{}
		}
	}
	if pp := p.Prompts; pp != nil {
		if pp.Changes == nil {
			pp.Changes = []PlanPrompt{}
		}
		if pp.Warnings == nil {
			pp.Warnings = []string{}
		}
		for i := range pp.Changes {
			if pp.Changes[i].Diff == nil {
				pp.Changes[i].Diff = []string{}
			}
		}
	}
	return p
}

func (b *Config) planData(name, source string, data []byte) *Plan {
	p := &Plan{Source: name, BaseDigest: digestOf(data), read: source}
	doc, problems, lines := checkProblems(name, data)
	cfg := box.ConfigFrom(doc)
	if lines == nil {
		if lines = CheckExtensions(b.S.FS, b.Src, b.P, name, cfg); lines != nil {
			problems = problemsOf(lines[1:])
		}
	}
	if lines == nil && b.ExtensionsCheck != nil {
		if lines = b.ExtensionsCheck(cfg); lines != nil {
			problems = problemsOf(lines)
		}
	}
	if lines != nil {
		p.Problems, p.said = problems, lines
		return p
	}
	layer, said, err := b.readSourceAdmin(source)
	switch {
	case err != nil:
		p.fail("", err.Error(), "ERROR: "+err.Error())
		return p
	case said != nil:
		p.Problems, p.said = problemsOf(said), said
		return p
	}
	prompts, said, warnings, err := b.readSourcePrompts()
	switch {
	case err != nil:
		p.fail("", err.Error(), "ERROR: "+err.Error())
		return p
	case said != nil:
		p.Problems, p.said = problemsOf(said), said
		return p
	}
	b.buildPlan(p, data, layer, prompts, warnings)
	return p
}

func (p *Plan) fail(path, message, said string) {
	p.Problems = append(p.Problems, box.Problem{Path: path, Message: message})
	p.said = append(p.said, said)
}

func checkProblems(name string, data []byte) (any, []box.Problem, []string) {
	doc, lines := box.CheckConfig(name, data)
	if lines == nil {
		return doc, nil, nil
	}
	if doc == nil {
		return nil, []box.Problem{{Message: "invalid JSON"}}, lines
	}
	problems := box.Validate(doc)
	for i := range problems {
		problems[i].Path = box.NormalPath(problems[i].Path)
	}
	return doc, problems, lines
}

// SaidProblems formats a check's problems about name: a first line naming the file, then the problems indented; a
// single line is the problem itself.
func SaidProblems(name string, lines []string) []box.Problem {
	switch {
	case len(lines) == 0:
		return nil
	case name == "":
		return problemsOf(lines)
	case len(lines) == 1:
		return []box.Problem{{Message: strings.TrimPrefix(lines[0], name+": ")}}
	}
	return problemsOf(lines[1:])
}

func problemsOf(lines []string) []box.Problem {
	out := make([]box.Problem, 0, len(lines))
	for _, l := range lines {
		out = append(out, box.ProblemOf(strings.TrimSpace(strings.TrimPrefix(l, "ERROR: "))))
	}
	return out
}

// Compare compares the admin's configuration with the deployed copy: its state and, for a change, the unified diff in
// jq -S order. Same values in another layout are layout-only; non-JSON compares by lines.
func Compare(deployedName, sourceName string, old, src []byte, present bool) (string, []string) {
	switch {
	case !present:
		return PlanNew, nil
	case bytes.Equal(old, src):
		return PlanIdentical, nil
	}
	lines := UnifiedDiff(deployedName, sourceName, valueLines(old), valueLines(src))
	if lines == nil {
		return PlanLayoutOnly, nil
	}
	if len(lines) > planDiffMax {
		lines = lines[:planDiffMax]
	}
	return PlanChanged, lines
}

func (b *Config) buildPlan(p *Plan, src []byte, layer *AdminSet, prompts *box.PromptSet, warnings []string) {
	p.Valid = true
	deployed := b.P.ConfigDeployed
	p.Deployed = deployed
	old, present := b.deployed()
	p.Digest = b.digest(src, layer, prompts)
	var diff []string
	if p.State, diff = Compare(deployed, p.Source, old, src, present); diff != nil {
		p.Diff = diff
	}
	oldRepos, newRepos := slugs(old), slugs(src)
	p.Repos.Added, p.Repos.Removed = minus(newRepos, oldRepos), minus(oldRepos, newRepos)
	p.Projects.Added, p.Projects.Removed, p.Projects.Changed = projectChanges(old, src)
	p.Visibility = b.visibilityOf(src)
	if layer != nil {
		p.Admin = b.adminPlan(layer)
		b.planAdmin = layer
		defer func() { b.planAdmin = nil }()
	}
	read := p.read
	if read == "" {
		read = p.Source
	}
	p.Harness, p.Harnesses = b.harnessPlans(read)
	if prompts != nil {
		p.Prompts, _ = b.promptsPlan(prompts, warnings)
	}
	p.Slots = b.slotsChange(src)
	if b.ExtensionsPlan != nil {
		if doc, err := box.ParseDoc(src); err == nil {
			p.Extensions, p.ExtensionErrors = b.ExtensionsPlan(box.ConfigFrom(doc))
		}
	}
	p.Units = b.planUnits(p, old, src)
}

// planUnits: SettleCore's decision for each core unit under src's apply: the inputs the plan changes, those changed
// since its record, and what is owed.
func (b *Config) planUnits(p *Plan, old, src []byte) []UnitAction {
	records := b.coreRecords()
	units := b.coreUnits()
	// the harness's restart paths as the planned render answers them, when it is the box's harness (a switch starts the next)
	if h := p.Harness; h.ID != "" && h.Dir != "" && h.State != HarnessInvalid && h.ID == HarnessAt(b.S.FS, b.P) && len(units) > 0 && units[0].RunsUse {
		units[0].RestartInputs = []string{ext.InputProviderEnv}
		for _, rel := range restartPaths(h.r) {
			units[0].RestartInputs = append(units[0].RestartInputs, harnessInput(h.ID, rel))
		}
	}
	cat, _ := Catalog(b.S.FS, b.Src, b.P)
	addsOrRemoves := func(has func(m *ext.Manifest) bool) bool {
		return slices.ContainsFunc(p.Extensions, func(c ext.Change) bool {
			m := cat[c.ID]
			return (c.Action == ext.ActionInstall || c.Action == ext.ActionRemove) && m != nil && has(m)
		})
	}
	extPlugins := addsOrRemoves(func(m *ext.Manifest) bool { return len(m.AllPlugins()) > 0 })
	server, agentd, slots := b.limitsChange(src)
	planned := map[string]bool{
		ext.InputConfigAgentd:   len(agentdKeyChanges(old, src)) > 0,
		ext.InputCapacityAgentd: b.capacityChanges(src),
		ext.InputProviders:      addsOrRemoves(func(m *ext.Manifest) bool { return len(m.Provides) > 0 }),
	}
	// each provider-env the apply writes (the default's is InputProviderEnv, another harness's its own file's)
	if doc, err := box.ParseDoc(src); err == nil {
		for _, e := range b.providerEnvs(box.ConfigFrom(doc)) {
			now, _ := b.S.FS.ReadFile(e.path)
			planned[ext.InputFile+filepath.Base(e.path)] = !bytes.Equal(now, e.body)
		}
	}
	if len(units) > 0 && units[0].RunsUse && extPlugins {
		for _, k := range units[0].RestartInputs {
			planned[k] = k != ext.InputProviderEnv
		}
	}
	for _, h := range append([]PlanHarness{p.Harness}, p.Harnesses...) {
		if h.Dir == "" {
			continue
		}
		for _, c := range units {
			for _, k := range c.Inputs() {
				rel, ok := strings.CutPrefix(k, ext.InputFile)
				if inDir, err := filepath.Rel(filepath.Base(h.Dir), filepath.FromSlash(rel)); ok && err == nil && filepath.IsLocal(inDir) && h.Touches(filepath.ToSlash(inDir)) {
					planned[k] = true
				}
			}
		}
	}
	var out []UnitAction
	restarted := ""
	for _, c := range units {
		if !b.unitInstalled(c.Unit) {
			continue
		}
		rec := records[c.Unit]
		now := b.CoreInputs(c)
		limits := (c.RunsUse && server) || (c.Unit == agentUnit && agentd)
		changed := map[string]string{}
		for _, k := range c.Inputs() {
			switch {
			case rec.Inputs != nil && rec.Inputs[k] != now[k], planned[k]:
				changed[k] = now[k] + " changed"
			case k == ext.InputUnit && limits:
				changed[k] = now[k] + " changed"
			}
		}
		was := make(map[string]string, len(now))
		maps.Copy(was, now)
		action, kinds := decide(c, was, mergeInputs(now, changed), rec.Owed)
		why := whyWords(kinds, old, src)
		if i := slices.Index(kinds, ext.InputUnit); i >= 0 && limits && slots != "" && (rec.Inputs == nil || rec.Inputs[ext.InputUnit] == now[ext.InputUnit]) {
			why[i] = "slots " + slots
		} else if c.RunsUse && limits && slots != "" {
			action, why = ActionRestart, append(why, "slots "+slots)
		}
		if rec.Owed != "" {
			why = append(why, WhyOwed)
		}
		if action == ActionNone && restarted != "" && c.Reloads {
			action, why = ActionReload, []string{restarted + " restarts"}
		}
		if action == ActionRestart && socketActivated(b.Box, c.Unit) && sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", c.Unit) != nil {
			action, why = ActionNone, nil
		}
		a := UnitAction{Unit: c.Unit, Action: action, Why: why}
		if action == ActionRestart {
			if n := runsUsing(b.Box, c, false); n > 0 {
				a.Action, a.Runs = ActionOwed, n
			} else {
				restarted = c.Unit
			}
		}
		out = append(out, a)
	}
	return out
}

func mergeInputs(now, changed map[string]string) map[string]string {
	out := make(map[string]string, len(now))
	maps.Copy(out, now)
	maps.Copy(out, changed)
	return out
}

func (p *Plan) OK() bool { return p.Valid }

// Deploys: whether applying the plan changes the box: the configuration's values differ from the deployed copy's, or
// its admin files, prompts, slots, harnesses, units or extensions have something to do. An edit that leaves the admin's
// file as it was still deploys what an earlier edit left undeployed.
func (p *Plan) Deploys() bool {
	if p.State != PlanIdentical && p.State != PlanLayoutOnly || p.Slots != nil || len(p.Extensions) > 0 ||
		p.Admin != nil && len(p.Admin.Changes) > 0 || p.Prompts != nil && len(p.Prompts.Changes) > 0 {
		return true
	}
	for _, h := range append([]PlanHarness{p.Harness}, p.Harnesses...) {
		if h.State == HarnessNew || h.State == HarnessChanged {
			return true
		}
	}
	for _, u := range p.Units {
		if u.Action != ActionNone {
			return true
		}
	}
	return false
}

// PrintPlan: each line of the plan where its heading goes (Info: the details of a quiet command's output).
func (b *Config) PrintPlan(p *Plan) {
	if !p.Valid {
		b.say(p.said)
		return
	}
	out := sys.DetailsOf(b.S.Out)
	switch p.State {
	case PlanNew:
		b.Info("would deploy a new config to %s", p.Deployed)
	case PlanIdentical:
		b.Info("deployed config is already identical")
	case PlanLayoutOnly:
		b.Info("the deployed config differs only in its layout. The values are the same")
	case PlanChanged:
		b.Info("differences to deploy:")
		for _, l := range p.Diff {
			fmt.Fprintf(out, "    %s\n", l)
		}
	}
	if len(p.Repos.Added) > 0 {
		b.Info("would add repositories: %s", strings.Join(p.Repos.Added, ","))
	}
	if len(p.Repos.Removed) > 0 {
		b.Info("would remove repositories: %s", strings.Join(p.Repos.Removed, ","))
	}
	for _, x := range []struct {
		verb  string
		names []string
	}{{"add", p.Projects.Added}, {"remove", p.Projects.Removed}, {"change", p.Projects.Changed}} {
		if len(x.names) > 0 {
			b.Info("would %s projects: %s", x.verb, strings.Join(x.names, ","))
		}
	}
	if v := p.Visibility; v != nil {
		b.Warn("%s Public: %s; private: %s.", box.VisibilityWarning, strings.Join(v.Public, ", "), strings.Join(v.Private, ", "))
	}
	if la := p.Admin; la != nil {
		switch {
		case len(la.Changes) > 0:
			b.Info("your admin files (%s):", la.Source)
			for _, c := range la.Changes {
				fmt.Fprintf(out, "    %s %s %s\n", c.Op, c.Kind, c.Name)
			}
		case la.Present:
			b.Info("your admin files are unchanged")
		}
	}
	if p.Prompts != nil {
		b.printPrompts(p.Prompts)
	}
	b.printHarnessPlan(p.Harness)
	for _, h := range p.Harnesses {
		b.printHarnessPlan(h)
	}
	for _, a := range p.Units {
		b.Info("%s", a.Line())
	}
	for _, e := range p.ExtensionErrors {
		fmt.Fprintf(b.S.Err, "ERROR: %s\n", e)
	}
	ext.Write(p.Extensions, func(line string) { fmt.Fprintln(out, strings.TrimRight(line, " ")) })
}

// PlanDigest covers the configuration's bytes, the admin tree, the deployed configuration and the extensions' lines,
// each length-framed so no two inputs read alike.
func PlanDigest(src []byte, layer *AdminSet, deployed []byte, present bool, extensions []byte) string {
	h := sha256.New()
	frame(h, "config", src)
	if layer == nil {
		frame(h, "layer-a", nil)
	} else {
		files := layer.Files()
		frame(h, "layer-a", []byte(fmt.Sprint(len(files))))
		for _, f := range files {
			frame(h, fmt.Sprintf("%d:%s", f.Kind, f.Path), f.Data)
		}
	}
	if present {
		frame(h, "deployed", deployed)
	} else {
		frame(h, "no-deployed", nil)
	}
	frame(h, "extensions", extensions)
	return hex.EncodeToString(h.Sum(nil))
}

func (b *Config) digest(src []byte, layer *AdminSet, prompts *box.PromptSet) string {
	old, present := b.deployed()
	d := PlanDigest(src, layer, old, present, b.extensionLines(src))
	if extra := b.promptsDigest(prompts); extra != nil {
		return digestOf([]byte(d + ":" + hex.EncodeToString(extra)))
	}
	return d
}

func (b *Config) deployed() ([]byte, bool) {
	old, err := b.S.FS.ReadFile(b.P.ConfigDeployed)
	info, serr := b.S.FS.Stat(b.P.ConfigDeployed)
	if serr != nil || !info.Mode().IsRegular() || err != nil {
		return nil, false
	}
	return old, true
}

// extensionLines are the configured and recorded extensions as `ID NUL ORIGIN NUL DIGEST LF`, sorted: any manifest or
// payload byte changed between plan and apply makes the apply stale.
func (b *Config) extensionLines(src []byte) []byte {
	ids := map[string]bool{}
	if doc, err := box.ParseDoc(src); err == nil {
		for _, e := range box.ConfigFrom(doc).Extensions {
			ids[e.ID] = true
		}
	}
	state := ext.State{}
	if in, err := box.LoadInstance(b.S.FS, b.P.Instance); err == nil {
		if s, err := ext.StateOf(in); err == nil {
			state = s
		}
	}
	for id := range state {
		ids[id] = true
	}
	if len(ids) == 0 {
		return nil
	}
	cat, _ := Catalog(b.S.FS, b.Src, b.P)
	var lines []string
	for id := range ids {
		origin, digest := "", ""
		if m := cat[id]; m != nil {
			origin = m.Origin
			if d, err := ext.TreeDigest(b.S.FS, m.Dir); err != nil {
				digest = "error: " + err.Error()
			} else {
				digest = d
			}
		} else if inst, ok := state[id]; ok {
			origin, digest = inst.Origin, inst.Digest
		}
		lines = append(lines, id+"\x00"+origin+"\x00"+digest+"\n")
	}
	sort.Strings(lines)
	return []byte(strings.Join(lines, ""))
}

func frame(h hash.Hash, label string, data []byte) {
	fmt.Fprintf(h, "%d:%s:%d:", len(label), label, len(data))
	h.Write(data)
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (b *Config) stale(digest string, data []byte, layer *AdminSet, prompts *box.PromptSet) bool {
	return b.digest(data, layer, prompts) != digest
}

// slotsChange: how the slots change under src's limits.max_parallel_runs when that changes the server unit's limits.
func (b *Config) slotsChange(src []byte) *PlanSlots {
	old, next := b.nextCapacity(src)
	if next == nil {
		return nil
	}
	was, will := box.UnitLimitsOf(old), box.UnitLimitsOf(next)
	if was.ServerTasks == will.ServerTasks && was.ServerMemory == will.ServerMemory && was.ServerCPU == will.ServerCPU {
		return nil
	}
	return &PlanSlots{From: old.Slots, To: next.Slots}
}

// nextCapacity: the box's capacity and src's result (nil when either is unknown or src does not say).
func (b *Config) nextCapacity(src []byte) (*box.Capacity, *box.Capacity) {
	old := b.capacity()
	if old == nil {
		return nil, nil
	}
	doc, err := box.ParseDoc(src)
	if err != nil {
		return old, nil
	}
	override, ok := box.ConfigFrom(doc).Limits.MaxParallelRuns.Override()
	if !ok {
		return old, nil
	}
	next := *old
	next.Override, next.Slots = override, old.Computed
	if override > 0 {
		next.Slots = override
	}
	return old, &next
}

// limitsChange: whether src's slots change the server's and agentd's unit limits, and the change ("2 to 3", "" if same).
func (b *Config) limitsChange(src []byte) (server, agentd bool, slots string) {
	old, next := b.nextCapacity(src)
	if next == nil {
		return false, false, ""
	}
	was, will := box.UnitLimitsOf(old), box.UnitLimitsOf(next)
	server = was.ServerTasks != will.ServerTasks || was.ServerMemory != will.ServerMemory || was.ServerCPU != will.ServerCPU
	agentd = was.AgentdTasks != will.AgentdTasks
	if old.Slots != next.Slots {
		slots = fmt.Sprintf("%d to %d", old.Slots, next.Slots)
	}
	return server, agentd, slots
}

// capacityChanges: src changes what agentd reads of capacity.json.
func (b *Config) capacityChanges(src []byte) bool {
	old, next := b.nextCapacity(src)
	return next != nil && (old.Slots != next.Slots || old.Override != next.Override)
}
