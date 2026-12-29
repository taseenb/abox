package configsync

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Pulled is what Pull did.
type Pulled int

const (
	// NotChanged: the box's config.json is the last sync's (the command changed nothing).
	NotChanged Pulled = iota
	// Recorded: this machine's copy was the box's already: the record says so.
	Recorded
	// Brought: the box's file replaced this machine's copy (kept first) and the record.
	Brought
	// ChangedHere: this machine's copy changed since the last sync too: left as it is for config sync.
	ChangedHere
)

// Pull brings there, the box's config.json, into home's ~/.abox/config.json and boxName's sync record, as config sync
// pulls a file, once a command this machine ran on the box may have changed it: when this copy is the last sync's (what
// it replaces kept in ~/.abox/backups/config-STAMP, that folder returned), else not at all (ChangedHere). The record
// keeps every other file's hash; the merge's base (ClientBaseFile) becomes there.
func Pull(fsys sys.FS, home, boxName string, there []byte, now time.Time) (Pulled, string, error) {
	base, err := syncstate.Load(fsys, ClientStateFile(home, boxName))
	if err != nil {
		return NotChanged, "", err
	}
	file := HomeTree(home, "").Config
	here, err := fsys.ReadFileLimit(file, MaxFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		here = nil
	case err != nil:
		return NotChanged, "", err
	}
	box, last, mine := syncstate.Hash(there), base[KeyConfig], ""
	if here != nil {
		mine = syncstate.Hash(here)
	}
	switch {
	case box == last:
		return NotChanged, "", nil
	case box == mine:
		return Recorded, "", record(fsys, home, boxName, base, there)
	case mine != last:
		return ChangedHere, "", nil
	}
	backup := ""
	if here != nil {
		stamp := filepath.Join(home, ".abox", "backups", "config-"+syncstate.Stamp(now))
		kept, err := syncstate.KeepFile(fsys, file, filepath.Join(stamp, KeyConfig))
		if err != nil {
			return NotChanged, "", fmt.Errorf("the backup failed: %w", err)
		}
		if kept {
			backup = stamp
		}
	}
	if err := fsys.WriteFile(file, there, 0o600); err != nil {
		return NotChanged, "", err
	}
	return Brought, backup, record(fsys, home, boxName, base, there)
}

// record: config.json's hash in the sync's record, and the merge's base its bytes.
func record(fsys sys.FS, home, boxName string, base syncstate.Manifest, data []byte) error {
	base[KeyConfig] = syncstate.Hash(data)
	if err := syncstate.Save(fsys, ClientStateFile(home, boxName), base); err != nil {
		return err
	}
	return fsys.WriteFile(ClientBaseFile(home, boxName), data, 0o600)
}
