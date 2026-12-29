package extcmd

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A provider ext init writes ships only what the box runs: validate --show says in one line what it left out, and its
// digest, consent and notes never see the author's tooling (the schema's long line among them).
func TestValidateShowSaysTheAuthorsToolingWasLeftOut(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "hello")
	if code, _, errOut := initRun(t, parent, dir, "--provides", "repo-host@1"); code != 0 {
		t.Fatalf("ext init: exit %d, %q", code, errOut)
	}
	code, out, errOut := validateRun(t, parent, "--show", dir)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, %q", code, errOut)
	}
	line := regexp.MustCompile(`(?m)^Left out, the author's tooling: (\d+) files, \d+ KiB \((.*)\)$`).FindStringSubmatch(out)
	named := "abox-ext.d.ts, contracts/lib/check.ts, contracts/repo-host@1/check.ts, contracts/repo-host@1/fake.ts, extension.schema.json, test/, tsconfig.json"
	if line == nil || line[1] != "8" || line[2] != named {
		t.Errorf("no left-out line of 8 files that names them:\n%s", out)
	}
	// the left-out line names them; no other line does
	rest := strings.Replace(out, line[0], "", 1)
	for _, never := range []string{"extension.schema.json", "abox-ext.d.ts", "tsconfig.json", "test/", "fake.ts", "check.ts"} {
		if strings.Contains(rest, never) {
			t.Errorf("%s is in the output:\n%s", never, out)
		}
	}
	for _, ships := range []string{"package.json", "README.md", "contracts/lib/listen.ts"} {
		if !strings.Contains(out, ships) {
			t.Errorf("%s is not among the files:\n%s", ships, out)
		}
	}
	_, js, _ := validateRun(t, parent, "--show", "--json", dir)
	var shown Shown
	if err := json.Unmarshal([]byte(js), &shown); err != nil || shown.LeftOut == nil || shown.LeftOut.Files != 8 || len(shown.LeftOut.Names) != 7 || shown.LeftOut.Bytes < 70<<10 {
		t.Errorf("the JSON's left_out: %v %+v", err, shown.LeftOut)
	}
}
