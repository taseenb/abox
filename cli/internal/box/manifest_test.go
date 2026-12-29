package box

import (
	"reflect"
	"testing"
)

func TestTheOwnershipManifestRows(t *testing.T) {
	p := Paths{
		Root:     "/r",
		User:     "abox",
		Group:    "abox",
		Home:     "/r/home/abox",
		Tree:     "/r/opt/abox",
		Bin:      "/r/opt/abox/bin",
		Etc:      "/r/etc/abox",
		Systemd:  "/r/etc/systemd/system",
		LogDir:   "/r/var/log/abox",
		StateDir: "/r/var/lib/abox",
	}
	foundation := []ManifestRow{
		{p.Tree, "root", "root", 0o755},
		{p.Bin, "root", "root", 0o755},
		{p.Tree + "/runner", "root", "root", 0o755},
		{p.Tree + "/node", "root", "root", 0o755},
		{p.Etc, "root", "root", 0o755},
		{p.LogDir, "root", "adm", 0o750},
		{p.StateDir, "root", "root", 0o755},
		{p.Home, "abox", "abox", 0o750},
		{p.Home + "/workspace", "abox", "abox", 0o750},
	}
	if got := ManifestRows(p, false, "adm"); !reflect.DeepEqual(got, foundation) {
		t.Errorf("foundation rows:\n got %+v\nwant %+v", got, foundation)
	}
	phase2 := append(append([]ManifestRow{}, foundation...),
		ManifestRow{p.Systemd, "root", "root", 0o755},
		ManifestRow{p.Home + "/.config", "root", "root", 0o755},
		ManifestRow{p.Home + "/.local", "abox", "abox", 0o755},
		ManifestRow{p.Home + "/.local/state", "abox", "abox", 0o755},
		ManifestRow{p.Home + "/.local/state/abox", "abox", "abox", 0o700},
		ManifestRow{p.Home + "/.local/state/abox/logs", "abox", "abox", 0o700},
		ManifestRow{p.Home + "/.local/state/abox/trails", "abox", "abox", 0o700},
		ManifestRow{p.Home + "/.local/state/abox/web", "abox", "abox", 0o700},
		ManifestRow{p.Etc + "/web", "root", "abox", 0o750},
		ManifestRow{p.Etc + "/web/grants", "root", "abox", 0o750},
		ManifestRow{p.Tree + "/web", "root", "root", 0o755},
		ManifestRow{p.Home + "/.local/share", "abox", "abox", 0o755},
		ManifestRow{p.Home + "/.local/share/abox", "abox", "abox", 0o700},
		ManifestRow{p.Home + "/.cache", "abox", "abox", 0o755},
		ManifestRow{p.Home + "/.config/systemd", "abox", "abox", 0o755},
		ManifestRow{p.Home + "/.config/systemd/user", "abox", "abox", 0o755},
		// the skills store, root's outside the agents' home (bound read-only into their units)
		ManifestRow{p.StateDir + "/skills", "root", "root", 0o755},
		ManifestRow{p.StateDir + "/skills/store", "root", "root", 0o755},
	)
	if got := ManifestRows(p, true, "adm"); !reflect.DeepEqual(got, phase2) {
		t.Errorf("phase 2 rows:\n got %+v\nwant %+v", got, phase2)
	}
	if got := ManifestRows(p, false, "root")[6].Group; got != "root" {
		t.Errorf("the log group follows the host: %q", got)
	}
}
