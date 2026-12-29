package cli

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// AliasPath: the box's command that resolves a harness's alias.
var AliasPath = []string{"harness", "alias"}

var aliasWord = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

// aliasVerbs: the words an alias may carry: the role's sign-in verbs and files (`abox WORD files [VERB] ...`, the admin
// tree's command). filesVerbs come after files: one typed right after the alias is refused naming its files form
// (aliasRefusal).
var (
	aliasVerbs = []string{"login", "logout", "status", "files"}
	filesVerbs = []string{"list", "new", "edit", "remove"}
)

// knownAlias: word is an alias of a release harness (built into the binary, so a bare client knows them; a test seam).
var knownAlias = box.IsHarnessAlias

// SessionPath: the box's command that opens a person's session (`abox WORD [UNIT] [FLAGS]`).
var SessionPath = []string{"session", "open"}

// aliasForm: args as the box's command when the first word is no command or group but a known alias. Followed by one
// role verb, it is the alias command (an admin tree's verb is the role's own command with the word). Followed by
// nothing, by another word or by a flag, it is a session (sessionForm). Checking knownAlias here means a typo of the
// alias never goes to the box over ssh. The box answers which harness is active.
func aliasForm(reg *Registry, words, args []string) ([]string, bool) {
	if len(words) == 0 || !aliasWord.MatchString(words[0]) || reg.HasWord(words[0]) || len(args) == 0 ||
		args[0] != words[0] || !knownAlias(words[0]) {
		return nil, false
	}
	if len(args) >= 2 && slices.Contains(filesVerbs, args[1]) || holdsKey(args[1:]) {
		return nil, false // aliasRefusal names the files form, or says where a key goes
	}
	if len(args) < 2 || !slices.Contains(aliasVerbs, args[1]) {
		return sessionForm(reg, args)
	}
	files := args[1] == "files"
	if len(args) > 2 && !files {
		return nil, false
	}
	path := AliasPath
	if files {
		path = []string{AliasPath[0], "files"}
	}
	if cmd, used := reg.lookup(path); cmd == nil || used != len(path) {
		return nil, false
	}
	if files {
		return append(append(slices.Clone(path), "--alias", args[0]), args[2:]...), true
	}
	return append(slices.Clone(AliasPath), args...), true
}

// sessionForm: WORD [UNIT] [ARGS...] as `session open [UNIT] --harness ID [-- ARGS...]`. The unit, when given, is the
// word right after the alias; every word after it goes to the harness as it is, in order.
func sessionForm(reg *Registry, args []string) ([]string, bool) {
	if cmd, used := reg.lookup(SessionPath); cmd == nil || used != len(SessionPath) {
		return nil, false
	}
	out, rest := slices.Clone(SessionPath), args[1:]
	if len(rest) > 0 && plainWord(rest[0]) {
		if len(rest) > 1 && plainWord(rest[1]) && nearAliasVerb(rest[0]) {
			return nil, false
		}
		out, rest = append(out, rest[0]), rest[1:]
	} else if slices.ContainsFunc(rest, plainWord) {
		return nil, false // a plain word after a flag, with no unit first: aliasRefusal says the unit goes first
	}
	id := box.ReleaseAliases[args[0]]
	if id == "" {
		id = args[0]
	}
	out = append(out, "--harness", id)
	if len(rest) > 0 {
		out = append(append(out, "--"), rest...)
	}
	return out, true
}

// nearAliasVerb: word is no repository slug and one edit from an alias verb (a letter added, dropped, changed or two
// swapped: "logn", "stauts"), or the verb in other case ("LOGIN"). Followed by a plain word, it is a mistyped verb and
// its argument (a key typed for login), not a unit: those words never reach the box's command line, where sudo logs
// them.
func nearAliasVerb(word string) bool { return nearVerb(word) != "" }

// nearVerb: the alias verb word is a near miss of, else "".
func nearVerb(word string) string {
	if len(word) < 3 || strings.Contains(word, "/") {
		return ""
	}
	lower := strings.ToLower(word)
	for _, verb := range aliasVerbs {
		if lower == verb && word != verb || oneEdit(lower, verb) {
			return verb
		}
	}
	return ""
}

// oneEdit: a and b differ by exactly one insertion, deletion, substitution or swap of two neighbours (ASCII words).
func oneEdit(a, b string) bool {
	if len(a) < len(b) {
		a, b = b, a
	}
	switch len(a) - len(b) {
	case 0:
		var diff []int
		for i := range len(a) {
			if a[i] != b[i] {
				diff = append(diff, i)
			}
		}
		return len(diff) == 1 || (len(diff) == 2 && diff[1] == diff[0]+1 && a[diff[0]] == b[diff[1]] && a[diff[1]] == b[diff[0]])
	case 1:
		i := 0
		for i < len(b) && a[i] == b[i] {
			i++
		}
		return a[i+1:] == b[i:]
	}
	return false
}

// aliasHasABox: one chosen, the default, or this machine is a box; otherwise the word is an unknown command.
func (e *Env) aliasHasABox(box string) bool {
	if box != "" || e.OnABox() {
		return true
	}
	def, _ := e.boxDefault()
	return def != ""
}

// aliasHelp: a known alias with help (exit 0) shows the session form, then the role verbs it carries.
func aliasHelp(reg *Registry, words, args []string, e *Env) (int, bool) {
	if len(words) == 0 || !aliasWord.MatchString(words[0]) || reg.HasWord(words[0]) || !knownAlias(words[0]) {
		return 0, false
	}
	if len(args) > 2 {
		return aliasVerbHelp(reg, args, e)
	}
	if len(args) != 2 || !slices.Contains([]string{"help", "-h", "--help"}, args[1]) {
		return 0, false
	}
	var kids []*Command
	for _, verb := range aliasVerbs {
		if verb == "files" && !box.ReleaseHarnesses[words[0]].Admin {
			continue // an alias without an admin tree has only its sign-in verbs
		}
		if c := aliasVerbCommand(reg, words[0], verb); c != nil {
			kids = append(kids, c)
		}
	}
	writeAliasHelp(e.Out, words[0], kids)
	return 0, true
}

// writeAliasHelp: the session form first, then the alias verbs.
func writeAliasHelp(out io.Writer, word string, kids []*Command) {
	w := &bytes.Buffer{}
	defer func() { _, _ = out.Write(w.Bytes()) }()
	fmt.Fprintf(w, "usage: abox %s [OWNER/REPO|PROJECT] [FLAGS]\nusage: abox %s <command> [options]\n", word, word)
	about := []string{sessionAbout(word)}
	if box.ReleaseHarnesses[word].Subscription {
		about = append(about, fmt.Sprintf("Sign a session in with /login inside it. abox %s login signs in the agents.", word))
	}
	verbs := fmt.Sprintf("abox %s COMMAND runs abox harness COMMAND %s.", word, box.ReleaseAliases[word])
	// only a harness with a sign-in of its own has one to show
	if box.ReleaseHarnesses[word].Subscription {
		verbs += fmt.Sprintf(" abox %s status shows %s's own sign-in.", word, harnessName(word))
	}
	about = append(about, verbs)
	for _, p := range about {
		fmt.Fprintf(w, "\n%s\n", strings.Join(wrapWords(p, helpWidth), "\n"))
	}
	fmt.Fprintf(w, "\ncommands:\n")
	t := &helpTable{}
	for _, c := range kids {
		t.row(c.Synopsis(), c.Summary)
	}
	t.write(w, false)
	fmt.Fprintf(w, "\nabox %s COMMAND -h shows a command's help and options.\n", word)
}

// aliasRegistered: an alias verb's registered word under harness, where it is not the verb (status: the sign-in's,
// harness status being the overview).
var aliasRegistered = map[string]string{"status": "signin-status"}

func aliasVerbCommand(reg *Registry, word, verb string) *Command {
	path := []string{AliasPath[0], cmp.Or(aliasRegistered[verb], verb)}
	cmd, used := reg.lookup(path)
	if cmd == nil || used != len(path) {
		return nil
	}
	c := *cmd
	c.Path = []string{word, verb}
	c.Args = strings.TrimSpace(strings.Replace(c.Args, "[ID]", "", 1)) // the word names the harness
	c.Hidden = false
	return &c
}

// aliasVerbHelp: WORD VERB -h prints that verb's help (exit 0); nothing goes to the box.
func aliasVerbHelp(reg *Registry, args []string, e *Env) (int, bool) {
	if !slices.Contains(aliasVerbs, args[1]) || !slices.ContainsFunc(args[2:], func(a string) bool { return a == "-h" || a == "--help" }) {
		return 0, false
	}
	c := aliasVerbCommand(reg, args[0], args[1])
	if c == nil {
		return 0, false
	}
	writeCommandHelp(e.Out, c, c.bind().flags, nil)
	return 0, true
}
