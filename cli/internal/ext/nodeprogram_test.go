package ext

import (
	"strings"
	"testing"
)

// A {{node}} command is refused only when Node cannot start it: the first word after {{node}} is a path in the folder
// that Node resolves to no file. Anything else it says nothing of.
func TestANodeCommandIsRefusedOnlyWhenItCannotStart(t *testing.T) {
	tree := map[string]string{"server.js": "", "tool.ts": "", "data.json": "{}", "a..b.js": "", "dir/index.js": "", "empty/x.txt": "", "test/run.js": "",
		"main/package.json": `{"main": "lib/start"}`, "main/lib/start.js": "",
		"nested/package.json": `{"main": "./lib"}`, "nested/lib/index.js": "",
		"away/package.json": `{"main": "../server.js"}`, "outside/package.json": `{"main": "../../other/x.js"}`,
		"stale/package.json": `{"main": "gone.js"}`, "stale/index.js": "",
		"nomain/package.json": `{"type": "module"}`, "badmain/package.json": `{"main": "gone.js"}`}
	for words, want := range map[string]string{
		`"{{ext.dir}}/server.js", "x"`: "", `"{{ext.dir}}/server"`: "", `"{{ext.dir}}/data"`: "", `"{{ext.dir}}/tool.ts"`: "",
		`"{{ext.dir}}/dir"`: "", `"{{ext.dir}}/dir/"`: "", `"{{ext.dir}}/dir/../server.js"`: "", `"{{ext.dir}}/a..b.js"`: "",
		`"{{ext.dir}}/main"`: "", `"{{ext.dir}}/nested"`: "", `"{{ext.dir}}/away"`: "", `"{{ext.dir}}/outside"`: "", `"{{ext.dir}}/stale"`: "",
		// an argument, an option's value, a path that only the box knows
		`"{{ext.dir}}/server.js", "{{ext.dir}}/gone"`:                              "",
		`"--env-file-if-exists", "{{ext.dir}}/local.env", "{{ext.dir}}/server.js"`: "",
		`"--watch-path", "{{ext.dir}}/empty", "{{ext.dir}}/server.js"`:             "",
		`"--no-warnings", "{{ext.dir}}/gone.js"`:                                   "",
		`"{{ext.dir}}/{{options.word}}.js"`:                                        "",
		`"{{ext.dir}}/../other/x.js"`:                                              "",
		`"/usr/share/x/main.js"`:                                                   "",
		`"--version"`:                                                              "",
		`"{{ext.dir}}/gone.js"`:                                                    "gone.js is missing",
		`"{{ext.dir}}/tool"`:                                                       "tool is missing", // Node adds no .ts
		`"{{ext.dir}}/empty"`:                                                      "empty is missing",
		`"{{ext.dir}}/nomain"`:                                                     "nomain is missing",
		`"{{ext.dir}}/badmain"`:                                                    "badmain is missing",
		`"{{ext.dir}}/test/run.js"`:                                                "test/run.js is the author's tooling",
	} {
		files := map[string][]byte{"icon.png": PlaceholderIcon(), ManifestFile: []byte(`{"id": "case", "version": "1.0.0", "name": "Case",
  "description": "A case.", "icon": "icon.png", "options": {"word": {"type": "string", "default": "hi", "description": "A word."}},
  "services": {"a": {"run": ["{{node}}", ` + words + `]}}}`)}
		for name, text := range tree {
			files[name] = []byte(text)
		}
		got := strings.Join(ValidateOutside(FilesReader("/src/case", files), "/src/case", nil).Problems, "\n")
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", words, got, want)
		}
	}
}

// Every command is looked at: a service's run and stop, an operation's run and a check's command.
func TestEveryNodeCommandIsChecked(t *testing.T) {
	const gone = `["{{node}}", "{{ext.dir}}/gone.js"]`
	files := map[string][]byte{"icon.png": PlaceholderIcon(), ManifestFile: []byte(`{"id": "case", "version": "1.0.0", "name": "Case",
  "description": "A case.", "icon": "icon.png", "services": {"a": {"run": ` + gone + `, "stop": ` + gone + `}},
  "ops": {"go": {"summary": "Go", "run": ` + gone + `}}, "checks": [{"command": ` + gone + `}]}`)}
	got := strings.Join(ValidateOutside(FilesReader("/src/case", files), "/src/case", nil).Problems, "\n")
	for _, at := range []string{"services.a.run", "services.a.stop", "ops.go.run", "checks[0].command"} {
		if !strings.Contains(got, at+": gone.js is missing") {
			t.Errorf("%s is not checked:\n%s", at, got)
		}
	}
}
