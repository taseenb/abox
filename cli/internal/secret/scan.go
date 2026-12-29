package secret

import "strings"

// The credential-looking strings in what the admin or an extension puts on the box, found by the rules of rules.go.

func FindSecret(text string) (int, bool) {
	return rules().find(text)
}

func HasSecret(text string) bool {
	_, ok := FindSecret(text)
	return ok
}

func SecretLine(text string) int {
	i, ok := FindSecret(text)
	if !ok {
		return 0
	}
	return strings.Count(text[:i], "\n") + 1
}
