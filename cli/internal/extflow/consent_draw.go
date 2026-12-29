package extflow

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// DrawConsent draws the consent for a terminal: every source string cleaned, texts in full.
func DrawConsent(w io.Writer, c *Consent) {
	line := render.Line
	version := line(c.Version)
	if d := c.Diff; d != nil {
		version = line(d.FromVersion) + " -> " + version
	}
	fmt.Fprintf(w, "Outside extension %s %s: %s\n", line(c.ID), version, line(c.Name))
	if c.Description != "" {
		continued(w, keyWidth, line(c.Description))
	}
	if c.Back != "" {
		fmt.Fprintf(w, "Going %s\n", line(c.Back))
	}
	if s := c.Source; s != nil {
		where := s.Kind + " " + s.Location
		if s.Ref != "" {
			where += " @ " + s.Ref
		}
		if s.Path != "" {
			where += ", folder " + s.Path
		}
		if s.Commit != "" {
			where += " (commit " + s.Commit + ")"
		}
		fmt.Fprintf(w, "Source   %s\n", line(where))
	}
	was := ""
	if d := c.Diff; d != nil && d.FromDigest != "" {
		was = ", was " + line(d.FromDigest)
	}
	fmt.Fprintf(w, "Tree     %s (%d files, %s)%s\n", line(c.Digest), c.Files, size(c.Bytes), was)
	drawIcon(w, c)
	drawRisk(w, c)
	rows := func(head string, items []string) {
		for i, item := range items {
			if i == 0 {
				fmt.Fprintf(w, "%-*s%s\n", keyWidth, head, line(item))
			} else {
				continued(w, keyWidth, line(item))
			}
		}
	}
	rows("Provides", c.Provides)
	rows("Consumes", c.Consumes)
	if r := c.AsRoot; r != nil {
		var items []string
		if len(r.Packages) > 0 {
			items = append(items, "packages (apt): "+strings.Join(r.Packages, " ")+"  (installed from this box's apt sources; their scripts run as root)")
		}
		items = append(items, unitItems(r)...)
		if len(r.Hooks) > 0 {
			items = append(items, "hooks: "+strings.Join(r.Hooks, ", ")+"  sandboxed, no network")
		}
		if len(r.Files) > 0 {
			items = append(items, "files: "+strings.Join(r.Files, ", "))
		}
		if len(r.Data) > 0 {
			items = append(items, "data: "+strings.Join(r.Data, " ")+"  (kept on remove; purge deletes it)")
		}
		if len(r.Credentials) > 0 {
			items = append(items, "credentials: "+strings.Join(r.Credentials, ", "))
		}
		if len(r.Images) > 0 {
			items = append(items, "images (Docker, pinned by their digests, removed by purge): "+strings.Join(r.Images, ", "))
		}
		if len(r.Models) > 0 {
			items = append(items, "models (each uses the sealed API key of the provider it runs on): "+strings.Join(r.Models, "; "))
		}
		if items == nil {
			items = []string{"nothing"}
		}
		rows("As root", items)
	}
	rows("Warning", c.Warnings)
	if a := c.Agents; a != nil {
		var items []string
		var first []string
		if len(a.Path) > 0 {
			first = append(first, "PATH +"+strings.Join(a.Path, " +"))
		}
		if len(a.Env) > 0 {
			first = append(first, "variables "+strings.Join(a.Env, ", "))
		}
		if first != nil {
			items = append(items, strings.Join(first, "; "))
		}
		if len(a.Dirs) > 0 {
			items = append(items, "folders: "+strings.Join(a.Dirs, " "))
		}
		for _, p := range a.Prepare {
			items = append(items, "prepare in every repository: "+p)
		}
		if len(a.Skills) > 0 {
			items = append(items, "skills: "+strings.Join(a.Skills, ", "))
		}
		for _, p := range a.Plugins {
			items = append(items, "harness plugin: "+p+"  (the harness runs it as the agents, with what it holds, the model providers' keys included)")
		}
		if len(a.Hooks) > 0 {
			items = append(items, "hooks as the agents: "+strings.Join(a.Hooks, ", ")+"  sandboxed, no network")
		}
		if len(a.Units) > 0 {
			items = append(items, "services as the agents, in their own manager: "+strings.Join(a.Units, ", "))
		}
		rows("Agents", items)
	}
	if p := c.Page; p != nil {
		words := "a web page in Settings, sandboxed: it asks nothing of the box"
		if len(p.Ops) > 0 {
			words = "a web page in Settings, sandboxed: it may ask the admin helper " + strings.Join(p.Ops, ", ")
			if len(p.Sensitive) > 0 {
				words += " (of a fresh login: " + strings.Join(p.Sensitive, ", ") + ")"
			}
		}
		rows("Page", []string{words})
	}
	for _, l := range c.Ops {
		fmt.Fprintln(w, line(l))
	}
	planHead := "config sync's plan, with it added"
	if d := c.Diff; d != nil {
		drawDiff(w, d)
		planHead = "config sync's plan, with the update"
	} else {
		for _, t := range c.Texts {
			kind := t.Kind
			if t.Review != "" {
				kind += ", hard to review: " + line(t.Review)
			}
			header(w, line(t.Path)+" ("+kind+")")
			text := render.Clean(t.Text)
			fmt.Fprint(w, text)
			if !strings.HasSuffix(text, "\n") {
				fmt.Fprintln(w)
			}
		}
		if len(c.Others) > 0 {
			header(w, "the other files")
			for _, f := range c.Others {
				what := size(f.Bytes)
				if !f.Text {
					what += ", not text"
				}
				if f.Review != "" {
					what += ", hard to review: " + line(f.Review)
				}
				fmt.Fprintf(w, "  %s (%s)\n", line(f.Path), what)
			}
		}
	}
	if p := c.Plan; p != nil {
		header(w, planHead)
		DrawPlan(w, p)
	}
	fmt.Fprintln(w, consentClosing(c))
}

// drawRisk: the level (an update's old one first), then a line per reason.
func drawRisk(w io.Writer, c *Consent) {
	r := c.Risk
	if r == nil {
		return
	}
	level := render.Line(r.Level)
	if d := c.Diff; d != nil && d.RiskFrom != "" {
		level = render.Line(d.RiskFrom) + " -> " + level
	}
	fmt.Fprintf(w, "Risk     %s\n", level)
	for _, reason := range r.Reasons {
		text := render.Line(reason.Text)
		if reason.Level != r.Level {
			text += " (" + render.Line(reason.Level) + ")"
		}
		continued(w, keyWidth, text)
	}
}

// keyWidth: the consent's key column (Source, Tree, Risk, As root).
const keyWidth = 9

// continued: a row's text continued on a line of its own, under its value at column at.
func continued(w io.Writer, at int, text string) {
	fmt.Fprintf(w, "%*s%s\n", at, "", text)
}

func header(w io.Writer, words string) {
	head := "── " + words + " "
	fmt.Fprintf(w, "%s%s\n", head, strings.Repeat("─", max(3, 64-len([]rune(head)))))
}

func drawDiff(w io.Writer, d *ConsentDiff) {
	diff := func(lines []string) {
		for _, l := range lines {
			fmt.Fprintln(w, render.Line(l))
		}
	}
	if len(d.Manifest) > 0 {
		header(w, ext.ManifestFile+" (changed)")
		diff(d.Manifest)
	}
	for _, t := range d.Texts {
		what := t.Kind + ", " + t.Change
		if t.Review != "" {
			what += ", hard to review: " + render.Line(t.Review)
		}
		header(w, render.Line(t.Path)+" ("+what+")")
		diff(t.Diff)
	}
	if len(d.Files) > 0 {
		header(w, "the other files")
		for _, f := range d.Files {
			review := ""
			if f.Review != "" {
				review = ", hard to review: " + render.Line(f.Review)
			}
			switch f.Change {
			case "added":
				fmt.Fprintf(w, "  + %s (%s%s)\n", render.Line(f.Path), size(f.NewBytes), review)
			case "removed":
				fmt.Fprintf(w, "  - %s (%s)\n", render.Line(f.Path), size(f.OldBytes))
			default:
				fmt.Fprintf(w, "  ~ %s (%s -> %s%s)\n", render.Line(f.Path), size(f.OldBytes), size(f.NewBytes), review)
			}
		}
	}
	if d.ServiceNetwork.Old != d.ServiceNetwork.New {
		fmt.Fprintf(w, "Network  the services: %s -> %s\n", networkWord[d.ServiceNetwork.Old], networkWord[d.ServiceNetwork.New])
	}
	for _, ch := range d.Contracts {
		sign := "+"
		if ch.Change == "removed" {
			sign = "-"
		}
		fmt.Fprintf(w, "Contract %s %s %s\n", sign, render.Line(ch.Kind), render.Line(ch.Contract))
	}
}

// DrawPlan prints a configuration plan as config sync does, anywhere (a client's consent, abox ask's proposal), its
// words cleaned.
func DrawPlan(w io.Writer, p *apply.Plan) {
	if !p.Valid {
		fmt.Fprintln(w, "not valid:")
		for _, pr := range p.Problems {
			if pr.Path != "" {
				fmt.Fprintf(w, "  %s: %s\n", render.Line(pr.Path), render.Line(pr.Message))
			} else {
				fmt.Fprintf(w, "  %s\n", render.Line(pr.Message))
			}
		}
		return
	}
	var buf bytes.Buffer
	(&apply.Config{Box: &apply.Box{S: sys.Session{Out: &buf, Err: &buf}}}).PrintPlan(p)
	fmt.Fprint(w, render.Clean(buf.String()))
}

func size(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d bytes", n)
	case n < 1<<20:
		return fmt.Sprintf("%d KiB", (n+1023)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}
