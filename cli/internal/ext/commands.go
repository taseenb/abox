package ext

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/box"
)

// An extension's command word and its guided setup. `abox WORD [VERB]` runs one of its own declared ops as `abox ext
// op` would, and `abox ext setup ID` walks its setup: a choice, then steps over its own ops. Neither adds a power its
// ops have not: each verb and step names one of its own ops (a hand-off only as a setup's step), and a read shown is
// its own or a core read its page may already ask. Shown at consent.

// CommandTextMax: a summary's, title's, question's, label's or detail's characters at most.
const CommandTextMax = 160

var (
	// commandWordPattern: a command word or a verb: lowercase letters, digits and -, a letter first, 2-20 characters.
	commandWordPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,19}$`)
	// flagPattern: a flag's word, without its dashes (token-file).
	flagPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	// readNamePattern: one of the extension's ops (status), or a core read (repos.host).
	readNamePattern = regexp.MustCompile(`^([a-z][a-z0-9-]*\.)?[a-z][a-z0-9_]*$`)
)

// Commands: the extension's command word.
type Commands struct {
	Word    string          `json:"word" schema:"required"`
	Summary string          `json:"summary" schema:"required"`
	Default string          `json:"default,omitempty"`
	Verbs   map[string]Verb `json:"verbs,omitempty"`
}

// Verb: one of the extension's own ops (Op, with fixed Args and the flags of Files), or its setup (Setup).
type Verb struct {
	Summary string            `json:"summary" schema:"required"`
	Op      string            `json:"op,omitempty"`
	Args    map[string]any    `json:"args,omitempty"`
	Files   map[string]string `json:"files,omitempty"`
	Setup   bool              `json:"setup,omitempty"`
}

// Setup: the extension's guided setup: a choice, each choice's steps run in order, then a read.
type Setup struct {
	Title    string        `json:"title" schema:"required"`
	Question string        `json:"question,omitempty"`
	Choose   string        `json:"choose" schema:"required"`
	Choices  []SetupChoice `json:"choices" schema:"required"`
	Then     string        `json:"then,omitempty"`
	// Person: the extension's read that names who sets the box up ({source, id, name}, {} when it does not know).
	Person string `json:"person,omitempty"`
}

type SetupChoice struct {
	Label  string      `json:"label" schema:"required"`
	Detail string      `json:"detail,omitempty"`
	Steps  []SetupStep `json:"steps" schema:"required"`
}

// SetupStep: exactly one of Show (a read whose answer is a SetupShow), Op (asking Ask, with fixed Args and Files read on
// the person's machine; Retry asks again after a refusal) and Handoff (a hand-off op, asking Ask).
type SetupStep struct {
	Show    string            `json:"show,omitempty"`
	Op      string            `json:"op,omitempty"`
	Handoff string            `json:"handoff,omitempty"`
	Ask     []string          `json:"ask,omitempty"`
	Args    map[string]any    `json:"args,omitempty"`
	Files   map[string]string `json:"files,omitempty"`
	Retry   bool              `json:"retry,omitempty"`
}

func init() {
	for at, r := range map[string]schemaRule{
		"commands.word":                      {pattern: commandWordPattern},
		"commands.summary":                   {minLength: 1},
		"commands.default":                   {pattern: readNamePattern},
		"commands.verbs":                     {keys: commandWordPattern},
		"commands.verbs.NAME":                {oneOf: []string{"op", "setup"}},
		"commands.verbs.NAME.summary":        {minLength: 1},
		"commands.verbs.NAME.op":             {pattern: opPattern},
		"commands.verbs.NAME.args":           {keys: opPattern},
		"commands.verbs.NAME.files":          {keys: opPattern},
		"commands.verbs.NAME.files.NAME":     {pattern: flagPattern},
		"setup.title":                        {minLength: 1},
		"setup.choose":                       {minLength: 1},
		"setup.choices":                      {minItems: 1},
		"setup.choices[].label":              {minLength: 1},
		"setup.choices[].steps":              {minItems: 1},
		"setup.choices[].steps[]":            {oneOf: []string{"show", "op", "handoff"}},
		"setup.choices[].steps[].show":       {pattern: opPattern},
		"setup.choices[].steps[].op":         {pattern: opPattern},
		"setup.choices[].steps[].handoff":    {pattern: opPattern},
		"setup.choices[].steps[].ask[]":      {pattern: opPattern},
		"setup.choices[].steps[].args":       {keys: opPattern},
		"setup.choices[].steps[].files":      {keys: opPattern},
		"setup.choices[].steps[].files.NAME": {pattern: flagPattern},
		"setup.then":                         {pattern: readNamePattern},
		"setup.person":                       {pattern: readNamePattern},
	} {
		schemaRules[at] = r
	}
	for at, s := range map[string]string{
		"commands": "The extension's command word: `abox WORD` runs its default read, and `abox WORD VERB` one of its " +
			"own ops, as `abox ext op` would (on the box, or from a client with -b BOX). The consent shows \"adds the " +
			"command `abox WORD`\". For a repository host, `abox WORD` may show repos.host, and `abox WORD " +
			"token --token-file PATH` run its op set_token with use set to true and the token read from PATH.",
		"commands.word": "The word: lowercase letters, digits and -, a letter first, 2-20 characters. It is not one of " +
			"abox's own commands, a harness's id or alias, or another extension's id or word; the extension's own id " +
			"may be its word.",
		"commands.summary": "One line on what the word does, shown by abox help.",
		"commands.default": "The read `abox WORD` runs alone: one of the extension's ops that is a read (no write, seals " +
			"or sets), or a core read its web.ops lists (repos.host).",
		"commands.verbs":              "The word's verbs, by verb (the word's rules), each one of the extension's ops or its setup.",
		"commands.verbs.NAME":         "One verb: op, with its fixed args and files, or setup: true.",
		"commands.verbs.NAME.summary": "One line on what the verb does, shown by abox help WORD.",
		"commands.verbs.NAME.op": "The extension's op the verb runs: not a callback, and not a hand-off (a hand-off runs " +
			"only as a setup's step). Its other args become flags (app_id: --app-id), asked in a form on a terminal.",
		"commands.verbs.NAME.args": "Fixed values for some of the op's args, each of its type and never a secret " +
			"({\"use\": true}).",
		"commands.verbs.NAME.files": "The op's secret args read from a file on the person's machine, each by the flag " +
			"that names the file ({\"token\": \"token-file\"}: --token-file PATH): the file is read there and sent on " +
			"stdin.",
		"commands.verbs.NAME.setup": "The verb runs the extension's setup (`abox ext setup ID`); the manifest declares " +
			"setup.",
		"setup": "The extension's guided setup, run by `abox ext setup ID` and the install: a choice, then its " +
			"steps over the extension's own ops, then a read. Each step is something `abox ext op` can do already, so " +
			"the setup adds no power. The consent shows \"has a guided setup: abox ext setup ID\".",
		"setup.title":             "The setup's title (Connect the repository host).",
		"setup.question":          "The install's yes/no question (Connect the box to the host now?): without it, the install offers no setup.",
		"setup.choose":            "The question before the choices (How should the box reach the host?).",
		"setup.choices":           "The choices, at least one, each a list of steps.",
		"setup.choices[]":         "One choice.",
		"setup.choices[].label":   "The choice's line (A token you have).",
		"setup.choices[].detail":  "One line more on the choice.",
		"setup.choices[].steps":   "The choice's steps, at least one, run in order; a step that fails stops the setup.",
		"setup.choices[].steps[]": "One step: exactly one of show, op and handoff.",
		"setup.choices[].steps[].show": "One of the extension's reads, whose answer (a SetupShow: lines, link, wait) is " +
			"printed; wait asks for Enter before the next step.",
		"setup.choices[].steps[].op": "One of the extension's ops (not a callback or a hand-off), run with ask's answers, " +
			"args and files.",
		"setup.choices[].steps[].handoff": "One of the extension's hand-off ops, run with ask's answers: it sends the " +
			"person's browser to its form.",
		"setup.choices[].steps[].ask": "The op's args asked, in order, each checked by its pattern and max_len; a secret " +
			"is asked masked, or read from a file named in files.",
		"setup.choices[].steps[].args": "Fixed values for some of the op's args, each of its type and never a secret.",
		"setup.choices[].steps[].files": "The op's secret args read from a file on the person's machine, by the flag " +
			"that names it, as a verb's files.",
		"setup.choices[].steps[].retry": "Ask again when the op refuses the answers (a token that does not work).",
		"setup.then":                    "The read shown at the end, as commands.default (repos.host).",
		"setup.person":                  "The op that answers the person who sets the box up, to add them to the people list.",
	} {
		schemaText[at] = s
	}
}

func (m *Manifest) checkCommands(p *problems) {
	if c := m.Commands; c != nil {
		switch {
		case !commandWordPattern.MatchString(c.Word):
			p.add("commands.word: %q is not a command word (lowercase letters, digits and -, a letter first, 2-20 characters)", c.Word)
		case isCoreWord(c.Word):
			p.add("commands.word: %q is one of abox's own commands. Choose another word", c.Word)
		}
		checkLine(p, "commands.summary", c.Summary, true)
		if c.Default == "" && len(c.Verbs) == 0 {
			p.add("commands: the word runs nothing. Give default (the read abox %s runs alone) or verbs", c.Word)
		}
		if c.Default != "" {
			m.checkRead(p, "commands.default", c.Default, true)
		}
		for _, name := range sortedKeys(c.Verbs) {
			m.checkVerb(p, name, c.Verbs[name])
		}
	}
	if s := m.Setup; s != nil {
		m.checkSetup(p, s)
	}
}

func (m *Manifest) checkVerb(p *problems, name string, v Verb) {
	at := "commands.verbs." + name
	if !commandWordPattern.MatchString(name) {
		p.add("commands.verbs: %q is not a verb (lowercase letters, digits and -, a letter first, 2-20 characters)", name)
	}
	if name == "help" {
		p.add("commands.verbs.help: help is abox's own (abox help WORD shows the word's verbs). Choose another verb")
	}
	checkLine(p, at+".summary", v.Summary, true)
	switch {
	case v.Setup && (v.Op != "" || v.Args != nil || v.Files != nil):
		p.add("%s: give op or setup: true, not both. A setup verb runs the setup only", at)
	case v.Setup && m.Setup == nil:
		p.add("%s.setup: the extension declares no setup", at)
	case v.Setup:
	case v.Op == "":
		p.add("%s: give op (one of the extension's ops) or setup: true", at)
	default:
		if o, ok := m.runnableOp(p, at+".op", v.Op); ok {
			checkFixedArgs(p, at, o, v.Args)
			checkFiles(p, at, o, v.Files)
			checkVerbFlags(p, at, o, v)
		}
	}
}

// GlobalFlags: the flags abox reads itself on any command (cli's leading globals and every command's own), so no
// verb's flag may take one.
var GlobalFlags = []string{"b", "box", "v", "verbose", "json", "yes", "h", "help", "version", "client-term", "client-box"}

// VerbFlag: the flag that gives arg k on the command line: its file's flag, else its name with - for _.
func VerbFlag(v Verb, k string) string {
	if f := v.Files[k]; f != "" {
		return f
	}
	return strings.ReplaceAll(k, "_", "-")
}

// checkVerbFlags: no flag of the verb (an arg's, a file's) is one abox reads itself.
func checkVerbFlags(p *problems, at string, o AdminOp, v Verb) {
	for _, k := range sortedKeys(o.Args) {
		if _, fixed := v.Args[k]; fixed {
			continue
		}
		if flag := VerbFlag(v, k); slices.Contains(GlobalFlags, flag) {
			p.add("%s: --%s (the argument %s) is one of abox's own flags. Name the file's flag in files, or rename the argument", at, flag, k)
		}
	}
}

func (m *Manifest) checkSetup(p *problems, s *Setup) {
	checkLine(p, "setup.title", s.Title, true)
	checkLine(p, "setup.question", s.Question, false)
	checkLine(p, "setup.choose", s.Choose, true)
	if len(s.Choices) == 0 {
		p.add("setup.choices is empty. Give at least one choice")
	}
	for i, c := range s.Choices {
		at := fmt.Sprintf("setup.choices[%d]", i)
		checkLine(p, at+".label", c.Label, true)
		checkLine(p, at+".detail", c.Detail, false)
		if len(c.Steps) == 0 {
			p.add("%s.steps is empty. Give at least one step", at)
		}
		for j, st := range c.Steps {
			m.checkStep(p, fmt.Sprintf("%s.steps[%d]", at, j), st)
		}
	}
	if s.Then != "" {
		m.checkRead(p, "setup.then", s.Then, true)
	}
	if s.Person != "" {
		m.checkRead(p, "setup.person", s.Person, false)
	}
}

func (m *Manifest) checkStep(p *problems, at string, st SetupStep) {
	given := 0
	for _, s := range []string{st.Show, st.Op, st.Handoff} {
		if s != "" {
			given++
		}
	}
	switch {
	case given != 1:
		p.add("%s: give exactly one of show, op and handoff", at)
	case st.Show != "":
		if st.Ask != nil || st.Args != nil || st.Files != nil || st.Retry {
			p.add("%s: a show step shows its read's answer only. ask, args, files and retry are an op step's", at)
		}
		m.checkRead(p, at+".show", st.Show, false)
	case st.Op != "":
		if o, ok := m.runnableOp(p, at+".op", st.Op); ok {
			checkAsk(p, at, o, st.Ask, st.Args)
			checkFixedArgs(p, at, o, st.Args)
			checkFiles(p, at, o, st.Files)
		}
	default:
		if st.Args != nil || st.Files != nil || st.Retry {
			p.add("%s: a handoff step asks its args (ask) only. args, files and retry are an op step's", at)
		}
		switch o, ok := m.Ops[st.Handoff]; {
		case !ok:
			p.add("%s.handoff: %q is not one of the extension's ops", at, st.Handoff)
		case o.Handoff == nil:
			p.add("%s.handoff: %s is not a hand-off op (an op with handoff). Run it as an op step", at, st.Handoff)
		default:
			checkAsk(p, at, o, st.Ask, nil)
		}
	}
}

// runnableOp: name is one of m's ops a verb or an op step runs: declared, not a callback, not a hand-off.
func (m *Manifest) runnableOp(p *problems, at, name string) (AdminOp, bool) {
	o, ok := m.Ops[name]
	switch {
	case !ok:
		p.add("%s: %q is not one of the extension's ops", at, name)
	case o.Callback:
		p.add("%s: %s is a callback, which only the web's hand-off asks", at, name)
	case o.Handoff != nil:
		p.add("%s: %s is a hand-off op, which runs only as a setup step's handoff", at, name)
	default:
		return o, true
	}
	return AdminOp{}, false
}

// checkRead: name is a read the word or the setup shows: one of m's ops that writes, seals and sets nothing (not a
// callback or a hand-off), or, when core, a core read that has a command (CoreReads) and m's web.ops lists (repos.host).
func (m *Manifest) checkRead(p *problems, at, name string, core bool) {
	id, op, dotted := strings.Cut(name, ".")
	if !dotted {
		id, op = m.ID, name
	}
	if !readNamePattern.MatchString(name) {
		p.add("%s: %q is not an op's name (status) or a core read's (repos.host)", at, name)
		return
	}
	if id == m.ID {
		switch o, ok := m.Ops[op]; {
		case !ok:
			p.add("%s: %q is not one of the extension's ops", at, name)
		case o.Audited() || o.Callback || o.Handoff != nil:
			p.add("%s: %s is not a read (an op that writes, seals and sets nothing)", at, name)
		}
		return
	}
	switch ns := CoreNamespaces(); {
	case !core:
		p.add("%s: %q is not one of the extension's ops", at, name)
	case ns != nil && !slices.Contains(ns, id):
		p.add("%s: %s is another extension's operation. Show one of the extension's own reads, or a core read", at, name)
	case CoreReads[name] == nil:
		p.add("%s: the core read %s has no command that prints it. Show one of these core reads: %s", at, name,
			strings.Join(slices.Sorted(maps.Keys(CoreReads)), ", "))
	case !slices.Contains(m.PageOps(), name):
		p.add("%s: the core read %s is not in web.ops. List it there: a core read shown is one the extension's page may ask", at, name)
	default:
		if op, ok := LookupPageOp(name); ok && (op.Write || op.Stream || op.Callback || op.NoPage) {
			p.add("%s: %s is not a read", at, name)
		}
	}
}

// checkFixedArgs: each fixed value is one of o's args, never a secret, of its type.
func checkFixedArgs(p *problems, at string, o AdminOp, args map[string]any) {
	for _, k := range sortedKeys(args) {
		switch a, ok := o.Args[k]; {
		case !ok:
			p.add("%s.args: %q is not one of the op's arguments", at, k)
		case a.Type == "secret":
			p.add("%s.args.%s: a secret is never written in the manifest. Read it from a file (files) or ask it", at, k)
		default:
			if err := DecodeOpArgs(o, map[string]any{k: args[k]}); err != nil {
				p.add("%s.args.%s: %v", at, k, err)
			}
		}
	}
}

// checkFiles: each file is one of o's secret args, by a flag word no other arg's flag (app_id: --app-id) or file takes.
func checkFiles(p *problems, at string, o AdminOp, files map[string]string) {
	argFlags := map[string]string{}
	for _, k := range sortedKeys(o.Args) {
		argFlags[strings.ReplaceAll(k, "_", "-")] = k
	}
	seen := map[string]string{}
	for _, k := range sortedKeys(files) {
		flag := files[k]
		switch a, ok := o.Args[k]; {
		case !ok:
			p.add("%s.files: %q is not one of the op's arguments", at, k)
		case a.Type != "secret":
			p.add("%s.files.%s: only a secret is read from a file, and %s is a %s", at, k, k, a.Type)
		}
		switch {
		case !flagPattern.MatchString(flag):
			p.add("%s.files.%s: %q is not a flag's word (lowercase letters, digits and -, a letter first: token-file)", at, k, flag)
		case seen[flag] != "":
			p.add("%s.files: %s and %s both name the flag --%s", at, seen[flag], k, flag)
		case argFlags[flag] != "" && argFlags[flag] != k:
			p.add("%s.files.%s: --%s is the flag of the op's argument %s", at, k, flag, argFlags[flag])
		}
		seen[flag] = k
	}
}

// checkAsk: each asked arg is one of o's, asked once, and has no fixed value.
func checkAsk(p *problems, at string, o AdminOp, ask []string, fixed map[string]any) {
	seen := map[string]bool{}
	for _, k := range ask {
		_, isFixed := fixed[k]
		switch _, ok := o.Args[k]; {
		case !ok:
			p.add("%s.ask: %q is not one of the op's arguments", at, k)
		case seen[k]:
			p.add("%s.ask: %s is asked twice", at, k)
		case isFixed:
			p.add("%s.ask: %s has a fixed value in args, so it is not asked", at, k)
		}
		seen[k] = true
	}
}

// checkLine: one line of at most CommandTextMax characters, no control character; empty only when not required.
func checkLine(p *problems, at, s string, required bool) {
	switch {
	case strings.TrimSpace(s) == "":
		if required {
			p.add("%s is empty", at)
		}
	case strings.IndexFunc(s, isControl) >= 0:
		p.add("%s is one line, no control character", at)
	case utf8.RuneCountInString(s) > CommandTextMax:
		p.add("%s has more than %d characters", at, CommandTextMax)
	}
}

// CommandLines: the consent's lines of m's word and setup.
func (m *Manifest) CommandLines() []string {
	var out []string
	if c := m.Commands; c != nil {
		line := "  adds the command `abox " + c.Word + "`"
		if len(c.Verbs) > 0 {
			line += " (" + strings.Join(sortedKeys(c.Verbs), ", ") + ")"
		}
		out = append(out, line)
	}
	if m.Setup != nil {
		out = append(out, "  has a guided setup: abox ext setup "+m.ID)
	}
	return out
}

// checkCommandWords: no extension's word is a harness's id or alias, or another extension's id or word, so abox WORD
// has one meaning. An extension's own id may be its word. harnesses: the harness ids known beside the catalog's.
func (c Catalog) checkCommandWords(harnesses []string) []string {
	type owner struct{ id, what string }
	taken := map[string]owner{}
	for alias, h := range box.ReleaseAliases {
		taken[alias] = owner{h, "the harness " + h + "'s alias"}
		taken[h] = owner{h, "the harness " + h + "'s id"}
	}
	for _, h := range harnesses {
		taken[h] = owner{h, "the harness " + h + "'s id"}
	}
	for _, h := range c.Harnesses() {
		taken[h] = owner{h, "the harness " + h + "'s id"}
		if a := c[h].HarnessProfile().Alias; a != "" {
			taken[a] = owner{h, "the harness " + h + "'s alias"}
		}
	}
	for _, id := range c.IDs() {
		if _, ok := taken[id]; !ok {
			taken[id] = owner{id, "the extension " + id + "'s id"}
		}
	}
	var out []string
	words := map[string]string{} // word -> the first extension that declares it
	for _, id := range c.IDs() {
		cm := c[id].Commands
		if cm == nil || cm.Word == "" {
			continue
		}
		w := cm.Word
		if o, ok := taken[w]; ok && o.id != id {
			out = append(out, fmt.Sprintf("extension %s: commands.word: %q is %s. Choose another word", id, w, o.what))
		}
		if first, ok := words[w]; ok {
			out = append(out, fmt.Sprintf("extensions %s and %s both declare the command word %s", first, id, w))
			continue
		}
		words[w] = id
	}
	return out
}
