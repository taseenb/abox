package cli

import (
	"strings"
	"unicode"

	"github.com/taseenb/abox/cli/internal/flow"
)

// RequiredArgs: Args's leading upper-case words; a `|` outside brackets declares its minimum in MinArgs.
func (s Spec) RequiredArgs() int {
	if hasTopLevelBar(s.Args) {
		return s.MinArgs
	}
	n := 0
	for _, word := range strings.Fields(s.Args) {
		if !requiredWord(word) {
			break
		}
		n++
	}
	return n
}

func hasTopLevelBar(args string) bool {
	depth := 0
	for _, r := range args {
		switch r {
		case '[':
			depth++
		case ']':
			depth--
		case '|':
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

func requiredWord(word string) bool {
	if strings.ContainsAny(word, "[|") || strings.Contains(word, "...") || strings.HasPrefix(word, "-") {
		return false
	}
	upper := false
	for _, r := range word {
		if unicode.IsLower(r) {
			return false
		}
		upper = upper || unicode.IsUpper(r)
	}
	return upper
}

// checkArgCount refuses a command missing one of its required words, before it runs here or reaches a box.
func checkArgCount(cmd *Command, positional []string) error {
	need := cmd.RequiredArgs()
	if len(positional) >= need {
		return nil
	}
	if words := strings.Fields(cmd.Args); !hasTopLevelBar(cmd.Args) && len(positional) < len(words) {
		return flow.Usagef("%s needs %s", cmd.Name(), words[len(positional)])
	}
	return flow.Usagef("%s needs %s", cmd.Name(), cmd.Args)
}
