package box

import "testing"

func TestEnabledRepoSlugs(t *testing.T) {
	doc, err := ParseDoc([]byte(`{"repos":[{"slug":"a/b"},{"slug":"c/d","enabled":false},{"slug":"e/f","enabled":true},{"enabled":true},{"slug":""}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := ConfigFrom(doc).EnabledRepoSlugs(); len(got) != 2 || got[0] != "a/b" || got[1] != "e/f" {
		t.Fatalf("%q", got)
	}
	if got := ConfigFrom(nil).EnabledRepoSlugs(); got != nil {
		t.Fatalf("%q", got)
	}
}

func TestExtensionOption(t *testing.T) {
	doc, err := ParseDoc([]byte(`{"extensions":{"forge":{"auth":"token","port":3}}}`))
	if err != nil {
		t.Fatal(err)
	}
	c := ConfigFrom(doc)
	if c.ExtensionOption("forge", "auth") != "token" || c.ExtensionOption("forge", "port") != "" || c.ExtensionOption("other", "auth") != "" ||
		ConfigFrom(nil).ExtensionOption("forge", "auth") != "" {
		t.Error("the options as written")
	}
}
