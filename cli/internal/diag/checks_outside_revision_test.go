//go:build aboxtesthooks

package diag

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/ext"
)

// an installed outside provider built for another revision of its contract: a warn row for an
// older one, naming both revisions and what it may lack; a fail row for a newer one.
func TestTheDoctorNamesAnOutsideProvidersOtherRevision(t *testing.T) {
	was := buildinfo.Version
	buildinfo.Version = "1.2.3"
	t.Cleanup(func() { buildinfo.Version = was })
	for _, c := range []struct {
		name, revision string
		registry       int
		status, detail string
	}{
		{"older", "", 2, StatusWarn, "provides.repo-host@1: built for repo-host@1 revision 1, and this abox (1.2.3) " +
			"has revision 2, so it may lack the optional operations access, account. abox works without them. A version of " +
			"the extension built for revision 2 has them"},
		{"newer", `, "revision": 2`, 1, StatusFail, "provides.repo-host@1.revision: built for repo-host@1 revision 2, " +
			"and this abox (1.2.3) has revision 1. Update abox, or use a version of the extension written for this abox"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Cleanup(ext.PlantRegistryRevision("repo-host@1", c.registry))
			w := newDoctorWorld(t)
			w.writeManifest()
			w.addHello(false)
			files := helloFiles(t)
			files["extension.json"] = bytes.Replace(files["extension.json"], []byte(`"services":`),
				[]byte(`"provides": {"repo-host@1": {"service": "outside-hello"`+c.revision+`}}, "services":`), 1)
			cat := box.OutsideCatalog(w.p)
			w.write(strings.TrimPrefix(filepath.Join(cat, helloID, ext.OutsideTree, ext.ManifestFile), w.root+"/"), string(files["extension.json"]), 0o644)
			digest := ext.DigestFiles(files)
			w.write(strings.TrimPrefix(filepath.Join(cat, helloID, ext.SourceFile), w.root+"/"), fmt.Sprintf(`{"v": 1, "kind": "git",
  "location": "https://github.com/taseenb/abox-example-outside-hello", "ref": "v1.0.0", "commit": "1f7ed93", "digest": %q,
  "files": %d, "bytes": 1, "added_at": "2026-11-12T00:00:00Z", "added_by": "admin", "via": "cli"}`, digest, len(files)), 0o600)
			w.recordHello(digest)
			got := outsideChecks(w)
			if len(got) != 1 || got[0].Status != c.status || got[0].Name != "outside extension "+helloID ||
				!strings.HasSuffix(got[0].Detail, c.detail) {
				t.Errorf("checks: %s", showChecks(got))
			}
		})
	}
}
