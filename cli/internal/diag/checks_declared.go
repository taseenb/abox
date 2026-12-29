package diag

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The checks of the installed extensions, one line each: every unit abox wrote or its packages bring is active, and
// each command check exits 0 (run as its hooks run, which only root can).

const probeWait = 5 * time.Second

func (d *Doctor) checkDeclared() {
	m := d.manifestInfo()
	if !m.exists || !m.read {
		return
	}
	records, err := ext.StateOf(&m.in)
	if err != nil || len(records) == 0 {
		return
	}
	cat, _ := apply.CatalogWithOutside(d.s.FS, d.p.Tree, d.p)
	d.checkContainerDNS(records, cat)
	var desired ext.Desired
	cfg := d.deployedInfo().cfg
	if cfg != nil {
		desired, _ = ext.DesiredOf(cat, cfg)
	}
	active := apply.HarnessAt(d.s.FS, d.p)
	for _, id := range records.IDs() {
		man, rec := cat[id], records[id]
		if rec.Status != ext.StatusInstalled || man == nil {
			continue
		}
		options := desired[id]
		if options == nil {
			options, _ = ext.Resolve(man.Options, nil, id)
		}
		for _, u := range extUnits(rec, man) {
			status, detail := d.unitActive(u)
			d.check(status, "extension "+id, detail)
		}
		switch {
		case len(man.Checks) > 0 && ext.IsHarness(man) && id != active && (cfg == nil || cfg.Extension(id) == nil):
			// every harness the configuration holds is rendered and checked; one it no longer holds renders nothing
			d.check(StatusOK, "extension "+id, "checks: skipped (not in the configuration)")
		default:
			for n := range man.Checks {
				status, detail := d.commandCheck(cat, man, n, options)
				d.check(status, "extension "+id, detail)
			}
		}
		for _, name := range records[id].PluginNames() {
			status, detail := d.pluginCheck(ext.RecordedOr(rec, man), name)
			d.check(status, "extension "+id, detail)
		}
		if banks := projectBanks(ext.RecordedOr(rec, man), active, cfg, d.renames()); len(banks) > 0 {
			d.check(StatusOK, "extension "+id, "each project uses its own bank: "+strings.Join(banks, ", "))
		}
		d.checkComposeExtension(man, options)
		d.checkContracts(id, man, options)
	}
}

// projectBanks: the banks m's plugins for harness h give the configured projects (a project slot's root, on the bank
// of its first name, box.ProjectBank), each once, in the configuration's order; none without a project or a plugin
// that maps the projects' folders.
func projectBanks(m *ext.Manifest, h string, cfg *box.Config, renames []box.ProjectRename) []string {
	if cfg == nil || h == "" {
		return nil
	}
	var banks []string
	for _, pl := range m.HarnessPlugins(h) {
		if pl.Config == nil || pl.Config.Folders == nil {
			continue
		}
		for _, p := range cfg.MemberProjects() {
			if bank := pl.Config.Folders.NameOf(cfg.ProjectBank(renames, p.Name)); !slices.Contains(banks, bank) {
				banks = append(banks, bank)
			}
		}
	}
	return banks
}

// pluginCheck: m's plugin for the active harness is in its configuration's plugins and its entry imports as the agents
// (a command check cannot: the sandbox hides the homes). Only root can import as the agents.
func (d *Doctor) pluginCheck(m *ext.Manifest, name string) (string, string) {
	home := d.ab.Agents().Home
	p := m.Plugin(name)
	if p == nil || home == "" {
		return StatusFail, "plugin " + name + ": its manifest or the agents' home is missing"
	}
	dir := ext.InHome(home, p.Dir)
	if config, h := d.harnessConfigFile(); config != "" && givesPlugin(m, h, name) && !d.pluginListed(config, dir) {
		return StatusFail, "plugin " + name + ": " + config + " does not list " + dir + " in its plugins. Run sudo abox config sync to render it"
	}
	if !d.root {
		return StatusWarn, "plugin " + name + ": not checked. Run sudo abox doctor to check it"
	}
	id, err := d.ab.ImportAsAgents(p.EntryFile(home))
	switch {
	case err != nil:
		return StatusFail, "plugin " + name + ": " + err.Error()
	case id != "":
		return StatusOK, "plugin " + name + " imports as the agents (" + id + ")"
	}
	return StatusOK, "plugin " + name + " imports as the agents"
}

// harnessConfigFile: the active harness's configuration file ("" for none) and its id.
func (d *Doctor) harnessConfigFile() (string, string) {
	m := apply.ActiveHarnessManifest(d.s.FS, d.p)
	if m == nil || m.HarnessProfile() == nil || m.HarnessProfile().Admin == nil {
		return "", ""
	}
	if f := m.HarnessProfile().Admin.File("config"); f != "" {
		return filepath.Join(apply.HarnessConfigDir(d.p, m.ID), f), m.ID
	}
	return "", m.ID
}

// givesPlugin: m's block for harness h gives plugin name (another harness's plugin is never in h's configuration).
func givesPlugin(m *ext.Manifest, h, name string) bool {
	for _, p := range m.HarnessPlugins(h) {
		if p.Name == name {
			return true
		}
	}
	return false
}

// pluginListed: the harness's configuration file's plugins has dir.
func (d *Doctor) pluginListed(config, dir string) bool {
	data, err := d.s.FS.ReadFileLimit(config, 4<<20)
	if err != nil {
		return false
	}
	doc, err := box.ParseDoc(box.StripJSONC(data))
	if err != nil {
		return false
	}
	list, _ := box.FieldOf(doc, "plugins").([]any)
	return slices.Contains(list, any(dir))
}

// commandCheck runs m's n-th check as m's hooks run; a failure shows the last of its output, as does an export check's
// warning.
func (d *Doctor) commandCheck(cat ext.Catalog, m *ext.Manifest, n int, options map[string]any) (string, string) {
	c := m.Checks[n]
	program := checkProgram(c)
	if !d.root || d.opt.CommandCheck == nil {
		return StatusWarn, program + ": not checked. Run sudo abox doctor to check it"
	}
	cmd, done, err := d.opt.CommandCheck(d.ctx, d.ab, cat, m, n, options)
	if err != nil {
		return StatusFail, "command check: " + err.Error()
	}
	out := &tailBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	start := d.s.Now()
	res, err := d.s.Runner.Run(d.ctx, cmd)
	done()
	timeout := c.CommandTimeout()
	shown := ""
	if text := out.text(); text != "" {
		shown = ": " + text
	}
	switch {
	case err == nil && res.OK():
		return StatusOK, program + " exits 0"
	case err == nil && c.Command == nil && res.ExitCode == ext.CheckWarnExit && res.Signal == "":
		// an export check's warning, through abox's runner (its text is the output)
		return StatusWarn, program + shown
	case d.s.Now().Sub(start) >= time.Duration(timeout)*time.Second:
		return StatusFail, fmt.Sprintf("%s did not finish in %d s and was stopped%s", program, timeout, shown)
	case err != nil:
		return StatusFail, program + " did not run: " + err.Error()
	case res.Signal != "":
		return StatusFail, program + " was stopped (" + res.Signal + ")" + shown
	}
	return StatusFail, fmt.Sprintf("%s exits %d%s", program, res.ExitCode, shown)
}

// checkProgram: a command check's name on its line, its first word (and script for {{node}}).
func checkProgram(c ext.Probe) string {
	words := c.Command
	if words == nil {
		return "checks." + c.Name
	}
	if words[0] == "{{node}}" && len(words) > 1 {
		return words[0] + " " + strings.TrimPrefix(words[1], "{{ext.dir}}/")
	}
	return words[0]
}

// checkOutputMax bounds what a failed command check's line shows of its output.
const checkOutputMax = 2048

// tailBuffer keeps the last checkOutputMax bytes written to it.
type tailBuffer struct {
	b   []byte
	cut bool
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if over := len(t.b) - checkOutputMax; over > 0 {
		t.b, t.cut = t.b[over:], true
	}
	return len(p), nil
}

// text: the output's lines cleaned for the terminal, joined by " | ", "…" first when its start is cut.
func (t *tailBuffer) text() string {
	var lines []string
	for _, l := range strings.Split(string(runeStart(t.b)), "\n") {
		if l = strings.TrimSpace(render.Line(l)); l != "" {
			lines = append(lines, l)
		}
	}
	const ellipsis = "…"
	text := strings.Join(lines, " | ")
	if !t.cut && len(text) <= checkOutputMax {
		return text
	}
	if keep := checkOutputMax - len(ellipsis); len(text) > keep {
		text = string(runeStart([]byte(text[len(text)-keep:])))
	}
	return ellipsis + text
}

// runeStart drops the bytes of a character cut at b's start.
func runeStart(b []byte) []byte {
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
	}
	return b
}

// extUnits: the system units the doctor checks for rec, its contracts' socket units left out, sorted.
func extUnits(rec ext.Installed, m *ext.Manifest) []string {
	var out []string
	if p := m.Packages; p != nil {
		out = append(out, p.Units...)
	}
	for _, u := range rec.All().Units {
		if _, socket := m.SocketService(u); !socket {
			out = append(out, u)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (d *Doctor) unitActive(u string) (string, string) {
	switch st := sys.SystemctlWord(d.ctx, d.s.Runner, "is-active", u); {
	case st == "active":
		return StatusOK, u + " is active"
	case st == "inactive" && d.idle(u):
		return StatusOK, u + " is " + apply.IdleWords
	case st == "":
		return StatusFail, u + " is not known to systemd"
	default:
		return StatusFail, u + " is " + st + ". Run sudo systemctl status " + u + " to see why"
	}
}

// renames: the projects' renames the render reads (none when the file cannot be read: the render then fails and says
// why).
func (d *Doctor) renames() []box.ProjectRename {
	renames, _ := box.ReadProjectRenames(d.s.FS.ReadFile, d.p)
	return renames
}
