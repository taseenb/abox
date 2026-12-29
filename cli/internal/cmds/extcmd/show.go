package extcmd

import (
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/render"
)

// `ext validate --show`: what adding the extension would mean, offline: its risk, the consent as `ext add` draws it (no
// plan), each unit file abox would write, and its page. The box's own values are named stand-ins, listed last
// (Defaults).

// The stand-ins `ext validate --show` assumes for a box.
const (
	showAgentsUID  = "1001"
	showAgentsHome = "/home/abox-agents"
	showProvider   = "example"
	showModel      = "example-model"
)

type Shown struct {
	Validated
	Risk     ext.Risk         `json:"risk"`
	Consent  *extflow.Consent `json:"consent"`
	Units    []ShownUnit      `json:"units"`
	Page     *ShownPage       `json:"page"`
	Defaults []string         `json:"defaults"`
	// LeftOut: the author's tooling the tree came with, which the digest and the box never see (none: absent).
	LeftOut *ShownLeftOut `json:"left_out,omitempty"`
}

// ShownLeftOut: how many of the author's tooling files were left out of the tree, their bytes, and their names (the
// tests' folder once, as test/).
type ShownLeftOut struct {
	Files int      `json:"files"`
	Bytes int64    `json:"bytes"`
	Names []string `json:"names"`
}

// ShownUnit: a unit file abox writes from the manifest; Agents: in the agents' own user manager.
type ShownUnit struct {
	Name   string `json:"name"`
	Agents bool   `json:"agents"`
	Text   string `json:"text"`
}

// ShownPage: the page, where Settings shows it, its files, and the operations it may ask.
type ShownPage struct {
	Title     string   `json:"title"`
	Path      string   `json:"path"`
	Files     []string `json:"files"`
	Ops       []string `json:"ops"`
	Writes    []string `json:"writes"`
	Sensitive []string `json:"sensitive"`
}

func (s *Shown) Human(w io.Writer, r *render.Renderer) {
	s.Validated.Human(w, r)
	if l := s.LeftOut; l != nil {
		fmt.Fprintln(w, extflow.LeftOutLine(l.Files, l.Bytes, l.Names))
	}
	section(w, "risk")
	fmt.Fprintln(w, s.Risk.Level)
	for _, reason := range s.Risk.Reasons {
		fmt.Fprintf(w, "  %s (%s)\n", render.Line(reason.Text), reason.Level)
	}
	section(w, "the consent that abox ext add shows, without a plan")
	extflow.DrawConsent(w, s.Consent)
	for _, u := range s.Units {
		where := "a system unit"
		if u.Agents {
			where = "in the agents' user manager"
		}
		section(w, u.Name+" ("+where+")")
		fmt.Fprint(w, render.Clean(u.Text))
	}
	section(w, "the page")
	if p := s.Page; p == nil {
		fmt.Fprintln(w, "none (no web/index.html, page.ts or page.js)")
	} else {
		fmt.Fprintf(w, "%s, in Settings at %s: %s\n", render.Line(p.Title), p.Path, strings.Join(p.Files, ", "))
		ops := "it asks nothing of the box"
		if len(p.Ops) > 0 {
			ops = "it may ask " + strings.Join(p.Ops, ", ")
		}
		fmt.Fprintln(w, ops)
		if len(p.Writes) > 0 {
			fmt.Fprintln(w, "of them, these write: "+strings.Join(p.Writes, ", "))
		}
		if len(p.Sensitive) > 0 {
			fmt.Fprintln(w, "and these need a fresh login: "+strings.Join(p.Sensitive, ", "))
		}
	}
	section(w, "defaults: the box values this output assumes")
	for _, d := range s.Defaults {
		fmt.Fprintln(w, "  "+d)
	}
}

func section(w io.Writer, words string) {
	head := "== " + words + " "
	fmt.Fprintf(w, "%s%s\n", head, strings.Repeat("=", max(3, 64-len([]rune(head)))))
}

// show: v's extension as adding it would make it on a stand-in box. kind and src name its source as the consent does.
func show(v *Validated, tree exttree.Tree, kind, src string, own []string, contracts ext.ContractLookup) *Shown {
	s := &Shown{Validated: *v, Units: []ShownUnit{}}
	if l := tree.LeftOut; l.Files > 0 {
		s.LeftOut = &ShownLeftOut{Files: l.Files, Bytes: l.Bytes, Names: l.Names}
	}
	m, problems := ext.LoadOutside(ext.FilesReader(src, tree.Files), src, own)
	if m == nil || problems != nil {
		// ValidateOutside read the same tree: a problem here is its own, already said
		s.Validated.OK = false
		s.Validated.Problems = append(s.Validated.Problems, problems...)
		return s
	}
	s.Risk = m.Risk(contracts)
	s.Consent = withoutIconData(extflow.ConsentOf(m, tree.Files, extflow.ConsentSource{Kind: kind, Location: src}, tree.Digest, nil, contracts))

	p, _ := box.PathsFromEnv(func(string) string { return "" }, nil)
	// {{ext.dir}} and the sandbox's view: where a box keeps an outside tree
	m.Dir = filepath.Join(box.OutsideCatalog(p), m.ID, "tree")
	options, unset := ext.Resolve(m.Options, nil, m.ID)
	models := map[string]ext.ResolvedModel{}
	var modelWords []string
	for _, name := range slices.Sorted(maps.Keys(m.Models)) {
		api := ""
		if apis := m.Models[name].APIs; len(apis) > 0 {
			api = apis[0]
		}
		models[name] = ext.ResolvedModel{API: api, Provider: showProvider, Model: showModel, Credential: "provider_" + showProvider}
		modelWords = append(modelWords, fmt.Sprintf("the model %s: %s/%s (API %s), its key provider_%s", name, showProvider, showModel, api, showProvider))
	}
	sandbox := ext.SandboxOf(p, m, apply.SandboxHostOf(p, ext.PrivatePIDsSince, showAgentsHome, nil, ""))
	in := ext.RenderInput{Values: ext.Values{Options: options, Home: showAgentsHome, UID: showAgentsUID},
		Tree: p.Tree, Credstore: p.Credstore, Sandbox: &sandbox, Models: models, Sealed: func(string) bool { return true }}
	var renderProblems []string
	for _, kind := range []struct {
		agents bool
		render func(ext.RenderInput) (map[string]string, error)
	}{{false, m.RenderAll}, {true, m.RenderAgents}} {
		units, err := kind.render(in)
		if err != nil {
			renderProblems = append(renderProblems, "its units cannot be rendered with these values: "+err.Error())
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(units)) {
			s.Units = append(s.Units, ShownUnit{Name: name, Agents: kind.agents, Text: units[name]})
		}
	}

	if m.HasPage() {
		var files []string
		for _, rel := range m.Page {
			if src := m.PageSource(rel); src != "" {
				files = append(files, src)
			}
		}
		s.Page = &ShownPage{Title: m.Name, Path: "/settings/x/" + m.ID, Files: files, Ops: m.PageOps(),
			Writes: orEmpty(m.PageWrites()), Sensitive: []string{}}
		if c := s.Consent.Page; c != nil {
			s.Page.Sensitive = c.Sensitive
		}
	}

	s.Defaults = []string{
		"the release tree " + p.Tree + " (its Node, {{node}})",
		"the extension's folder " + m.Dir + " (an outside extension's, {{ext.dir}})",
		fmt.Sprintf("the agents' account: uid %s, home %s", showAgentsUID, showAgentsHome),
		"the credential store " + p.Credstore + ", every credential sealed",
		"the options at their defaults",
		fmt.Sprintf("systemd %d (PrivatePIDs=)", ext.PrivatePIDsSince),
	}
	s.Defaults = append(s.Defaults, modelWords...)
	for _, u := range unset {
		s.Defaults = append(s.Defaults, "unset: "+u)
	}
	s.Defaults = append(s.Defaults, renderProblems...)
	return s
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
