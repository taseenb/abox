// Package testkey makes the invented credentials of the tests. A test puts one together when it runs, so no file of the
// repository holds a text that a key scanner takes for a real key.
package testkey

var prefixes = map[string]string{
	"stripe":      "sk" + "_test_",
	"stripe-live": "sk" + "_live_",
	"placeholder": "sk" + "_test_ABOXPH", // what an agent sees in place of a Stripe key
	"openai":      "sk" + "-",
	"classic":     "ghp" + "_", // a classic personal one
	"gitlab":      "gl" + "pat-",
	"npm":         "npm" + "-",
	"credential":  "sec" + "ret_", // the sealed credential of a repository's value: 16 hexadecimal digits follow
}

// Of is the invented credential of a kind that ends with rest.
func Of(kind, rest string) string {
	prefix, ok := prefixes[kind]
	if !ok {
		panic("testkey.Of: no kind " + kind)
	}
	return prefix + rest
}
