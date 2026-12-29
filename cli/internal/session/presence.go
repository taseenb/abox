package session

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Presence is all that the box's web UI is told of an open session: the harness, the repository or the project
// it is in, and since when. Never the person, a folder, a title or a word of it.
type Presence struct {
	Harness   string `json:"harness"`
	Repo      string `json:"repo,omitempty"`
	Project   string `json:"project,omitempty"`
	StartedAt string `json:"started_at"`
}

// PresenceOf: unit is a repository's name (OWNER/REPO), else a project's.
func PresenceOf(harness, unit string, at time.Time) Presence {
	p := Presence{Harness: harness, StartedAt: at.UTC().Format(time.RFC3339)}
	if strings.Contains(unit, "/") {
		p.Repo = unit
	} else {
		p.Project = unit
	}
	return p
}

func presenceFile(root, unit string) string {
	return filepath.Join(box.SessionsDir(root), unit+".json")
}

// Tell writes the presence of the session in unit, for the web account's group to read. The unit removes it as it ends
// (forget), so a dropped connection or a killed opener leaves none.
func Tell(files sys.FS, root, unit string, gid int, p Presence) error {
	dir := box.SessionsDir(root)
	if err := files.EnsureDir(dir, 0o750); err != nil {
		return err
	}
	if err := files.Lchown(dir, -1, gid); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return files.WriteFileAs(presenceFile(root, unit), append(data, '\n'), 0o640, -1, gid)
}

// Untell removes it: the opener's own, for a unit that never started.
func Untell(files sys.FS, root, unit string) { _ = files.Remove(presenceFile(root, unit)) }

// forget is the unit's property that removes its presence, as root (+), however the unit ends.
func forget(root, unit string) string {
	return "ExecStopPost=+/bin/rm -f " + presenceFile(root, unit)
}
