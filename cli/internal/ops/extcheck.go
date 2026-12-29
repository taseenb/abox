package ops

import (
	"cmp"
	"context"
	"slices"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/sys"
)

// StepCheck is ext.update's check: each outside extension on a version tag (or the one named) has its remote's tags
// read and the newest recorded in its source. A step of ext.update, not a read operation: it writes that root-only
// record, and reads the remote as the update does (on the box, root).
const StepCheck = "check"

type ExtUpdateCheck struct {
	Extensions []extflow.Checked `json:"extensions"`
}

func onVersionTag(m *ext.Manifest) bool {
	return m != nil && m.Origin == ext.OriginOutside && m.Source != nil && m.Source.Kind == "git" && ext.TagVersion(m.Source.Ref) != ""
}

func extCheck(ctx context.Context, d Deps, args ExtUpdateArgs) (*ExtUpdateCheck, error) {
	if args.Ref != "" || args.Digest != "" || args.Back || len(args.Set) > 0 {
		return nil, BadRequest("step check takes an id only")
	}
	v, _, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	ids := v.Cat.IDs()
	if args.ID != "" {
		m, err := v.Updatable(args.ID)
		if err != nil {
			return nil, repoError(err)
		}
		if !onVersionTag(m) {
			return nil, Refused("%s is not on a version tag of a git repository, so there is no newer tag to look for. Run sudo abox ext update %s to fetch it again", args.ID, args.ID)
		}
		ids = []string{args.ID}
	}
	out := &ExtUpdateCheck{Extensions: []extflow.Checked{}}
	for _, id := range ids {
		m := v.Cat[id]
		if !onVersionTag(m) {
			continue
		}
		src := m.Source
		c := extflow.Checked{ID: id, Version: m.Version, Tag: src.Ref}
		if tags, err := exttree.Tags(ctx, d.S, src.Location, ""); err != nil {
			c.Problem = err.Error()
		} else if c.Latest = cmp.Or(ext.NewerTag(src.Ref, tags), src.Ref); c.Latest != src.Ref {
			c.Newer = ext.TagVersion(c.Latest)
		}
		out.Extensions = append(out.Extensions, c)
	}
	if err := recordChecked(ctx, d, out.Extensions); err != nil {
		return nil, err
	}
	return out, nil
}

// recordChecked writes each check's latest into its source record under the apply lock an update's swap holds (the
// tags are read before it, off the lock): RecordLatest reads the record again under it, so an update that replaced the
// tree meanwhile keeps its new record (its digest) and gains only latest.
func recordChecked(ctx context.Context, d Deps, checked []extflow.Checked) error {
	if !slices.ContainsFunc(checked, func(c extflow.Checked) bool { return c.Problem == "" }) {
		return nil
	}
	lock, err := sys.AcquireApplyLock(ctx, d.P.Etc, d.S.Getenv, engine.ApplyLockWait)
	if err != nil {
		return Conflict("%v", err)
	}
	defer lock.Release()
	for i, c := range checked {
		if c.Problem != "" {
			continue
		}
		if err := extflow.RecordLatest(d.S.FS, box.OutsideCatalog(d.P), c.ID, c.Latest, d.S.Now()); err != nil {
			checked[i].Latest, checked[i].Newer, checked[i].Problem = "", "", err.Error()
		}
	}
	return nil
}
