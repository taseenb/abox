package ext

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/jsonx"
	"github.com/taseenb/abox/cli/internal/sys"
)

const StateKey = "extensions"

const (
	StatusInstalled = "installed"
	StatusFailed    = "failed"
)

type State map[string]Installed

const RecordVersion = 3

// Installed is one extension's record: its applied manifest and folder digest, started units' inputs, and its journal
// of every effect on the box. Declared, ByHook, Accounts, Folders, Plugins and Left are views of the journal. Global
// record kinds are written too, for uninstall's verify pass.
type Installed struct {
	V           int             `json:"v"`
	Origin      string          `json:"origin"`
	Version     string          `json:"version"`
	OptionsHash string          `json:"options_hash"`
	Status      string          `json:"status"`
	Digest      string          `json:"digest"`
	Manifest    json.RawMessage `json:"manifest,omitempty"`
	// Previous: the manifest held when an update began, until it completes: a retry reads what it declared, not what
	// the failed apply recorded.
	Previous json.RawMessage `json:"previous,omitempty"`
	// Inputs: each started system unit's inputs at its last start (text, digest, credentials' ciphertext); a difference
	// restarts it.
	Inputs  map[string]string `json:"inputs,omitempty"`
	Journal Journal           `json:"journal,omitempty"`
}

// Settled: the record is an ended apply's, not a failed one's.
func (i Installed) Settled() bool { return i.Status == StatusInstalled }

func (i Installed) Accounts() []string { return i.Journal.names(KindAccount, KindGroup) }

func (i Installed) Folders() []string { return i.Journal.names(KindFolder, KindRunDir) }

// Plugins: by name, the sha256 each harness plugin was unpacked from; another pin unpacks again.
func (i Installed) Plugins() map[string]string {
	var out map[string]string
	for _, e := range i.Journal {
		if e.Kind == KindPlugin && e.Data.SHA256 != "" && !e.Data.Left {
			if out == nil {
				out = map[string]string{}
			}
			out[e.Key] = e.Data.SHA256
		}
	}
	return out
}

// Left: data folders and credentials an update no longer declares, left on the box. A purge deletes them; declaring one
// again takes it back.
func (i Installed) Left() Resources {
	var r Resources
	for _, e := range i.Journal {
		switch {
		case !e.Data.Left:
		case e.Kind == KindDataDir:
			r.Dirs = Add(r.Dirs, e.Key)
		case e.Kind == KindCredential:
			r.Credentials = Add(r.Credentials, e.Key)
		}
	}
	return r
}

func (j Journal) names(kinds ...string) []string {
	out := []string{}
	for _, e := range j {
		if slices.Contains(kinds, e.Kind) && !e.Data.Left {
			out = Add(out, e.Key)
		}
	}
	return out
}

func (j Journal) resources() Resources {
	var r Resources
	for _, e := range j {
		if e.Data.Left {
			continue
		}
		switch e.Kind {
		case KindPackage:
			r.AddPackage(e.Key, e.Data.Provenance)
		case KindAptSource:
			r.AptSources = Add(r.AptSources, e.Key)
		case KindFile:
			r.Files = Add(r.Files, e.Key)
		case KindUnit:
			r.Units = Add(r.Units, e.Key)
		case KindUserUnit:
			r.UserUnits = Add(r.UserUnits, e.Key)
		case KindCredential:
			r.Credentials = Add(r.Credentials, e.Key)
		case KindDir:
			r.Dirs = Add(r.Dirs, e.Key)
		case KindAgents:
			a := &AgentsState{Path: slices.Clone(e.Data.Path), Env: maps.Clone(e.Data.Env)}
			if e.Key == DevKey {
				r.Dev = a
			} else {
				r.Agents = a
			}
		case KindSkill:
			r.Harness = addPiece(r.Harness, AnyHarness, "skill "+e.Key)
		case KindPlugin:
			// listed once its runtime is swapped in and its pin recorded
			if e.Data.SHA256 != "" {
				r.Harness = addPiece(r.Harness, e.Data.Harness, PluginPiece(e.Key))
			}
		}
	}
	return r
}

func (i Installed) Before() *Manifest {
	if len(i.Previous) > 0 {
		if m, err := i.parse(i.Previous); err == nil {
			return m
		}
	}
	return RecordedOr(i, nil)
}

// Purges: what only a purge deletes (data folders, images, credentials kept with data), in the order made.
func (i Installed) Purges() (dirs, images, creds []string) {
	for _, e := range i.Journal {
		switch {
		case e.Undo != UndoPurge:
		case e.Kind == KindDataDir:
			dirs = Add(dirs, e.Key)
		case e.Kind == KindImage:
			images = Add(images, e.Key)
		case e.Kind == KindCredential:
			creds = Add(creds, e.Key)
		}
	}
	return dirs, images, creds
}

// All: what the record holds, left entries aside.
func (i Installed) All() Resources { return i.Journal.resources() }

func (i Installed) RecordedManifest() (*Manifest, error) {
	if len(i.Manifest) == 0 {
		return nil, fmt.Errorf("the record keeps no manifest")
	}
	return i.parse(i.Manifest)
}

func (i Installed) parse(data json.RawMessage) (*Manifest, error) {
	m, err := Parse(withoutAliases(data), "")
	if err == nil && i.Journal.Has(KindCompose, "abox-"+m.ID) {
		m.Compose = ComposeFile
	}
	return m, err
}

// withoutAliases: a recorded manifest without the key `aliases` of its options and of its operations' arguments, for the
// update from 0.43.1: a record of that release can have them, and no manifest does now.
func withoutAliases(data json.RawMessage) json.RawMessage {
	var m map[string]any
	if !bytes.Contains(data, []byte(`"aliases"`)) || json.Unmarshal(data, &m) != nil {
		return data
	}
	drop := func(v any) {
		all, _ := v.(map[string]any)
		for _, one := range all {
			if o, ok := one.(map[string]any); ok {
				delete(o, "aliases")
			}
		}
	}
	drop(m["options"])
	ops, _ := m["ops"].(map[string]any)
	for _, op := range ops {
		if o, ok := op.(map[string]any); ok {
			drop(o["args"])
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return data
	}
	return out
}

func (m *Manifest) Canonical() (json.RawMessage, error) {
	return json.Marshal(m)
}

var digestLimits = sys.TreeLimits{Entries: 4096, Bytes: 64 << 20}

// TreeDigest: "sha256:" of the sorted lines `PATH NUL SHA256(content) LF` per regular file of the tree as the box
// stores it. Modes, empty folders and AppleDouble files are not in it; anything else but a file or folder is an error.
func TreeDigest(r Reader, dir string) (string, error) {
	entries, err := r.ReadTree(dir, digestLimits)
	if err != nil {
		return "", fmt.Errorf("cannot read %s: %w", dir, err)
	}
	files := map[string][]byte{}
	for _, e := range entries {
		switch {
		case e.Mode.IsDir(), AppleDouble(e.Name):
		case e.Mode.IsRegular() && e.Link == "":
			files[e.Name] = e.Data
		default:
			return "", fmt.Errorf("%s: %s is not a regular file", dir, e.Name)
		}
	}
	return DigestFiles(files), nil
}

func DigestFiles(files map[string][]byte) string {
	lines := make([]string, 0, len(files))
	for name, data := range files {
		sum := sha256.Sum256(data)
		lines = append(lines, name+"\x00"+hex.EncodeToString(sum[:])+"\n")
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

type Resources struct {
	Packages    []Package    `json:"packages,omitempty"`
	AptSources  []string     `json:"apt_sources,omitempty"` // the repository's key and source files the engine created
	Files       []string     `json:"files,omitempty"`
	Units       []string     `json:"units,omitempty"`
	UserUnits   []string     `json:"user_units,omitempty"`
	Credentials []string     `json:"credentials,omitempty"`
	Dirs        []string     `json:"dirs,omitempty"`
	Agents      *AgentsState `json:"agents,omitempty"`
	// Dev: agents.path and agents.env as the person's account resolves them (its home and uid).
	Dev *AgentsState `json:"dev,omitempty"`
	// Harness: what it gives the harnesses, by harness id (so a swap can say what the old one held): plugins under
	// their harness, skills under AnyHarness.
	Harness map[string][]string `json:"harness,omitempty"`
}

// AnyHarness: the Resources.Harness key for what any harness is given.
const AnyHarness = "*"

func addPiece(m map[string][]string, harness, piece string) map[string][]string {
	if m == nil {
		m = map[string][]string{}
	}
	l := Add(m[harness], piece)
	sort.Strings(l)
	m[harness] = l
	return m
}

// HarnessLines: harness pieces as plan lines, sorted: "skill NAME", "plugin NAME (HARNESS)".
func HarnessLines(m map[string][]string) []string {
	var out []string
	for h, l := range m {
		for _, p := range l {
			if h == AnyHarness || h == "" {
				out = append(out, p)
			} else {
				out = append(out, p+" ("+h+")")
			}
		}
	}
	sort.Strings(out)
	return out
}

func minusPieces(from, not map[string][]string) map[string][]string {
	var out map[string][]string
	for h, l := range from {
		for _, p := range l {
			if !slices.Contains(not[h], p) {
				out = addPiece(out, h, p)
			}
		}
	}
	return out
}

func (r Resources) IsZero() bool {
	return len(r.Packages)+len(r.AptSources)+len(r.Files)+len(r.Units)+len(r.UserUnits)+len(r.Credentials)+len(r.Dirs)+len(r.Harness) == 0 &&
		r.Agents == nil && r.Dev == nil
}

type Package struct {
	Name       string `json:"name"`
	Provenance string `json:"provenance"`
}

type AgentsState struct {
	Path []string          `json:"path,omitempty"`
	Env  map[string]string `json:"env,omitempty"`
}

// StateOf: the installed extensions' records (even a failed apply's), remnants aside.
func StateOf(in *box.Instance) (State, error) {
	all, err := readRecords(in)
	if err != nil {
		return nil, err
	}
	for id, inst := range all {
		if inst.Status == StatusRemoved {
			delete(all, id)
		}
	}
	return all, nil
}

// StatusRemoved: a remnant's status: what a removal leaves when the journal still holds what a purge deletes (purge and
// never entries, accounts kept with a package, namespace folders). ext purge replays it; a purge or new install ends
// it.
const StatusRemoved = "removed"

// KeptOf: the remnants of removed extensions.
func KeptOf(in *box.Instance) (State, error) {
	all, err := readRecords(in)
	if err != nil {
		return nil, err
	}
	kept := State{}
	for id, inst := range all {
		if inst.Status == StatusRemoved {
			kept[id] = inst
		}
	}
	return kept, nil
}

// SetRecords writes the installed records and remnants under StateKey (an installed record replaces its id's remnant).
func SetRecords(in *box.Instance, installed, kept State) error {
	all := State{}
	for id, inst := range kept {
		inst.Status = StatusRemoved
		all[id] = inst
	}
	maps.Copy(all, installed)
	if len(all) == 0 {
		in.Extensions = nil
		return nil
	}
	recs := map[string]json.RawMessage{}
	for id, inst := range all {
		data, err := json.Marshal(inst)
		if err != nil {
			return err
		}
		recs[id] = data
	}
	in.Extensions = recs
	return nil
}

func readRecords(in *box.Instance) (State, error) {
	raw := map[string]json.RawMessage{}
	for id, rec := range in.Extensions {
		var b bytes.Buffer
		if err := json.Compact(&b, rec); err != nil {
			return nil, fmt.Errorf("the instance manifest's %s: %v", StateKey, err)
		}
		raw[id] = b.Bytes()
	}
	s := State{}
	for _, id := range sortedKeys(raw) {
		var head struct {
			V int `json:"v"`
		}
		_ = json.Unmarshal(raw[id], &head)
		if head.V != RecordVersion {
			// a record of another version is refused, never read empty nor converted
			return nil, fmt.Errorf("the instance manifest's %s: the record of %s is version %d, and this abox reads version %d. "+
				"Remove the extension with the release that wrote it, or reinstall the box", StateKey, id, head.V, RecordVersion)
		}
		var inst Installed
		if err := jsonx.Strict(raw[id], &inst); err != nil {
			return nil, fmt.Errorf("the instance manifest's %s: the record of %s is unreadable (%v). "+
				"Use the release that wrote it, or reinstall the box", StateKey, id, err)
		}
		s[id] = inst
	}
	return s, nil
}

func (s State) IDs() []string { return sortedKeys(s) }

func (r *Resources) AddPackage(name, provenance string) {
	for _, p := range r.Packages {
		if p.Name == name {
			return
		}
	}
	r.Packages = append(r.Packages, Package{name, provenance})
}

func (r Resources) HasPackage(name string) bool {
	return slices.ContainsFunc(r.Packages, func(p Package) bool { return p.Name == name })
}

func Add(list []string, value string) []string {
	for _, v := range list {
		if v == value {
			return list
		}
	}
	return append(list, value)
}

func (s State) Agents() (path []string, env map[string]string) {
	return s.merged(func(r Resources) *AgentsState { return r.Agents })
}

// merged: every extension's PATH folders in order, and each variable as the first extension sets it.
func (s State) merged(of func(Resources) *AgentsState) (path []string, env map[string]string) {
	for _, id := range s.IDs() {
		a := of(s[id].All())
		if a == nil {
			continue
		}
		path = append(path, a.Path...)
		for k, v := range a.Env {
			if env == nil {
				env = map[string]string{}
			}
			if _, set := env[k]; !set {
				env[k] = v
			}
		}
	}
	return path, env
}
