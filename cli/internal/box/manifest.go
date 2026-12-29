package box

import "io/fs"

// ManifestRow is a directory abox owns, with owner, group and mode (the doctor checks, `--fix` applies).
type ManifestRow struct {
	Path  string
	Owner string
	Group string
	Mode  fs.FileMode
}

// ManifestRows are the service account's directories (plus the wired box's when phase2); a shared row comes twice.
func ManifestRows(p Paths, phase2 bool, logGroup string) []ManifestRow {
	rows := []ManifestRow{
		{p.Tree, "root", "root", 0o755},
		{p.Bin, "root", "root", 0o755},
		{p.Tree + "/runner", "root", "root", 0o755},
		{p.Tree + "/node", "root", "root", 0o755},

		{p.Etc, "root", "root", 0o755},
		{p.LogDir, "root", logGroup, 0o750},
		{p.StateDir, "root", "root", 0o755},

		{p.Home, p.User, p.Group, 0o750},
		{p.Home + "/workspace", p.User, p.Group, 0o750},
	}
	if !phase2 {
		return rows
	}
	return append(rows,
		ManifestRow{p.Systemd, "root", "root", 0o755},

		ManifestRow{p.Home + "/.config", "root", "root", 0o755},
		ManifestRow{p.Home + "/.local", p.User, p.Group, 0o755},
		ManifestRow{p.Home + "/.local/state", p.User, p.Group, 0o755},
		ManifestRow{AgentdStateDir(p), p.User, p.Group, 0o700},
		ManifestRow{AgentdStateFile(p, "logs"), p.User, p.Group, 0o700},
		ManifestRow{AgentdStateFile(p, "trails"), p.User, p.Group, 0o700},
		ManifestRow{AgentdStateFile(p, "web"), p.User, p.Group, 0o700},
		ManifestRow{p.Etc + "/web", "root", p.Group, 0o750},
		ManifestRow{p.Etc + "/web/grants", "root", p.Group, 0o750},
		ManifestRow{p.Tree + "/web", "root", "root", 0o755},
		ManifestRow{p.Home + "/.local/share", p.User, p.Group, 0o755},
		ManifestRow{p.Home + "/.local/share/abox", p.User, p.Group, 0o700},
		ManifestRow{p.Home + "/.cache", p.User, p.Group, 0o755},
		ManifestRow{p.Home + "/.config/systemd", p.User, p.Group, 0o755},
		ManifestRow{p.Home + "/.config/systemd/user", p.User, p.Group, 0o755},
		// the skills store: root's, outside the agents' home; their units see it at ~/.agents/skills
		ManifestRow{p.StateDir + "/skills", "root", "root", 0o755},
		ManifestRow{SkillsStore(p), "root", "root", 0o755},
	)
}
