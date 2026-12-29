package ops

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/extflow"
)

// ext.backup and ext.restore: `abox ext backup|restore ID` for the web. A backup writes ID-STAMP.tar.gz and its
// .sha256 to /var/backups/abox/ID; a restore takes only one of the archives there (the box's own list, newest first),
// its .sha256 checked (backup.Open), and without an archive it lists them and restores nothing.

func init() {
	register(
		&Op{Name: "ext.backup", Write: true, Root: true, Timeout: configTimeout, Decode: strict[ExtIDArgs], Run: typed(extBackup),
			AuditArgs: extDataAudit},
		&Op{Name: "ext.restore", Write: true, Root: true, Sensitive: true, Timeout: configTimeout, Decode: strict[ExtRestoreArgs],
			Run: typed(extRestore), AuditArgs: extDataAudit},
	)
}

type ExtRestoreArgs struct {
	ID string `json:"id"`
	// Archive: one of Archives (a path under /var/backups/abox/ID); empty lists them
	Archive string `json:"archive,omitempty"`
}

// ExtBackedUp: the archive written, "" when the extension had nothing to back up.
type ExtBackedUp struct {
	ID      string `json:"id"`
	Archive string `json:"archive"`
}

// ExtRestored: without an archive, the extension's archives (newest first); with one, Restored is it.
type ExtRestored struct {
	ID       string   `json:"id"`
	Archives []string `json:"archives"`
	Restored string   `json:"restored,omitempty"`
	// Before: the archive of the data that the restore replaced
	Before string `json:"before,omitempty"`
}

// extArchiveDir: the extension's own backup folder, the only place ext.restore takes an archive from.
func extArchiveDir(p box.Paths, id string) string { return filepath.Join(box.BackupsDir(p), id) }

func extBackup(ctx context.Context, d Deps, args ExtIDArgs) (*ExtBackedUp, error) {
	if !validExtID(args.ID) {
		return nil, BadRequest("id is an extension's id")
	}
	if m := InstalledManifest(d.S.FS, d.P, args.ID); m == nil || m.Data == nil || m.Data.Backup == "" {
		return nil, Refused("%s is not an installed extension with a data.backup hook, so there is nothing to back up. Run sudo abox ext status %s to see it", args.ID, args.ID)
	}
	v, e, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	eng, err := extflow.Engine(ctx, e, v)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	dest, err := eng.ExtBackup(args.ID, "")
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: args.ID + "'s data were not backed up: " + err.Error(), Err: err}
	}
	return &ExtBackedUp{ID: args.ID, Archive: dest}, nil
}

func extRestore(ctx context.Context, d Deps, args ExtRestoreArgs) (*ExtRestored, error) {
	if !validExtID(args.ID) {
		return nil, BadRequest("id is an extension's id")
	}
	dir := extArchiveDir(d.P, args.ID)
	if args.Archive != "" && (!filepath.IsAbs(args.Archive) || filepath.Clean(args.Archive) != args.Archive ||
		filepath.Dir(args.Archive) != dir || !strings.HasSuffix(args.Archive, ".tar.gz")) {
		return nil, BadRequest("archive is one of %s's archives in %s (ext.restore without archive lists them)", args.ID, dir)
	}
	if m := InstalledManifest(d.S.FS, d.P, args.ID); m == nil || m.Data == nil || m.Data.Restore == "" {
		return nil, Refused("%s is not an installed extension with a data.restore hook, so it has no data to restore. Run sudo abox ext status %s to see it", args.ID, args.ID)
	}
	archives := engine.OwnArchives(dir, args.ID)
	res := &ExtRestored{ID: args.ID, Archives: append([]string{}, archives...)}
	if args.Archive == "" {
		return res, nil
	}
	if !slices.Contains(archives, args.Archive) {
		return nil, Refused("%s is not one of %s's archives in %s. Choose one ext.restore lists", args.Archive, args.ID, dir)
	}
	v, e, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	eng, err := extflow.Engine(ctx, e, v)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	// ExtRestore opens the archive with its .sha256 checked (backup.Open) under the apply lock
	done, err := eng.ExtRestore(args.ID, args.Archive, false)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: args.ID + "'s data were not restored: " + err.Error(), Err: err}
	}
	res.Restored, res.Before = done.From, done.Before
	return res, nil
}

// extDataAudit names the extension and, for a restore, whether an archive was chosen (never its path).
func extDataAudit(args any) map[string]any {
	out := map[string]any{}
	switch a := args.(type) {
	case ExtIDArgs:
		out["id"] = a.ID
	case ExtRestoreArgs:
		out["id"], out["archive"] = a.ID, a.Archive != ""
	default:
		return nil
	}
	if id, _ := out["id"].(string); !validExtID(id) {
		delete(out, "id")
	}
	return out
}
