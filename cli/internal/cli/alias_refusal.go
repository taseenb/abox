package cli

import (
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/mask"
)

// plainWord: no flag (a unit, a verb, a flag's value).
func plainWord(word string) bool { return !strings.HasPrefix(word, "-") }

// holdsKey: a word has the shape of a known kind of key (`abox WORD KEY`, the verb forgotten). An alias's words go to
// the box's command line, where sudo logs them, so none goes. An OWNER/REPO is no key when neither part begins as one
// (acme/web-sk-learn-examples-2026: the shape is in the name).
func holdsKey(words []string) bool {
	return slices.ContainsFunc(words, func(word string) bool {
		_, n := mask.Question(word)
		return n > 0 && (!box.ValidRepoSlug(word) || slices.ContainsFunc(strings.Split(word, "/"), beginsAsKey))
	})
}

// beginsAsKey: part's first characters are a known kind of key, after an underscore too (mask.Question's shapes).
func beginsAsKey(part string) bool {
	masked, _ := mask.Question(part)
	return strings.HasPrefix(strings.TrimPrefix(masked, "_"), mask.QuestionMasked)
}

// aliasTyped: the alias words the person typed for the resolved command, for a hint that names a command to run again
// (abox WORD, abox WORD login), never the hidden command they resolve to.
func aliasTyped(args, resolved []string) string {
	if len(resolved) >= len(SessionPath) && slices.Equal(resolved[:len(SessionPath)], SessionPath) || len(args) < 2 {
		return args[0]
	}
	return args[0] + " " + args[1]
}

// aliasRefusal: why a known alias's words are no session and no verb it takes, else nil. It names the alias and its
// verb only: a word after them (a key typed for login) is never echoed.
func aliasRefusal(reg *Registry, words, args []string) error {
	if len(words) == 0 || len(args) < 2 || args[0] != words[0] || !aliasWord.MatchString(words[0]) || reg.HasWord(words[0]) ||
		!knownAlias(words[0]) {
		return nil
	}
	word, next := args[0], args[1]
	switch {
	case holdsKey(args[1:]):
		return flow.Usagef("abox %s takes no key on its command line, so nothing was sent to the box. Run abox provider login ID to give a provider's key. If the key is in your shell's history, replace it", word)
	case slices.Contains(filesVerbs, next):
		return flow.Usagef("unknown command: %s %s. Use abox %s files %s", word, next, word, next)
	case slices.Contains(aliasVerbs, next):
		if next == "files" || len(args) == 2 {
			return nil
		}
		return flow.Usagef("abox %s %s takes no other words. Run abox %s %s -h to see its help", word, next, word, next)
	case !plainWord(next):
		if slices.ContainsFunc(args[2:], plainWord) {
			return flow.Usagef("the repository or project goes right after %s, before the harness's flags. Run abox %s OWNER/REPO FLAGS to open it with them", word, word)
		}
	case len(args) > 2 && plainWord(args[2]):
		if verb := nearVerb(next); verb != "" {
			return flow.Usagef("unknown command: %s %s. Did you mean abox %s %s?", word, next, word, verb)
		}
	}
	return nil
}
