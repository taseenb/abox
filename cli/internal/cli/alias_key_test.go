package cli

import "testing"

// An OWNER/REPO whose name only holds a key's shape goes on; one with a part that begins as a key is refused, and so
// is a key with a slash after it.
func TestARepositorysNameIsNoKey(t *testing.T) {
	run := "a1B2a1B2a1B2a1B2a1B2a1B2"
	for word, want := range map[string]bool{
		"acme/web-sk-learn-extensions-and-more": false,
		"acme-sk-learn-extensions-and-co/web":   false,
		"acme/web":                              false,
		"acme/sk-" + run:                        true,
		"acme/_sk-" + run:                       true,
		"sk-" + run + "/web":                    true,
		"sk-" + run:                             true,
		"web-sk-" + run:                         true,
		"acme/web/sk-" + run:                    true,
	} {
		if got := holdsKey([]string{word}); got != want {
			t.Errorf("%s: a key %v, want %v", word, got, want)
		}
	}
}
