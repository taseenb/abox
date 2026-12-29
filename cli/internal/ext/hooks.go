package ext

import (
	"bytes"
	"encoding/json"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// A hook is a TypeScript or JavaScript file the box's Node runs (types stripped, no build), or an executable script
// with a #! line. node is not on the system PATH, so the engine runs Node itself.

var nodeHookExts = []string{".ts", ".mjs", ".js"}

func NodeHook(rel string) bool { return slices.Contains(nodeHookExts, path.Ext(rel)) }

// NodeBin is the box's Node under its tree.
func NodeBin(tree string) string { return filepath.Join(tree, "node", "current", "bin", "node") }

// HookArgv: the hook at rel's command line.
func HookArgv(tree, dir, rel string, args ...string) []string {
	file := filepath.Join(dir, filepath.FromSlash(rel))
	if NodeHook(rel) {
		return append([]string{NodeBin(tree), file}, args...)
	}
	return append([]string{file}, args...)
}

// HookEnv: what a hook gets besides PATH: id, folder, options (JSON), role, agents' account, architecture; images,
// models (never a key), Compose project and file when it has them; a harness's sealed key names.
type HookEnv struct {
	ID, Dir, Options, Role      string
	AgentsUser, AgentsUID, Home string
	Arch                        string
	Images                      string
	Models                      string
	// Provides: ABOX_PROVIDE_SLUG=PATH per provided contract.
	Provides []string
	// Compose and ComposeFile: COMPOSE_PROJECT_NAME (ABOX_BRIDGE with it) and COMPOSE_FILE; "" without a Compose file.
	Compose, ComposeFile string
	// Harness: the extension is a harness (an agents' provider): SealedKeys go as ABOX_SEALED_KEYS, even when none is.
	Harness bool
	// SealedKeys: the names of the harness's provider keys that are sealed (provider_<id>), never a value. A check
	// tells an API-key box from a sign-in by them.
	SealedKeys []string
}

// SealedKeysEnv: the harness's sealed provider keys, comma-separated names.
const SealedKeysEnv = "ABOX_SEALED_KEYS"

// OptionsEnv: the extension's options as JSON, which a hook, a check and the runner's service get.
const OptionsEnv = "ABOX_EXT_OPTIONS"

// HookRoleEnv: ABOX_HOOK (backup, restore; check).
const HookRoleEnv = "ABOX_HOOK"

func (h HookEnv) List() []string {
	out := []string{"ABOX_EXT_ID=" + h.ID, "ABOX_EXT_DIR=" + h.Dir, OptionsEnv + "=" + h.Options, HookRoleEnv + "=" + h.Role,
		"ABOX_AGENTS_USER=" + h.AgentsUser, "ABOX_AGENTS_UID=" + h.AgentsUID, "ABOX_AGENTS_HOME=" + h.Home,
		"ABOX_ARCH=" + h.Arch}
	if h.Images != "" {
		out = append(out, "ABOX_EXT_IMAGES="+h.Images)
	}
	if h.Models != "" {
		out = append(out, "ABOX_EXT_MODELS="+h.Models)
	}
	if h.Compose != "" {
		out = append(out, ComposeProjectEnv+"="+h.Compose, BridgeEnv+"="+Bridge(h.ID))
	}
	if h.ComposeFile != "" {
		out = append(out, ComposeFileEnv+"="+h.ComposeFile)
	}
	if h.Harness {
		keys := slices.Clone(h.SealedKeys)
		slices.Sort(keys)
		out = append(out, SealedKeysEnv+"="+strings.Join(keys, ","))
	}
	return append(out, h.Provides...)
}

// ImagesEnv: ABOX_EXT_IMAGES for m (NAME: REF), "" when none.
func ImagesEnv(m *Manifest) string {
	images := m.Images()
	if len(images) == 0 {
		return ""
	}
	data, err := json.Marshal(images)
	if err != nil {
		return ""
	}
	return string(data)
}

// checkHooks: a hook Node does not run must be a script whose #! line does not name node, and abox's own must be
// executable.
func (m *Manifest) checkHooks(r Reader) []string {
	p := problems{prefix: m.ID}
	for _, rel := range m.Executables() {
		if !cleanRelative(rel) || NodeHook(rel) {
			continue
		}
		file := filepath.Join(m.Dir, filepath.FromSlash(rel))
		data, err := r.ReadFile(file)
		if err != nil {
			continue // Check said it is missing
		}
		line, _, _ := bytes.Cut(data, []byte("\n"))
		switch {
		case !bytes.HasPrefix(line, []byte("#!")):
			p.add("%s: a hook is NAME.ts, NAME.mjs or NAME.js (run by the box's Node) or a script with a #! line", rel)
			continue
		case slices.ContainsFunc(strings.Fields(string(line[2:])), func(w string) bool {
			return path.Base(w) == "node" || path.Base(w) == "nodejs"
		}):
			stem := strings.TrimSuffix(rel, path.Ext(rel))
			p.add("%s: its #! line names node, which is not on the box's PATH. Rename the file to %s.ts or %s.js so that abox runs it with the box's Node", rel, stem, stem)
			continue
		}
		if m.Origin == OriginAbox {
			if info, err := r.Lstat(file); err == nil && info.Mode().Perm()&0o111 == 0 {
				p.add("%s is not executable", rel)
			}
		}
	}
	return p.list
}
