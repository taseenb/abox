package diag

import (
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/sys"
)

// StatusSync: the box's side of `config sync` and `skills sync` as digests; Notice is the line a client made of them.
type StatusSync struct {
	Config string `json:"config"`
	// AdminDir: the box's harness's admin.dir, the admin tree's part of the config digest
	AdminDir string `json:"admin_dir,omitempty"`
	Skills   string `json:"skills"`
	// SkillsMissing: the admin's skills the store's manifest lists with no file on the box (skills.AdminDigest)
	SkillsMissing []string `json:"skills_missing,omitempty"`
	Notice        string   `json:"notice,omitempty"`
	// Owed: the syncs owed, as the client found them (Notice in parts)
	Owed []configsync.Owed `json:"owed,omitempty"`
}

// syncDigests: the box's side of both syncs, as a client's notice compares them ("" when a side cannot be read).
func syncDigests(fsys sys.FS, p box.Paths) *StatusSync {
	out := &StatusSync{AdminDir: apply.AdminDirOf(fsys, p)}
	out.Skills, out.SkillsMissing = skills.AdminDigest(fsys, p)
	if m, _, err := configsync.BoxTree(p, out.AdminDir).Read(fsys, false); err == nil {
		out.Config = m.Digest()
	}
	return out
}
