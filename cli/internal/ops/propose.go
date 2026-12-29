package ops

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/skills"
)

// The ask's proposals: an answer's code block that holds one abox command that changes
// the box, or a skill's whole SKILL.md, read into its operation's arguments. The answer is the model's, so untrusted:
// a proposal is only offered. It is applied by its operation's plan and the admin's yes (the CLI's abox ask, the web's
// Review), never by being read. A proposal carries no step, digest or consent: a flag that would (--yes,
// --allow-root-equivalent, --digest …) is not declared, so it refuses its block as an unknown option.

// Proposal: Kind is extension, model, harness, repository or skill; Command the words abox read, written again (a
// skill's: the command that adds it from a folder); Op and Args the operation and its arguments, without step and
// digest; Summary what it does, in a line.
type Proposal struct {
	Kind    string          `json:"kind"`
	Command string          `json:"command"`
	Op      string          `json:"op"`
	Args    json.RawMessage `json:"args"`
	Summary string          `json:"summary"`
}

// ProposalsMax: the most proposals an answer offers.
const ProposalsMax = 3

// proposalVerb: a command a proposal may name. declare declares on fs the flags a proposal may carry (the verb's own,
// by the same names) and returns what reads the words once parsed: the operation's arguments, the words after the
// verb's as abox read them, and the summary.
type proposalVerb struct {
	path    []string
	kind    string
	op      string
	declare func(fs *flag.FlagSet) func(words []string) (args any, again []string, summary string, err error)
}

var proposalVerbs = []proposalVerb{
	{[]string{"ext", "add"}, "extension", "ext.add", proposeExtAdd},
	{[]string{"model", "set"}, "model", "model.set", proposeModelSet},
	{[]string{"harness", "default"}, "harness", "harness.default", proposeHarnessDefault},
	{[]string{"repos", "add"}, "repository", "repos.add", proposeReposAdd},
}

// Proposals reads text's fenced blocks, in order, for at most ProposalsMax proposals, each once. boxName is the
// client's name for the box asked: a command's -b NAME is read only when it names it.
func Proposals(text, boxName string) []Proposal {
	var out []Proposal
	seen := map[string]bool{}
	for _, block := range fencedBlocks(text) {
		p, ok := proposalOf(block, boxName)
		if !ok {
			continue
		}
		if key := p.Op + "\x00" + string(p.Args); !seen[key] {
			seen[key] = true
			out = append(out, p)
		}
		if len(out) == ProposalsMax {
			break
		}
	}
	return out
}

// fencedBlocks: the text of each closed fenced block (three or more backticks or tildes; the fence's indentation taken
// off its lines). An unclosed block (a cut answer's last) is not read.
func fencedBlocks(text string) []string {
	var out []string
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		indent, fence, ok := fenceOpen(lines[i])
		if !ok {
			continue
		}
		var body []string
		closed := false
		for i++; i < len(lines); i++ {
			if fenceCloses(lines[i], fence) {
				closed = true
				break
			}
			line := lines[i]
			for k := 0; k < indent && strings.HasPrefix(line, " "); k++ {
				line = line[1:]
			}
			body = append(body, line)
		}
		if closed {
			out = append(out, strings.Join(body, "\n"))
		}
	}
	return out
}

func fenceOpen(line string) (indent int, fence string, ok bool) {
	trimmed := strings.TrimLeft(line, " ")
	indent = len(line) - len(trimmed)
	for _, c := range []string{"`", "~"} {
		n := len(trimmed) - len(strings.TrimLeft(trimmed, c))
		if n >= 3 && (c == "~" || !strings.Contains(trimmed[n:], "`")) {
			return indent, strings.Repeat(c, n), true
		}
	}
	return 0, "", false
}

func fenceCloses(line, fence string) bool {
	t := strings.TrimSpace(line)
	return len(t) >= len(fence) && strings.Trim(t, fence[:1]) == "" && strings.HasPrefix(t, fence)
}

func proposalOf(block, boxName string) (Proposal, bool) {
	if first, _, _ := strings.Cut(strings.TrimLeft(block, "\n"), "\n"); strings.TrimSpace(first) == "---" {
		return skillProposal(strings.TrimLeft(block, "\n"))
	}
	var lines []string
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, strings.TrimPrefix(line, "$ "))
	}
	if len(lines) != 1 {
		return Proposal{}, false
	}
	words, ok := shellWords(lines[0])
	if !ok {
		return Proposal{}, false
	}
	return commandProposal(words, boxName)
}

func commandProposal(words []string, boxName string) (Proposal, bool) {
	if len(words) > 0 && words[0] == "sudo" {
		words = words[1:]
	}
	if len(words) == 0 || words[0] != "abox" {
		return Proposal{}, false
	}
	words = words[1:]
	for len(words) > 0 { // the global options before the verb
		switch w := words[0]; {
		case w == "-v" || w == "--verbose":
			words = words[1:]
		case (w == "-b" || w == "--box") && len(words) > 1 && boxName != "" && words[1] == boxName:
			words = words[2:]
		case w == "--box="+boxName && boxName != "":
			words = words[1:]
		case strings.HasPrefix(w, "-"):
			return Proposal{}, false
		default:
			goto verb
		}
	}
verb:
	for _, v := range proposalVerbs {
		if len(words) < len(v.path) || strings.Join(words[:len(v.path)], " ") != strings.Join(v.path, " ") {
			continue
		}
		fs := flag.NewFlagSet(strings.Join(v.path, " "), flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		read := v.declare(fs)
		positional, _, err := flow.ParseArgs(fs, words[len(v.path):])
		if err != nil {
			return Proposal{}, false
		}
		args, again, summary, err := read(positional)
		if err != nil {
			return Proposal{}, false
		}
		raw, err := json.Marshal(args)
		if err != nil {
			return Proposal{}, false
		}
		command := append([]string{"abox"}, v.path...)
		for _, w := range again {
			command = append(command, shellQuoted(w))
		}
		return Proposal{Kind: v.kind, Command: strings.Join(command, " "), Op: v.op, Args: raw, Summary: summary}, true
	}
	return Proposal{}, false
}

func proposeHarnessDefault(*flag.FlagSet) func([]string) (any, []string, string, error) {
	return func(words []string) (any, []string, string, error) {
		if len(words) != 1 {
			return nil, nil, "", flow.Usagef("harness default takes one harness")
		}
		id, known := box.HarnessWord(words[0])
		if !known {
			return nil, nil, "", flow.Usagef("%s is not a harness", words[0])
		}
		return map[string]any{"id": id}, []string{id}, fmt.Sprintf("Make %s the harness of runs that name none", id), nil
	}
}

func proposeModelSet(fs *flag.FlagSet) func([]string) (any, []string, string, error) {
	harness, role := fs.String("harness", "", ""), fs.String("role", "", "")
	clear := fs.Bool("clear", false, "")
	return func(words []string) (any, []string, string, error) {
		a, err := ModelSetFrom(*harness, *role, *clear, words)
		switch {
		case err != nil:
			return nil, nil, "", err
		case !a.Clear && !box.ValidModelRef(a.Ref):
			return nil, nil, "", flow.Usagef("model set needs a model")
		case a.Clear && a.Ref != "":
			return nil, nil, "", flow.Usagef("--clear takes no model")
		}
		args := map[string]any{"target": a.Target}
		var again []string
		which := a.Target + " model"
		if a.Target == "role" {
			args["role"], which = a.Role, "model of the "+a.Role+" role"
			again = append(again, "--role", a.Role)
		} else {
			again = append(again, a.Target)
		}
		if a.Harness != "" {
			args["harness"] = a.Harness
			again = append(again, "--harness", a.Harness)
			which += " of " + a.Harness
		}
		if a.Clear {
			args["clear"] = true
			return args, append(again, "--clear"), "Reset the " + which + " to the default", nil
		}
		args["ref"] = a.Ref
		return args, append(again, a.Ref), fmt.Sprintf("Set the %s to %s", which, a.Ref), nil
	}
}

func proposeExtAdd(fs *flag.FlagSet) func([]string) (any, []string, string, error) {
	model := fs.String("model", "", "")
	return func(words []string) (any, []string, string, error) {
		switch {
		case len(words) != 1 || !validExtID(words[0]):
			return nil, nil, "", flow.Usagef("ext add takes one extension's id")
		case *model != "" && !box.ModelRefOK(*model):
			return nil, nil, "", flow.Usagef("--model is provider/model or provider/model#variant")
		}
		args := map[string]any{"id": words[0]}
		again, summary := []string{words[0]}, "Add the extension "+words[0]
		if *model != "" {
			args["model"] = *model
			again = append(again, "--model", *model)
			summary += ", its default model " + *model
		}
		return args, again, summary, nil
	}
}

func proposeReposAdd(fs *flag.FlagSet) func([]string) (any, []string, string, error) {
	base := fs.String("base", "", "")
	var setup, test []string
	fs.Func("setup", "", func(v string) error { setup = append(setup, v); return nil })
	fs.Func("test", "", func(v string) error { test = append(test, v); return nil })
	return func(words []string) (any, []string, string, error) {
		if len(words) != 1 || !box.ValidRepoSlug(words[0]) {
			return nil, nil, "", flow.Usagef("repos add takes one repository, OWNER/REPO")
		}
		args := map[string]any{"slug": words[0]}
		again, summary := []string{words[0]}, "Add the repository "+words[0]
		if *base != "" {
			args["base"] = *base
			again = append(again, "--base", *base)
			summary += ", base " + *base
		}
		if len(setup) > 0 {
			args["setup"] = setup
			for _, c := range setup {
				again = append(again, "--setup", c)
			}
			summary += ", setup " + strings.Join(setup, "; ")
		}
		if len(test) > 0 {
			args["test"] = test
			for _, c := range test {
				again = append(again, "--test", c)
			}
			summary += ", test " + strings.Join(test, "; ")
		}
		return args, again, summary, nil
	}
}

// skillProposal: a block that is a skill's whole SKILL.md (its front matter first), judged by skills.Check.
func skillProposal(text string) (Proposal, bool) {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	name, err := skills.EntryName([]byte(text))
	if err != nil {
		return Proposal{}, false
	}
	sk := skills.Skill{Name: name, Files: map[string][]byte{skills.Entry: []byte(text)}}
	if skills.Check(&sk) != nil {
		return Proposal{}, false
	}
	raw, err := json.Marshal(map[string]any{"put": []SkillPut{{Name: name, Source: ProposalSource, Files: sk.Files}}})
	if err != nil {
		return Proposal{}, false
	}
	lines := strings.Count(text, "\n")
	return Proposal{Kind: "skill", Command: "abox skills add " + name, Op: "skills.write", Args: raw,
		Summary: fmt.Sprintf("Save the skill %s (%s, %d lines)", name, skills.Entry, lines)}, true
}

// ProposalSource: the source a skill proposed by an answer is stored with.
const ProposalSource = "abox ask"

// shellWords splits a command line by the shell's quotes (single, double, a backslash). What the shell would expand or
// treat as an operator outside single quotes ($, a backtick, ; | & < > ( ) { } * ? [ ] ! ~, a word starting with #,
// a line that continues) refuses it: a proposal is one plain command.
func shellWords(line string) ([]string, bool) {
	var words []string
	var cur strings.Builder
	in := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\'':
			j := strings.IndexByte(line[i+1:], '\'')
			if j < 0 {
				return nil, false
			}
			cur.WriteString(line[i+1 : i+1+j])
			i, in = i+1+j, true
		case c == '"':
			i++
			for ; i < len(line) && line[i] != '"'; i++ {
				switch line[i] {
				case '$', '`', '!':
					return nil, false
				case '\\':
					if i+1 < len(line) && strings.IndexByte(`"\$`+"`", line[i+1]) >= 0 {
						i++
					}
				}
				cur.WriteByte(line[i])
			}
			if i >= len(line) {
				return nil, false
			}
			in = true
		case c == '\\':
			if i+1 >= len(line) {
				return nil, false
			}
			cur.WriteByte(line[i+1])
			i, in = i+1, true
		case c == ' ' || c == '\t':
			if in {
				words, in = append(words, cur.String()), false
				cur.Reset()
			}
		case strings.IndexByte("$`;|&<>(){}*?[]!~", c) >= 0, c == '#' && !in:
			return nil, false
		default:
			cur.WriteByte(c)
			in = true
		}
	}
	if in {
		words = append(words, cur.String())
	}
	return words, true
}

// shellQuoted: w as a shell reads it back: as it is when it holds only plain characters, else in single quotes.
func shellQuoted(w string) string {
	plain := w != ""
	for _, c := range w {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_./:=@%+,#", c)) {
			plain = false
			break
		}
	}
	if plain && !strings.HasPrefix(w, "#") {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}
