package box

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The harness set: box holds no harness's name. The harnesses are the trusted extensions (origin abox, the release
// tree's, never the outside catalog) that provide agent-harness@1; the default is extensions/install.json's
// harness.default. One source of trust: box reads no manifest itself; ext hands it, at its init, the loader of a
// release folder's validated trusted catalog, so a manifest that fails validation gives the set nothing.

// harnessLoader: a release folder's harness set (ext's, set at its init).
var harnessLoader struct {
	sync.Mutex
	load func(dir string) HarnessSet
}

// SetHarnessLoader sets the loader of a release folder's harness set (ext's init).
func SetHarnessLoader(load func(dir string) HarnessSet) {
	harnessLoader.Lock()
	harnessLoader.load = load
	harnessLoader.Unlock()
}

// harnessContract: the contract a harness provides (ext.HarnessContract; box sits below ext).
const harnessContract = "agent-harness@1"

// HarnessSet: a release's harnesses and its default.
type HarnessSet struct {
	IDs     []string
	Default string
	// Subscription: each harness's subscription provider (subscription.provider), when it has one.
	Subscription map[string]string
	// SkillsLink: each harness's skills_link (REL in the agents' home), when it has one.
	SkillsLink map[string]string
	// EnvPrefixes: each harness's env_prefixes (the variable prefixes it reads), when it has them.
	EnvPrefixes map[string][]string
	// Passwords: each harness's server password credential (ext.ServerPassword), when it serves one.
	Passwords map[string]string
	// ReservedHome: each harness's reserved_home (the agents' home paths it keeps), when it has them.
	ReservedHome map[string][]string
	// Prefs: each harness's session prefs (the person's files session.prefs writes), when it has them.
	Prefs map[string][]ReleasePref
	// RepoHostEnvPrefixes: the repo hosts' env_prefixes (provides.repo-host@1.env_prefixes), sorted, once each.
	RepoHostEnvPrefixes []string
}

// emptySets: when each key's set was last read empty (under harnessSets' lock); emptySetFor: how long that holds.
var emptySets = map[string]time.Time{}

const emptySetFor = 2 * time.Second

var harnessSets = struct {
	sync.Mutex
	m map[string]HarnessSet
}{m: map[string]HarnessSet{}}

// HarnessIDs: the release's harnesses, sorted: the tree's set, else (a bare client, which has no tree) the built-in
// table's, so a document names the same harness on the client as on the box.
func HarnessIDs() []string {
	if ids := Harnesses().IDs; len(ids) > 0 {
		return slices.Clone(ids)
	}
	return releaseIDs()
}

// releaseIDs: the built-in table's harness ids, sorted.
func releaseIDs() []string {
	var ids []string
	for _, h := range ReleaseHarnesses {
		ids = append(ids, h.ID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// NoHarnessModel: the refusal of a model on a box with no harness, whose option the model is: it names the
// release's harnesses to add first.
func NoHarnessModel() error {
	adds := make([]string, 0, len(HarnessIDs()))
	for _, id := range HarnessIDs() {
		adds = append(adds, "sudo abox ext add "+id)
	}
	return fmt.Errorf("This box has no harness, so no model can be set. Run %s to add one first", strings.Join(adds, " or "))
}

// DefaultHarness: the release's install default, install.json's harness.default ("" when the release says none); the
// configuration's default harness is its root harness (Config.Harness).
func DefaultHarness() string { return Harnesses().Default }

// SubscriptionOf: the provider whose own sign-in harness id can run on, "" none.
func (s HarnessSet) SubscriptionOf(id string) string { return s.Subscription[id] }

// PasswordOf: harness id's server password credential, "" none.
func (s HarnessSet) PasswordOf(id string) string { return s.Passwords[id] }

// SkillsLinkOf: where harness id links the skills store in the agents' home (skills_link), "" none.
func (s HarnessSet) SkillsLinkOf(id string) string { return s.SkillsLink[id] }

// SkillsLinksOf: the skills links of every harness cfg holds (its default's first, then by id), each once.
func (s HarnessSet) SkillsLinksOf(cfg *Config) []string {
	var out []string
	for _, id := range append([]string{cfg.Harness}, HarnessIDs()...) {
		if rel := s.SkillsLink[id]; rel != "" && (id == cfg.Harness || cfg.Extension(id) != nil) && !slices.Contains(out, rel) {
			out = append(out, rel)
		}
	}
	return out
}

// SessionPrefs: the files session.prefs writes, sorted by path: the set's harnesses' session prefs (the box's installed
// manifests), or the client's release table's when the set is empty (no tree to read).
func (s HarnessSet) SessionPrefs() []ReleasePref {
	if len(s.IDs) == 0 {
		return ReleasePrefs()
	}
	var out []ReleasePref
	for _, p := range s.Prefs {
		out = append(out, p...)
	}
	return sortedPrefs(out)
}

// HarnessEnvPrefixes: every release harness's env_prefixes, sorted, once each.
func HarnessEnvPrefixes() []string {
	set := Harnesses()
	if len(set.IDs) == 0 {
		return slices.Clone(ReleaseEnvPrefixes)
	}
	var out []string
	for _, p := range set.EnvPrefixes {
		out = append(out, p...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// HarnessEnvKeys: the secrets catalog's key names under a harness's env_prefixes, sorted.
func HarnessEnvKeys() []string {
	prefixes := HarnessEnvPrefixes()
	var out []string
	for _, s := range SecretServices() {
		for _, n := range s.Names {
			if slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(n, p) }) {
				out = append(out, n)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ReleaseHarness: what the client knows of a release harness by its alias, built into the binary: a bare client has no
// release tree to read the manifests from, so release-harnesses.json is generated from them (ext's
// TestTheReleaseHarnessTableIsTheManifests, ABOX_GOLDEN_UPDATE=1 rewrites it). ID:
// the harness's id; Name: the product the person's session opens, as help names it (the manifest's name, or the program
// its description says it drives); Admin: it declares an admin tree (abox WORD files, new, edit, remove); Subscription:
// it runs on its provider's own sign-in, so the person signs a session in with /login inside it; Prefs: its session
// block's prefs, the person's files the client carries to the box (session.prefs).
type ReleaseHarness struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Admin        bool          `json:"admin,omitempty"`
	Subscription bool          `json:"subscription,omitempty"`
	Prefs        []ReleasePref `json:"prefs,omitempty"`
}

// ReleasePref: a file of the person's the client carries (the session block's prefs): Path, REL in the home (under
// .config/, the client reads it in $XDG_CONFIG_HOME when that is set); Max, its most bytes; JSON, it must hold JSON.
type ReleasePref struct {
	Path string `json:"path"`
	Max  int    `json:"max"`
	JSON bool   `json:"json,omitempty"`
}

// ReleaseTable: release-harnesses.json, the client's harness table generated from extensions/*/extension.json.
type ReleaseTable struct {
	Harnesses   map[string]ReleaseHarness `json:"harnesses"`
	EnvPrefixes []string                  `json:"env_prefixes"`
}

//go:embed release-harnesses.json
var releaseTableJSON []byte

var releaseTable = func() ReleaseTable {
	var t ReleaseTable
	if err := json.Unmarshal(releaseTableJSON, &t); err != nil || len(t.Harnesses) == 0 {
		panic("box: release-harnesses.json is not the harness table: " + fmt.Sprint(err))
	}
	return t
}()

// ReleaseHarnesses: the release's harnesses by alias (release-harnesses.json's).
var ReleaseHarnesses = releaseTable.Harnesses

// ReleasePrefs: every release harness's prefs, sorted by path (the client carries only these).
func ReleasePrefs() []ReleasePref {
	var out []ReleasePref
	for _, h := range ReleaseHarnesses {
		out = append(out, h.Prefs...)
	}
	return sortedPrefs(out)
}

func sortedPrefs(out []ReleasePref) []ReleasePref {
	slices.SortFunc(out, func(a, b ReleasePref) int { return strings.Compare(a.Path, b.Path) })
	return slices.CompactFunc(out, func(a, b ReleasePref) bool { return a.Path == b.Path })
}

// ReleaseAliases: the harness's id by its alias (ReleaseHarnesses').
var ReleaseAliases = func() map[string]string {
	out := map[string]string{}
	for alias, h := range ReleaseHarnesses {
		out[alias] = h.ID
	}
	return out
}()

// ReleaseEnvPrefixes: the harnesses' env_prefixes (release-harnesses.json's), so a bare client refuses a provider
// variable or repository value under one as the box does; HarnessEnvPrefixes answers it when no set can be read.
var ReleaseEnvPrefixes = releaseTable.EnvPrefixes

// SigninStatusVerb: the verb that shows harness id's own sign-in status: `ALIAS status` (its alias's), else
// `harness status ID` (its overview) for a harness with no alias.
func SigninStatusVerb(id string) string {
	for alias, h := range ReleaseHarnesses {
		if h.ID == id {
			return alias + " status"
		}
	}
	return "harness status " + id
}

// IsHarnessAlias: word is a release harness's alias (the client forwards only such a word to the box).
func IsHarnessAlias(word string) bool { _, ok := ReleaseAliases[word]; return ok }

// IsHarness: id is one of the release's harnesses (HarnessIDs').
func IsHarness(id string) bool { return slices.Contains(HarnessIDs(), id) }

// HarnessWord: the harness a person's word names, by its id or its alias; false for a word that names none of the
// release's harnesses.
func HarnessWord(word string) (string, bool) {
	if id, ok := ReleaseAliases[word]; ok {
		word = id
	}
	return word, IsHarness(word)
}

// Harnesses: the release's harness set, read from its tree's validated trusted catalog once per tree; empty with no
// tree (a bare client, or an install before it copies the release). A caller that reads several of its facts takes it
// once and passes it on.
func Harnesses() HarnessSet {
	harnessLoader.Lock()
	load := harnessLoader.load
	harnessLoader.Unlock()
	if load == nil {
		return HarnessSet{}
	}
	dirs := releaseDirs()
	key := strings.Join(dirs, "\n")
	harnessSets.Lock()
	defer harnessSets.Unlock()
	if s, ok := harnessSets.m[key]; ok {
		return s
	}
	// an empty set (an install, before it copies the release) is kept emptySetFor only: the tree may appear
	if e, ok := emptySets[key]; ok && time.Since(e) < emptySetFor {
		return HarnessSet{}
	}
	var s HarnessSet
	for _, dir := range dirs {
		if s = load(dir); len(s.IDs) > 0 {
			break
		}
	}
	if len(s.IDs) > 0 {
		harnessSets.m[key] = s
	} else {
		emptySets[key] = time.Now()
	}
	return s
}

// releaseDirs: where the release's extensions are, in order: the box package's own tests' (none in a build), the
// running binary's own release tree (the installer and the upgrade run from the new release), the box's tree, and in
// the test build the repository's. The tests' come first: on a box, its own tree must not answer for them.
func releaseDirs() []string {
	dirs := slices.Clone(extraReleaseDirs)
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Join(filepath.Dir(filepath.Dir(exe)), "extensions"))
	}
	dirs = append(dirs, filepath.Join(treeDir(), "extensions"))
	if testhooks.On {
		if repo := repoExtensions(); repo != "" {
			dirs = append(dirs, repo)
		}
	}
	return dirs
}

// extraReleaseDirs: the box package's own tests' (built with and without the test build's tag).
var extraReleaseDirs []string

// treeDir: the release tree (Paths.Tree, the test build's overrides included).
func treeDir() string {
	p, err := PathsFromEnv(os.Getenv, nil)
	if err != nil {
		return "/opt/abox"
	}
	return p.Tree
}

// repoExtensions: the repository's extensions folder (the test build only; a -trimpath build has none).
func repoExtensions() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok || !filepath.IsAbs(file) {
		return ""
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "extensions")
}
