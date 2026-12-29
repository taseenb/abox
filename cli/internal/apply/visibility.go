package apply

import (
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// KnownVisibility is the box's cache of repository visibility: slug (lower case) to public or private.
func KnownVisibility(files sys.FS, p box.Paths) map[string]string {
	data, err := files.ReadFileLimit(box.RepoVisibilityFile(p), 1<<20)
	if err != nil {
		return map[string]string{}
	}
	return box.ReadVisibility(data)
}

func (b *Box) RecordVisibility(found map[string]string) error {
	if len(found) == 0 {
		return nil
	}
	path := box.RepoVisibilityFile(b.P)
	old, _ := b.S.FS.ReadFileLimit(path, 1<<20)
	return b.WriteRoot(path, box.MergeVisibility(old, found, b.now()), 0o644)
}

func (b *Box) visibilityOf(src []byte) *PlanVisibility {
	doc, err := box.ParseDoc(src)
	if err != nil {
		return nil
	}
	public, private := box.VisibilityMix(box.ConfigFrom(doc).EnabledRepoSlugs(), KnownVisibility(b.S.FS, b.P))
	if len(public) > 0 && len(private) > 0 {
		return &PlanVisibility{Public: public, Private: private}
	}
	return nil
}
