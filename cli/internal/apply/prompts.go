package apply

// The admin's prompt overrides: the source in the admin's home, the deployed copy under /etc/abox, abox's defaults in
// the tree.

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func PromptsDeployed(p box.Paths) string { return filepath.Join(p.Etc, "prompts") }

func PromptsSourceOf(home string) string { return filepath.Join(home, ".abox", "prompts") }

func ReadPromptEntries(fsys sys.FS, dir string) ([]box.TreeEntry, []string, error) {
	return ReadAdminTree(fsys, dir, box.PromptEntriesLimit, box.PromptTotalLimit,
		fmt.Sprintf("more than %d files or %d MiB (a prompts folder holds the seven prompts and their bases)",
			box.PromptEntriesLimit, box.PromptTotalLimit>>20))
}

func ReadPrompts(fsys sys.FS, dir string, defaults map[string][]byte) (set *box.PromptSet, problems, warnings []string, err error) {
	entries, problems, err := ReadPromptEntries(fsys, dir)
	if err != nil || problems != nil {
		return nil, problems, nil, err
	}
	set, problems, warnings = box.CheckPrompts(dir, entries, defaults)
	return set, problems, warnings, nil
}

// PromptDefaults are abox's defaults by prompt name: a run template's whole file, an agent's body without front matter;
// a missing or unreadable one is an error.
func PromptDefaults(fsys sys.FS, tree string) (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, p := range box.Prompts {
		file := filepath.Join(tree, filepath.FromSlash(p.Default))
		data, err := fsys.ReadFileLimit(file, box.PromptFileLimit)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("abox's default of %s is missing: %s", p.Name, file)
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read abox's default of %s: %w", p.Name, err)
		}
		if p.Kind == box.PromptAgent {
			_, body, ok := box.SplitFrontMatter(data)
			if !ok {
				return nil, fmt.Errorf("abox's default of %s has no front matter: %s", p.Name, file)
			}
			data = body
		}
		out[p.Name] = data
	}
	return out, nil
}

var ErrPromptsInvalid = errors.New("your prompts have problems, so nothing was deployed")

// defaults are read only when there are prompts
func (b *Config) readSourcePrompts() (set *box.PromptSet, problems, warnings []string, err error) {
	if b.PromptsSource == "" {
		return nil, nil, nil, nil
	}
	entries, problems, err := ReadPromptEntries(b.S.FS, b.PromptsSource)
	if err != nil || problems != nil {
		return nil, problems, nil, err
	}
	var defaults map[string][]byte
	if len(entries) > 0 {
		if defaults, err = PromptDefaults(b.S.FS, b.Src); err != nil {
			return nil, nil, nil, err
		}
	}
	set, problems, warnings = box.CheckPrompts(b.PromptsSource, entries, defaults)
	return set, problems, warnings, nil
}

func (b *Config) sourcePrompts() (*box.PromptSet, []string, error) {
	set, problems, warnings, err := b.readSourcePrompts()
	if err != nil {
		return nil, nil, err
	}
	if problems != nil {
		b.say(problems)
		return nil, nil, ErrPromptsInvalid
	}
	return set, warnings, nil
}

func (b *Config) DeployedPrompts() *box.PromptSet {
	set, problems, _, err := ReadPrompts(b.S.FS, PromptsDeployed(b.P), nil)
	if err != nil || problems != nil || set == nil {
		return &box.PromptSet{Overrides: map[string][]byte{}, Bases: map[string][]byte{}}
	}
	return set
}

// DropRefusedPrompts removes a deployed copy this release refuses when the admin has no prompts to deploy, so abox's
// defaults apply. The admin's own prompts stay.
func (b *Config) DropRefusedPrompts() error {
	dest := PromptsDeployed(b.P)
	if _, err := b.S.FS.Lstat(dest); err != nil {
		return nil
	}
	_, problems, _, err := ReadPrompts(b.S.FS, dest, nil)
	why := ""
	switch {
	case err != nil:
		why = err.Error()
	case problems != nil:
		why = problems[0]
	default:
		return nil
	}
	if err := b.S.FS.RemoveAll(dest); err != nil {
		return err
	}
	b.Warn("removed the deployed prompts %s because this release refuses them: %s. abox's default prompts are in use. "+
		"Run sudo abox doctor to see the problem, fix your prompts, then run sudo abox config sync", dest, why)
	return nil
}

func promptFiles(set *box.PromptSet) []box.TreeEntry {
	var out []box.TreeEntry
	for name, data := range set.Overrides {
		out = append(out, box.TreeEntry{Path: name + ".md", Kind: box.EntryFile, Data: data})
	}
	for name, data := range set.Bases {
		out = append(out, box.TreeEntry{Path: "base/" + name + ".md", Kind: box.EntryFile, Data: data})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func SamePrompts(a, b *box.PromptSet) bool { return sameFiles(promptFiles(a), promptFiles(b)) }

func (b *Config) DeployPrompts(set *box.PromptSet) error {
	dest := PromptsDeployed(b.P)
	files := promptFiles(set)
	if len(files) == 0 {
		if _, err := b.S.FS.Lstat(dest); err == nil {
			if err := b.S.FS.RemoveAll(dest); err != nil {
				return err
			}
			b.Info("removed your prompts from %s. abox's default prompts are in use", dest)
		}
		return nil
	}
	if SamePrompts(b.DeployedPrompts(), set) {
		b.Info("your prompts are up to date: %s", dest)
		return nil
	}
	if err := b.replaceTree(dest, filepath.Join(b.P.Etc, ".prompts.new"), filepath.Join(b.P.Etc, ".prompts.old"), files); err != nil {
		return err
	}
	b.Info("deployed your prompts to %s", dest)
	return nil
}

type PlanPrompts struct {
	Source   string       `json:"source"`
	Present  bool         `json:"present"`
	Changes  []PlanPrompt `json:"changes"`
	Warnings []string     `json:"warnings"`
}

// PlanPrompt is one override added (+), changed (~) or removed (-). BaseOnly: only the default it was written against
// changes.
type PlanPrompt struct {
	Op       string   `json:"op"`
	Name     string   `json:"name"`
	BaseOnly bool     `json:"base_only,omitempty"`
	Diff     []string `json:"diff"`
	More     int      `json:"more"`
}

func (b *Config) promptsPlan(set *box.PromptSet, warnings []string) (*PlanPrompts, bool) {
	p := &PlanPrompts{Source: b.PromptsSource, Present: len(set.Overrides) > 0, Changes: []PlanPrompt{}, Warnings: []string{}}
	if warnings != nil {
		p.Warnings = warnings
	}
	old := b.DeployedPrompts()
	deployed := PromptsDeployed(b.P)
	var defaults map[string][]byte
	agents := false
	for _, pr := range box.Prompts {
		was, had := old.Overrides[pr.Name]
		will, has := set.Overrides[pr.Name]
		c := PlanPrompt{Name: pr.Name, Diff: []string{}}
		switch {
		case !had && !has:
			continue
		case had && has && bytes.Equal(was, will):
			if bytes.Equal(old.Bases[pr.Name], set.Bases[pr.Name]) && (old.Bases[pr.Name] == nil) == (set.Bases[pr.Name] == nil) {
				continue
			}
			c.Op, c.BaseOnly = "~", true
			p.Changes = append(p.Changes, c)
			continue
		case !had:
			c.Op = "+"
		case !has:
			c.Op = "-"
		default:
			c.Op = "~"
		}
		if pr.Kind == box.PromptAgent {
			agents = true
		}
		if defaults == nil && (!had || !has) {
			defaults, _ = PromptDefaults(b.S.FS, b.Src)
		}
		from, to := deployed+"/"+pr.Name+".md", b.PromptsSource+"/"+pr.Name+".md"
		if !had {
			was, from = defaults[pr.Name], "abox's default of "+pr.Name
		}
		if !has {
			will, to = defaults[pr.Name], "abox's default of "+pr.Name
		}
		lines := UnifiedDiff(from, to, TextLines(was), TextLines(will))
		if len(lines) > planDiffMax {
			c.More = len(lines) - planDiffMax
			lines = lines[:planDiffMax]
		}
		if lines != nil {
			c.Diff = lines
		}
		p.Changes = append(p.Changes, c)
	}
	return p, agents
}

func TextLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func (b *Config) printPrompts(pp *PlanPrompts) {
	out := sys.DetailsOf(b.S.Out)
	switch {
	case len(pp.Changes) > 0:
		b.Info("your prompts (%s):", pp.Source)
		for _, c := range pp.Changes {
			if c.BaseOnly {
				fmt.Fprintf(out, "    %s prompt %s (the default it was written against)\n", c.Op, c.Name)
				continue
			}
			fmt.Fprintf(out, "    %s prompt %s\n", c.Op, c.Name)
			for _, l := range c.Diff {
				fmt.Fprintf(out, "        %s\n", l)
			}
			if c.More > 0 {
				fmt.Fprintf(out, "        ... (%d more lines)\n", c.More)
			}
		}
	case pp.Present:
		b.Info("your prompts are unchanged")
	}
	for _, w := range pp.Warnings {
		b.Warn("%s", w)
	}
}

func (b *Config) promptsDigest(set *box.PromptSet) []byte {
	if set == nil {
		return nil
	}
	src, dep := promptFiles(set), promptFiles(b.DeployedPrompts())
	if len(src) == 0 && len(dep) == 0 {
		return nil
	}
	h := sha256.New()
	for _, side := range []struct {
		label string
		files []box.TreeEntry
	}{{"prompts", src}, {"prompts-deployed", dep}} {
		frame(h, side.label, []byte(fmt.Sprint(len(side.files))))
		for _, f := range side.files {
			frame(h, f.Path, f.Data)
		}
	}
	return h.Sum(nil)
}
