package extflow

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// Consent is what an admin approves before an outside extension is added; the box builds it (Stage), DrawConsent draws
// it. A refusal is OK false with its problems. Every string from the source is untrusted: DrawConsent cleans each.
type Consent struct {
	OK          bool           `json:"ok"`
	Problems    []string       `json:"problems,omitempty"`
	ID          string         `json:"id,omitempty"`
	Version     string         `json:"version,omitempty"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Source      *ConsentSource `json:"source,omitempty"`
	Digest      string         `json:"digest,omitempty"`
	Back        string         `json:"back,omitempty"` // --back's "back to VERSION (the tree kept from before the update of DATE)"
	// Staged names the tree waiting for consent on the box: `ext add ID --staged STAGED` installs it.
	Staged string       `json:"staged,omitempty"`
	Files  int          `json:"files,omitempty"`
	Bytes  int64        `json:"bytes,omitempty"`
	Icon   *ConsentIcon `json:"icon,omitempty"`
	// Risk: the tree's level and reasons; a root-equivalent one needs the gate (RootEquivalent).
	Risk *ext.Risk `json:"risk,omitempty"`
	// Provides, Consumes: the contracts it provides and consumes, each with its risk text ("trigger@1: can start agent runs").
	Provides []string       `json:"provides,omitempty"`
	Consumes []string       `json:"consumes,omitempty"`
	AsRoot   *AsRoot        `json:"as_root,omitempty"`
	Agents   *ConsentAgents `json:"agents,omitempty"`
	// Page: its web page (shown in Settings) and what it may ask of the admin helper.
	Page *ConsentPage `json:"page,omitempty"`
	// Ops: its admin operations, a heading and a line each (ext.Manifest.OpLines).
	Ops   []string      `json:"ops,omitempty"`
	Texts []ConsentText `json:"texts,omitempty"`
	// Others: the tree's files not shown in full, with sizes and sorted by name.
	Others []ConsentFile `json:"others,omitempty"`
	Plan   *apply.Plan   `json:"plan,omitempty"`
	// Warnings: what this box changes about the extension (HostWarnings).
	Warnings []string `json:"warnings,omitempty"`
	// Options: the options still to fill (ToFill), a stage's only: the web's dialog asks for them.
	Options []ConsentOption `json:"options,omitempty"`
	// Diff: an update's changes against the installed tree; Unchanged says they are the same.
	Diff      *ConsentDiff `json:"diff,omitempty"`
	Unchanged bool         `json:"unchanged,omitempty"`
}

func Refused(problems ...string) *Consent { return &Consent{Problems: problems} }

// RootEquivalent: the tree needs the gate: its id typed, or --allow-root-equivalent with --yes.
func (c *Consent) RootEquivalent() bool { return c.Risk != nil && c.Risk.Level == ext.RiskRoot }

// HostWarnings: what the consent says about this box beside the tree. An extension whose services have the network
// resolves no name on a box whose resolver is on its loopback (dnsmasq on 127.0.0.1): the sandbox closes the loopback
// except systemd-resolved's stubs.
func HostWarnings(fsys interface{ ReadFile(string) ([]byte, error) }, p box.Paths, m *ext.Manifest) []string {
	if !servicesNetwork(m) {
		return nil
	}
	conf, err := fsys.ReadFile(p.Root + "/etc/resolv.conf")
	if err != nil {
		return nil
	}
	var out []string
	for _, ns := range ext.LoopbackResolvers(string(conf)) {
		out = append(out, fmt.Sprintf("this box resolves names through %s, on its loopback, which the sandbox closes. The "+
			"extension's services with the network cannot resolve names. Only systemd-resolved's %s are open", ns,
			strings.Join(ext.SandboxStubs, " and ")))
	}
	return out
}

func servicesNetwork(m *ext.Manifest) bool {
	for _, s := range m.Services {
		if s.Network {
			return true
		}
	}
	return false
}

type ConsentSource struct {
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Ref      string `json:"ref,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Path     string `json:"path,omitempty"`
}

type AsRoot struct {
	Packages []string `json:"packages"`
	// Units: the system services, each one's .service unit; abox writes them from the manifest.
	Units []ConsentUnit `json:"units"`
	// UnitsNetwork: one of the services has the network; else each has its own.
	UnitsNetwork bool     `json:"units_network"`
	Hooks        []string `json:"hooks"`
	Files        []string `json:"files"`
	Data         []string `json:"data"`
	Credentials  []string `json:"credentials"`
	// Images: the Docker images the extension runs, NAME REF each, pinned by their digests.
	Images []string `json:"images,omitempty"`
	// Models: the models it runs on, where each comes from and who reads its provider's key.
	Models []string `json:"models,omitempty"`
}

// ConsentUnit: one system service, its account ("" root, "dynamic" its own), network and Docker access.
type ConsentUnit struct {
	Name    string `json:"name"`
	User    string `json:"user"`
	Network bool   `json:"network"`
	Docker  bool   `json:"docker"`
}

type ConsentAgents struct {
	Path    []string `json:"path"`
	Env     []string `json:"env"`
	Dirs    []string `json:"dirs"`
	Prepare []string `json:"prepare"`
	Skills  []string `json:"skills"`
	Units   []string `json:"units"`
	// Plugins: the harnesses' plugins, run as the agents, each "NAME for HARNESS from URL (pinned by its sha256) in DIR".
	Plugins []string `json:"plugins,omitempty"`
	// Hooks: the data hooks of folders in the agents' home; as_root.hooks holds the others.
	Hooks []string `json:"hooks,omitempty"`
}

// ConsentPage: the operations the page may ask (web.ops), and those asked of a fresh login only.
type ConsentPage struct {
	Ops       []string `json:"ops"`
	Sensitive []string `json:"sensitive"`
}

// ConsentText is a file shown in full; Review says why a person cannot review it (ext.Unreviewable), "" when they can.
type ConsentText struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Review string `json:"review,omitempty"`
}

// ConsentFile is a file not shown in full; Text false means not UTF-8 (an outside tree with one is refused).
type ConsentFile struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	Text   bool   `json:"text"`
	Review string `json:"review,omitempty"`
}

// ConsentOf: contracts finds the contracts m provides and consumes, for its risk (nil: none).
func ConsentOf(m *ext.Manifest, files map[string][]byte, src ConsentSource, digest string, plan *apply.Plan, contracts ext.ContractLookup) *Consent {
	risk := m.Risk(contracts)
	c := &Consent{OK: true, ID: m.ID, Version: m.Version, Name: m.Name, Description: m.Description, Source: &src,
		Digest: digest, Staged: strings.TrimPrefix(digest, "sha256:"), Files: len(files), Plan: plan, Risk: &risk,
		AsRoot: &AsRoot{Packages: []string{}, Units: []ConsentUnit{}, Hooks: []string{}, Files: []string{}, Data: []string{},
			Credentials: []string{}},
		Agents: &ConsentAgents{Path: []string{}, Env: []string{}, Dirs: []string{}, Prepare: []string{}, Skills: []string{},
			Units: []string{}},
		Texts: []ConsentText{}}
	for _, data := range files {
		c.Bytes += int64(len(data))
	}
	c.Provides, c.Consumes, c.Icon = m.ProvideLines(contracts), m.ConsumeLines(contracts), iconOf(m, files)
	r, a := c.AsRoot, c.Agents
	if m.Packages != nil {
		r.Packages = append(r.Packages, m.Packages.Apt...)
		r.Files = append(r.Files, npmLines(m.Packages.Npm)...)
	}
	text := func(p, kind string) {
		if data, ok := files[p]; ok {
			c.Texts = append(c.Texts, ConsentText{Path: p, Kind: kind, Text: string(data), Review: ext.Unreviewable(data)})
		}
	}
	// the services' units are abox's text from the manifest, not the extension's
	docker := m.Capabilities != nil && m.Capabilities.Docker != nil
	for _, name := range m.ServiceNames() {
		svc := m.Services[name]
		user, system := unitUser(m, name)
		if !system {
			continue
		}
		r.Units = append(r.Units, ConsentUnit{Name: m.UnitBase(name) + ".service", User: user, Network: svc.Network, Docker: docker})
		r.UnitsNetwork = r.UnitsNetwork || svc.Network
	}
	a.Units = append(a.Units, m.AgentsServiceUnits()...)
	if d := m.Data; d != nil {
		for _, dir := range m.DataDirs() {
			if uid, ok := m.DataOwner(dir); ok {
				dir += fmt.Sprintf(" (uid %d)", uid)
			}
			r.Data = append(r.Data, dir)
		}
		for _, role := range []string{ext.HookBackup, ext.HookRestore} {
			if p := m.HookPath(role); p != "" {
				c.addHook(m, role)
				text(p, "data hook")
			}
		}
	}
	for _, f := range m.Files {
		word := f.Target
		if f.Source == "" && len(f.URL) > 0 {
			word += " (downloaded, pinned by its sha256)"
		}
		r.Files = append(r.Files, word)
	}
	if m.Agents != nil && m.Agents.Subids {
		r.Files = append(r.Files, "/etc/subuid and /etc/subgid (65536 ids for the agents' rootless containers, kept on remove)")
	}
	for _, name := range sortedNames(m.Credentials) {
		word := name + " (generated)"
		switch c := m.Credentials[name]; {
		case c.Supplied:
			word = name + " (supplied by the admin, never generated, kept on remove)"
		case c.UnlessData != "":
			word = name + " (generated, never over the data in " + c.UnlessData + ")"
		}
		r.Credentials = append(r.Credentials, word)
	}
	images := m.Images()
	for _, name := range sortedNames(images) {
		r.Images = append(r.Images, name+" "+images[name])
	}
	for _, name := range sortedNames(m.Models) {
		r.Models = append(r.Models, modelWords(m, name))
	}
	if ag := m.Agents; ag != nil {
		a.Path = append(a.Path, ag.Path...)
		a.Dirs = append(a.Dirs, ag.Dirs...)
		for _, name := range sortedNames(ag.Env) {
			a.Env = append(a.Env, name+"="+ag.Env[name])
		}
	}
	if m.Repo != nil {
		a.Prepare = append(a.Prepare, m.Repo.Prepare...)
	}
	a.Skills = append(a.Skills, m.Skills...)
	if m.HasPage() || m.Web != nil {
		c.Page = &ConsentPage{Ops: m.PageOps(), Sensitive: []string{}}
		for _, name := range c.Page.Ops {
			// its own op, else abox's
			id, opName, _ := strings.Cut(name, ".")
			o, own := m.Ops[opName]
			own = own && id == m.ID
			if op, core := ext.LookupPageOp(name); (own && o.Sensitive) || (!own && core && op.Sensitive) {
				c.Page.Sensitive = append(c.Page.Sensitive, name)
			}
		}
	}
	c.Ops = m.OpLines()
	for _, p := range m.AllPlugins() {
		a.Plugins = append(a.Plugins, p.Name+" for "+p.Harness+" from "+p.URL+" (pinned by its sha256) in "+p.Dir)
	}
	shown := map[string]bool{ext.ManifestFile: true, m.Icon: true}
	for _, t := range c.Texts {
		shown[t.Path] = true
	}
	for _, p := range sortedNames(files) {
		if data := files[p]; !shown[p] {
			f := ConsentFile{Path: p, Bytes: int64(len(data)), Text: ext.IsText(data)}
			if f.Text {
				f.Review = ext.Unreviewable(data)
			}
			c.Others = append(c.Others, f)
		}
	}
	return c
}

// modelWords: one of m's models on the consent: its source, the APIs it takes, who reads its key.
func modelWords(m *ext.Manifest, name string) string {
	md := m.Models[name]
	from := []string{"extensions." + m.ID + "." + md.Option}
	for _, key := range box.ModelFallbacks {
		if key == "small" {
			from = append(from, "the small model")
		} else {
			from = append(from, "the default model")
		}
	}
	readers := "read by no service (its hooks get the model)"
	if services := m.ModelServices(name); len(services) > 0 {
		readers = "read by " + strings.Join(services, ", ")
	}
	return name + " (" + strings.Join(from, ", else ") + ") on " + strings.Join(md.APIs, ", ") + ". Its key is " + readers
}

func sortedNames[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func rootData(dirs []string) []string {
	return slices.DeleteFunc(slices.Clone(dirs), func(d string) bool { return strings.HasPrefix(d, "~/") })
}
