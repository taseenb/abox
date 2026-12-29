package ext

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// `abox ext run` runs an extension's op, check or service from its folder on the author's machine, by the runner the
// box runs (authoring/runner/extmain.ts, the copy of runner/src/extmain.ts that scripts/dev/kit.mjs writes and
// TestTheClientCarriesTheRunner holds equal), under Node's permission model: the folder and a scratch folder read, the
// scratch folder written; no child process, worker or addon. From Node 25 the permission model also closes the network:
// a run whose op or service declares network gets --allow-net, as the box's sandbox opens it; any other run has none.
// An older Node's permission model does not cover the network (it refuses --allow-net), so there any local run may reach it.

const localRunner = "authoring/runner/extmain.ts"

// LocalRunnerFile: the runner's name in the scratch folder.
const LocalRunnerFile = "extmain.ts"

// LocalRunKinds: what ext run runs: an entry's op, check or service.
var LocalRunKinds = []string{KindOp, KindCheck, KindService}

// BoxNodeMajor: the major of the box's Node (box.Paths NodeVersion). An older local Node runs, with a warning.
const BoxNodeMajor = 26

// NetNodeMajor: the first Node whose permission model closes the network unless --allow-net is given.
const NetNodeMajor = 25

// LocalRunner: the runner's source, as the box runs it.
func LocalRunner() []byte {
	data, err := authoring.ReadFile(localRunner)
	if err != nil {
		panic(fmt.Sprintf("ext: the embedded runner %s: %v", localRunner, err))
	}
	return data
}

// LocalRunArgs: node's words running kind name from dir's entry by the runner in scratch: dir and scratch read,
// scratch written, the network only when net, nothing else (no --allow-child-process, --allow-worker or --allow-addons).
func LocalRunArgs(dir, scratch, kind, name, entry string, net bool) []string {
	args := []string{"--no-warnings", "--permission", "--allow-fs-read=" + dir, "--allow-fs-read=" + scratch, "--allow-fs-write=" + scratch}
	if net {
		args = append(args, "--allow-net")
	}
	return append(args, filepath.Join(scratch, LocalRunnerFile), kind, name, filepath.Join(dir, entry))
}

// LocalRunNetwork: m's op or service name declares the network (a check declares none).
func LocalRunNetwork(m *Manifest, kind, name string) bool {
	switch kind {
	case KindOp:
		return m.Ops[name].Network
	case KindService:
		return m.Services[name].Network
	}
	return false
}

// LocalRunEnv: what a local run gets beside sys.CleanEnvKeys: the extension's id and folder, its options as JSON (an
// op gets them in its request too), the scratch folder as TMPDIR (the one place it may write), and for a check
// ABOX_HOOK=check, as the box's doctor gives it.
func LocalRunEnv(id, dir, scratch, kind string, options map[string]any) ([]string, error) {
	if options == nil {
		options = map[string]any{}
	}
	data, err := json.Marshal(options)
	if err != nil {
		return nil, fmt.Errorf("extension %s: its options are not JSON: %w", id, err)
	}
	env := []string{"ABOX_EXT_ID=" + id, "ABOX_EXT_DIR=" + dir, OptionsEnv + "=" + string(data), "TMPDIR=" + scratch}
	if kind == KindCheck {
		env = append(env, HookRoleEnv+"=check")
	}
	return env, nil
}

// LocalRunDropped: what a local run never gets of the clean environment (sys.CleanEnvKeys keeps them for the box's own
// tools): the desktop session's bus and runtime folder, and sudo's user.
var LocalRunDropped = []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "SUDO_USER"}

// LocalRunLink: the first link under dir whose target is outside dir (as a path from dir), "" when none. The run reads
// the folder itself, and Node's permission model follows a link out of it, also one that the tree builder skips (a dot
// path, a git-ignored one), so a local run refuses it. A link inside the folder (node_modules' .bin) is kept.
func LocalRunLink(files sys.FS, dir string) (string, error) {
	found, seen := "", 0
	err := files.Walk(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if seen++; seen > localRunWalkMax {
			return fmt.Errorf("the folder holds more than %d entries", localRunWalkMax)
		}
		if d.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		to, err := files.Resolve(p)
		if rel, rerr := filepath.Rel(dir, to); err != nil || rerr != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			found, _ = filepath.Rel(dir, p)
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

const localRunWalkMax = 200_000

// LocalRunNode judges the local Node's version (process.versions.node): below 22.18, or a 23 below 23.6, it strips no
// types, so it is refused; below the box's 26 it runs, with the warning to say once. net: its permission model closes
// the network (NetNodeMajor), so a run that declares the network needs --allow-net.
func LocalRunNode(version string) (warning string, net bool, err error) {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	var major, minor int
	if _, err := fmt.Sscanf(v, "%d.%d", &major, &minor); err != nil {
		return "", false, fmt.Errorf("node gave %q as its version, which ext run cannot read", v)
	}
	need := ""
	switch {
	case major < 22 || major == 22 && minor < 18:
		need = "22.18"
	case major == 23 && minor < 6:
		need = "23.6"
	}
	if need != "" {
		return "", false, fmt.Errorf("this Node is %s, and ext run needs a Node that strips types (%s or newer). "+
			"Install a newer Node, then run ext run again", v, need)
	}
	net = major >= NetNodeMajor
	if major < BoxNodeMajor {
		return fmt.Sprintf("this Node is %s and the box runs %d: an API newer than %s fails here, not on the box", v, BoxNodeMajor, v), net, nil
	}
	return "", net, nil
}
