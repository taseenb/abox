//go:build aboxtesthooks

package extflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// Add and update (a stage) show a provider built for an older contract revision as a consent's warning, and refuse one
// built for a newer revision, naming both.
func TestAStageWarnsOfAnOlderRevisionAndRefusesANewerOne(t *testing.T) {
	providing := func(t *testing.T, revision string) string {
		dir := helloCopy(t, "")
		path := filepath.Join(dir, ext.ManifestFile)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, strings.Replace(string(data), `"services":`,
			`"provides": {"repo-host@1": {"service": "outside-hello"`+revision+`}}, "services":`, 1))
		return dir
	}
	_, e := stageBox(t)
	c := stage(t, e, providing(t, ""))
	if len(c.Warnings) == 0 || !strings.HasPrefix(c.Warnings[0], "provides.repo-host@1: built for repo-host@1 revision 1, "+
		"and this abox") || !strings.Contains(c.Warnings[0], "has revision 4, so it may lack the optional operations access, account. abox works without them") {
		t.Errorf("the consent's warnings: %q", c.Warnings)
	}
	// the registry's repo-host@1 is revision 4: 5 is newer
	c, err := Stage(context.Background(), e, StageRequest{From: providing(t, `, "revision": 5`)})
	if err != nil || c.OK || len(c.Problems) != 1 || !strings.Contains(c.Problems[0],
		"provides.repo-host@1.revision: built for repo-host@1 revision 5, and this abox") {
		t.Errorf("a newer revision: %+v %v", c, err)
	}
}
