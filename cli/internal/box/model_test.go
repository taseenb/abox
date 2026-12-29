package box

import "testing"

func TestTheModelWarning(t *testing.T) {
	sealed := map[string]bool{}
	has := func(name string) bool { return sealed[name] }
	for _, c := range []struct {
		config string
		sealed []string
		want   string
	}{
		// no harness, no place for a model: the harness's warning says what to add first
		{`{}`, nil, ""},
		{`{"extensions": {"github": {}}}`, nil, ""},
		{`{"extensions": {"opencode": {}}}`, nil, "no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>"},
		{`{"extensions": {"opencode": {"models": {"default": ""}}}}`, nil, "no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>"},
		{`{"extensions": {"opencode": {"models": {"default": "deepseek/flash"}}}}`, nil, "the default model's provider deepseek has no key, so nothing will start work. Seal one with sudo abox provider login deepseek"},
		{`{"extensions": {"opencode": {"models": {"default": "deepseek/flash"}}}}`, []string{"provider_deepseek"}, ""},
		{`{"extensions": {"opencode": {"models": {"default": "Bad_Id/x"}}}}`, nil, ""},
		{`not json`, nil, "no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>"},
	} {
		sealed = map[string]bool{}
		for _, s := range c.sealed {
			sealed[s] = true
		}
		if got := ModelWarning([]byte(c.config), has); got != c.want {
			t.Errorf("%s %v: %q", c.config, c.sealed, got)
		}
	}
	if CredentialFile("provider_moonshotai-cn") != "abox-provider-moonshotai-cn.cred" || CredentialFile("github_token") != "abox-github-token.cred" {
		t.Fatal("the sealed file names are not abox-NAME.cred")
	}
	in, err := ReadInstance([]byte(`{"secrets":{"key":null,"items":[{"name":"gh_token","file":"","provenance":""},{"name":"provider_x","file":"","provenance":""}]}}`))
	if err != nil || !in.Sealed("provider_x") || in.Sealed("provider_y") {
		t.Fatal("the manifest is not read")
	}
}
