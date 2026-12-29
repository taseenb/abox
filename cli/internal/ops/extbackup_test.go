package ops

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// ext.restore takes an archive only from the extension's own backup folder, by its clean path; any other is refused
// before the box reads it.
func TestARestoreTakesOnlyTheExtensionsOwnArchives(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.addHello("git", "main")
	dir := filepath.Join(box.BackupsDir(w.d.P), helloID)
	for _, archive := range []string{
		"/etc/shadow",
		"relative/" + helloID + "-20261201T000000Z.tar.gz",
		dir + "/../other/other-20261201T000000Z.tar.gz",
		filepath.Join(box.BackupsDir(w.d.P), "other", "other-20261201T000000Z.tar.gz"),
		filepath.Join(dir, "sub", helloID+"-20261201T000000Z.tar.gz"),
		filepath.Join(dir, helloID+"-20261201T000000Z.tar.gz.sha256"),
	} {
		a, line := w.ask("ext.restore", `{"id":"`+helloID+`","archive":"`+archive+`"}`)
		if a.OK || a.Error.Kind != KindBadRequest || !strings.Contains(a.Error.Detail, "archive is one of "+helloID+"'s archives in "+dir) {
			t.Errorf("%s: %s", archive, line)
		}
	}
	// an extension with no data hook: nothing to back up or restore, said with the way to see it
	if a, line := w.ask("ext.backup", `{"id":"`+helloID+`"}`); a.OK || a.Error.Kind != KindRefused ||
		!strings.Contains(a.Error.Detail, "is not an installed extension with a data.backup hook") || !strings.Contains(a.Error.Detail, "Run sudo abox ext status "+helloID) {
		t.Errorf("backup: %s", line)
	}
	if a, line := w.ask("ext.restore", `{"id":"`+helloID+`"}`); a.OK || a.Error.Kind != KindRefused || !strings.Contains(a.Error.Detail, "data.restore hook") {
		t.Errorf("restore: %s", line)
	}
	if a, line := w.ask("ext.backup", `{"id":"../x"}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("a bad id: %s", line)
	}
}

func TestTheDataOpsAuditNoPath(t *testing.T) {
	t.Parallel()
	got := extDataAudit(ExtRestoreArgs{ID: "hello", Archive: "/var/backups/abox/hello/hello-1.tar.gz"})
	if got["id"] != "hello" || got["archive"] != true || len(got) != 2 {
		t.Errorf("%v", got)
	}
	if got := extDataAudit(ExtIDArgs{ID: "Bad/ID"}); len(got) != 0 {
		t.Errorf("%v", got)
	}
}
