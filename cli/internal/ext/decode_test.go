package ext

import (
	"strings"
	"testing"
)

// A manifest that does not decode says every problem at once, each at its line and column with its path, an unknown key
// with the nearest known one.
func TestManifestErrorsNameThePath(t *testing.T) {
	const base = `{
  "id": "redis-cache",
  "version": "1.0.0",
  "name": "Redis cache",
  "description": "A cache",
  "services": {
    "redis-cache": {
      "run": ["/usr/bin/redis-server"],
      "restart": "always"
    }
  }
}`
	edit := func(old, new string) string {
		if !strings.Contains(base, old) {
			t.Fatalf("the base has no %q", old)
		}
		return strings.Replace(base, old, new, 1)
	}
	cases := []struct {
		name, in string
		want     []string
	}{
		{"a typo", edit(`"restart"`, `"restrat"`), []string{
			`r/extension.json:9:7: services.redis-cache.restrat: unknown key. Did you mean "restart"?`}},
		{"two typos, two lines", edit(`"restart": "always"`, `"restrat": "always", "rum": []`), []string{
			`r/extension.json:9:7: services.redis-cache.restrat: unknown key. Did you mean "restart"?`,
			`r/extension.json:9:28: services.redis-cache.rum: unknown key. Did you mean "run"?`}},
		{"far from every key", edit(`"name"`, `"homepage": "x", "name"`), []string{
			`r/extension.json:4:3: homepage: unknown key`}},
		{"another case", edit(`"name"`, `"NAME"`), []string{
			`r/extension.json:4:3: NAME: unknown key. Did you mean "name"?`}},
		{"a trailing comma", edit(`"always"
`, `"always",
`), []string{
			`r/extension.json:10:5: invalid character '}' looking for beginning of object key string`}},
		{"a list given a string", edit(`"services"`, `"packages": {"apt": "jq"}, "services"`), []string{
			`r/extension.json:6:23: packages.apt: a list of strings, not a string`}},
		{"a null", edit(`"services"`, `"agents": null, "services"`), []string{
			`r/extension.json:6:13: agents: null is not allowed. Leave the key out`}},
		{"a fraction", edit(`"services"`, `"resources": {"disk_gib": 1.5}, "services"`), []string{
			`r/extension.json:6:29: resources.disk_gib: a whole number, not 1.5`}},
		{"a key given twice", edit(`"name"`, `"id": "again", "name"`), []string{
			`r/extension.json:4:3: id: given twice`}},
		{"data after", base + " {}", []string{`r/extension.json:12:3: data after the manifest`}},
		{"a cut file", base[:20], []string{`r/extension.json:2:19: the file ends inside a value`}},
		{"P10: models.fallback is gone", edit(`"services"`,
			`"models": {"llm": {"option": "llm", "fallback": ["model"]}}, "services"`), []string{
			`r/extension.json:6:39: models.llm.fallback: unknown key`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.in), "r")
			want := strings.Join(c.want, "\n")
			if err == nil || err.Error() != want {
				t.Errorf("got:\n%v\nwant:\n%s", err, want)
			}
		})
	}
	if _, err := Parse([]byte(base), "r"); err != nil {
		t.Fatalf("the base: %v", err)
	}
}
