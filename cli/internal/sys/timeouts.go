package sys

import "time"

// The bounds of the commands abox runs. A captured command gets TimeoutCaptured when it names none; an interactive or
// streaming one (ssh, `journalctl -f`, an editor) gets no default, so the long ones name theirs.
const (
	TimeoutCaptured = 10 * time.Minute
	// TimeoutPackages: apt-get, npm, unpacking Node, rsync of the tool tree.
	TimeoutPackages = 30 * time.Minute
	// TimeoutImagePull: one `docker pull` (images of 2 GB).
	TimeoutImagePull = 30 * time.Minute
	// TimeoutHandOver: the upgrade's `bash lib/install.sh`, the whole new install.
	TimeoutHandOver = 60 * time.Minute
	// TimeoutSystemctl: a systemctl call that waits for no job (daemon-reload, enable, is-active, show).
	TimeoutSystemctl = 30 * time.Second
	// TimeoutSystemctlJob: past the longest start a manifest may declare (3600 s), so systemd's job timeout answers first.
	TimeoutSystemctlJob = 65 * time.Minute
	// TimeoutQuick: a local question (id, hostname, a version, an ssh control check).
	TimeoutQuick = 10 * time.Second
	// TimeoutProcessTable: ps and lsof.
	TimeoutProcessTable = 5 * time.Second
	// TimeoutOpener: the desktop's URL opener.
	TimeoutOpener = 15 * time.Second
	// TimeoutTool: a tool's own check (git ls-files, a harness's config check).
	TimeoutTool = time.Minute
	// TimeoutBuild: `go build` of the box's binary.
	TimeoutBuild = 10 * time.Minute
	// TimeoutDoctor: a whole `abox doctor` run by another command (its checks and probes are bounded).
	TimeoutDoctor = 30 * time.Minute
)

// CaptureLimit caps what a captured command's stdout and stderr each keep; past it the rest is dropped and Wait says so.
const CaptureLimit = 64 << 20
