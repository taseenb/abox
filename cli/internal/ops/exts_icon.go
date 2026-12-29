package ops

import (
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/ext"
)

// extListMax: the longest ext.list answer the web reads: every catalog entry carries its icon, up to 64 KiB each (about
// 87 KB of JSON), past the default 1 MiB with a dozen outside extensions.
const extListMax = 16 << 20

// extIcon: m's icon as the web draws it (ext.IconURL, a data URL: root reads every tree, so the answer carries it
// and no route serves a file); "" without one, or when its file cannot be read or breaks the rule.
func extIcon(d Deps, m *ext.Manifest) string {
	if m.Icon == "" {
		return ""
	}
	data, err := d.S.FS.ReadFileLimit(filepath.Join(m.Dir, filepath.FromSlash(m.Icon)), ext.IconMaxBytes)
	if err != nil {
		return ""
	}
	return ext.IconURL(data)
}
