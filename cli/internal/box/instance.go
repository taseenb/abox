package box

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/jsonx"
)

const InstanceSchema = "abox/instance@1"

// Instance is the instance manifest (/etc/abox/instance.json), fields in written order; ext decodes its own parts.
type Instance struct {
	Schema        string                     `json:"schema"`
	SchemaVersion int                        `json:"schema_version"`
	InstallID     string                     `json:"install_id,omitempty"`
	CreatedAt     string                     `json:"created_at,omitempty"`
	UpdatedAt     string                     `json:"updated_at,omitempty"`
	Admin         InstanceAdmin              `json:"admin,omitzero"`
	Account       InstanceAccount            `json:"account,omitzero"`
	AgentAccount  InstanceAccount            `json:"agent_account,omitzero"`
	DevAccount    InstanceAccount            `json:"dev_account,omitzero"`
	WebAccount    InstanceAccount            `json:"web_account,omitzero"`
	Paths         []InstancePath             `json:"paths"`
	Files         []InstanceFileRecord       `json:"files"`
	AdminFiles    []InstancePath             `json:"admin_files"`
	Units         []string                   `json:"units"`
	Secrets       InstanceSecrets            `json:"secrets"`
	Web           *InstanceWeb               `json:"web,omitempty"`
	ServiceReset  json.RawMessage            `json:"service_reset,omitempty"` // for the update from 0.43.1, whose manifests hold it
	Packages      []InstancePackage          `json:"packages"`
	AptSources    []InstanceAptSource        `json:"apt_sources"`
	RepoSecrets   []RepoSecret               `json:"repo_secrets,omitempty"`
	DefaultsAdded []string                   `json:"defaults_added,omitempty"`
	Upgrades      []InstanceUpgrade          `json:"upgrades,omitempty"`
	Extensions    map[string]json.RawMessage `json:"extensions,omitempty"`
	JournalN      int64                      `json:"journal_n,omitempty"`
	Core          json.RawMessage            `json:"core,omitempty"`
}

type InstanceAccount struct {
	Name   string `json:"name"`
	UID    uint32 `json:"uid"`
	Group  string `json:"group"`
	Home   string `json:"home"`
	Marker string `json:"marker"`
}

type InstanceAdmin struct {
	Name string `json:"name"`
	Home string `json:"home"`
}

// InstancePath is a recorded folder (paths) or an admin's file (admin_files).
type InstancePath struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Provenance string `json:"provenance"`
}

// InstanceFileRecord is a recorded file; Target is a link's (null otherwise).
type InstanceFileRecord struct {
	Path       string  `json:"path"`
	Kind       string  `json:"kind"`
	Target     *string `json:"target"`
	Provenance string  `json:"provenance"`
}

// InstanceSecrets: the credentials' key mode (null until one is chosen) and the credentials abox made.
type InstanceSecrets struct {
	Key   *string          `json:"key"`
	Items []InstanceSecret `json:"items"`
}

type InstanceSecret struct {
	Name       string `json:"name"`
	File       string `json:"file"`
	Provenance string `json:"provenance"`
}

type InstanceWeb struct {
	Enabled bool `json:"enabled"`
}

type InstancePackage struct {
	Name       string `json:"name"`
	Provenance string `json:"provenance"`
}

type InstanceAptSource struct {
	Path       string `json:"path"`
	Provenance string `json:"provenance"`
}

type InstanceUpgrade struct {
	At       string `json:"at"`
	From     string `json:"from"`
	To       string `json:"to"`
	Snapshot string `json:"snapshot"`
	Status   string `json:"status"`
}

// ReadInstance decodes the manifest strictly: an unknown, repeated or miscased key, a wrong type or trailing data is
// an error naming the key, never a field read as empty (uninstall trusts this file).
func ReadInstance(data []byte) (*Instance, error) {
	if t := bytes.TrimLeft(data, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return nil, errors.New("not a JSON object")
	}
	var in Instance
	if err := jsonx.Strict(data, &in); err != nil {
		return nil, instanceError(err)
	}
	return &in, nil
}

// Marshal is the manifest's bytes: two-space indent, no HTML escapes, one trailing newline, lists empty never null.
func (in *Instance) Marshal() ([]byte, error) {
	out := *in
	for _, l := range []any{&out.Paths, &out.Files, &out.AdminFiles, &out.Units, &out.Secrets.Items, &out.Packages, &out.AptSources} {
		if v := reflect.ValueOf(l).Elem(); v.IsNil() {
			v.Set(reflect.MakeSlice(v.Type(), 0, 0))
		}
	}
	return marshalIndented(out)
}

// instanceError names the key a strict decode failed on.
func instanceError(err error) error {
	var typ *json.UnmarshalTypeError
	var syn *json.SyntaxError
	switch {
	case errors.As(err, &typ):
		key := typ.Field
		if key == "" {
			key = "the manifest"
		}
		kind := jsonKind(typ.Type)
		if n, isNumber := strings.CutPrefix(typ.Value, "number "); isNumber && kind == "a number" {
			if strings.ContainsAny(n, ".eE") {
				return fmt.Errorf("%s: %s is not a whole number", key, n)
			}
			return fmt.Errorf("%s: %s is out of range", key, n)
		}
		return fmt.Errorf("%s: not %s", key, kind)
	case errors.As(err, &syn):
		return fmt.Errorf("not JSON: %v", err)
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return fmt.Errorf("unknown key %s", strings.TrimPrefix(err.Error(), "json: unknown field "))
	}
	return err
}

func jsonKind(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "true or false"
	case reflect.Slice, reflect.Array:
		return "a list"
	case reflect.Map, reflect.Struct:
		return "an object"
	}
	return "a number"
}

func (in Instance) Valid() bool {
	return in.Schema == InstanceSchema && in.SchemaVersion == 1
}

type fileReader interface {
	ReadFile(path string) ([]byte, error)
}

// LoadInstance reads and strictly decodes the manifest at path (a missing file is fs.ErrNotExist).
func LoadInstance(files fileReader, path string) (*Instance, error) {
	data, err := files.ReadFile(path)
	if err != nil {
		return nil, err
	}
	in, err := ReadInstance(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return in, nil
}

// ValidInstance is the manifest at path when it reads and is a valid abox/instance@1, else nil.
func ValidInstance(files fileReader, path string) *Instance {
	if in, err := LoadInstance(files, path); err == nil && in.Valid() {
		return in
	}
	return nil
}

// SealedNames: the credentials the manifest records as sealed, in its order.
func (in Instance) SealedNames() []string {
	var names []string
	for _, item := range in.Secrets.Items {
		names = append(names, item.Name)
	}
	return names
}

// Sealed: what has_cred asks when the credential store exists but cannot be searched (an unprivileged reader).
func (in Instance) Sealed(name string) bool {
	return slices.Contains(in.SealedNames(), name)
}

// WebEnabled is on unless web.enabled is false (a recorded false is not read as absent).
func (in Instance) WebEnabled() bool {
	return in.Web == nil || in.Web.Enabled
}

// The writers: typed edits of the manifest, written by sys.InstanceFile.

var installID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidInstallID: an install id as abox makes it (a lower-case UUID).
func ValidInstallID(id string) bool { return installID.MatchString(id) }

// Init sets the manifest of an install by admin: schema, id, times and admin; created_at and other records stay.
func (in *Instance) Init(id, at, admin, home string) {
	in.Schema, in.SchemaVersion, in.InstallID = InstanceSchema, 1, id
	in.CreatedAt = cmp.Or(in.CreatedAt, at)
	in.UpdatedAt = at
	in.Admin = InstanceAdmin{Name: admin, Home: home}
}

// RecordDefault records that the default extension id was added to the box's configuration once (defaults_added).
func (in *Instance) RecordDefault(id, at string) {
	in.DefaultsAdded = sortedOnce(append(in.DefaultsAdded, id))
	in.UpdatedAt = at
}

// NewInstanceAccount: an account's record; uid is the number id prints.
func NewInstanceAccount(name, uid, group, home, marker string) (InstanceAccount, error) {
	n, err := strconv.ParseUint(uid, 10, 32)
	if err != nil {
		return InstanceAccount{}, fmt.Errorf("the account's uid %q is not a number", uid)
	}
	return InstanceAccount{Name: name, UID: uint32(n), Group: group, Home: home, Marker: marker}, nil
}

// RecordUpgrade records an upgrade that went well; the last three stay.
func (in *Instance) RecordUpgrade(at, from, to, dir string) {
	in.Upgrades = append(in.Upgrades, InstanceUpgrade{At: at, From: from, To: to, Snapshot: dir, Status: "ok"})
	if len(in.Upgrades) > 3 {
		in.Upgrades = slices.Clone(in.Upgrades[len(in.Upgrades)-3:])
	}
	in.UpdatedAt = at
}

// AddPath records a folder abox made (Finalize keeps one record per path).
func (in *Instance) AddPath(path, kind string) {
	in.Paths = append(in.Paths, InstancePath{Path: path, Kind: kind, Provenance: ProvenanceCreated})
}

// RemovePath drops the records of path.
func (in *Instance) RemovePath(path string) {
	in.Paths = slices.DeleteFunc(in.Paths, func(p InstancePath) bool { return p.Path == path })
}

// AddFile records a file abox made (target: a link's, "" for none); a path already recorded keeps its record.
func (in *Instance) AddFile(path, kind, target string) {
	if slices.ContainsFunc(in.Files, func(f InstanceFileRecord) bool { return f.Path == path }) {
		return
	}
	rec := InstanceFileRecord{Path: path, Kind: kind, Provenance: ProvenanceCreated}
	if target != "" {
		rec.Target = &target
	}
	in.Files = append(in.Files, rec)
}

// RemoveFile drops the records of path (a stale record would read as drift and as uninstall work).
func (in *Instance) RemoveFile(path string) {
	in.Files = slices.DeleteFunc(in.Files, func(f InstanceFileRecord) bool { return f.Path == path })
}

// AddAdminFile records a file abox made in the admin's home.
func (in *Instance) AddAdminFile(path, kind string) {
	in.AdminFiles = append(in.AdminFiles, InstancePath{Path: path, Kind: kind, Provenance: ProvenanceCreated})
}

// AddUnit records a unit once, the units sorted.
func (in *Instance) AddUnit(unit string) {
	in.Units = sortedOnce(append(in.Units, unit))
}

func (in *Instance) RemoveUnit(unit string) {
	in.Units = slices.DeleteFunc(in.Units, func(u string) bool { return u == unit })
}

func (in *Instance) AddPackage(name, provenance string) {
	in.Packages = append(in.Packages, InstancePackage{Name: name, Provenance: provenance})
}

func (in *Instance) RemovePackage(name string) {
	in.Packages = slices.DeleteFunc(in.Packages, func(p InstancePackage) bool { return p.Name == name })
}

func (in *Instance) AddAptSource(path, provenance string) {
	in.AptSources = append(in.AptSources, InstanceAptSource{Path: path, Provenance: provenance})
}

func (in *Instance) SetWebEnabled(enabled bool) {
	in.Web = &InstanceWeb{Enabled: enabled}
}

// Finalize orders the install's lists: one record per path or name, sorted (the first of each stays), units unique.
func (in *Instance) Finalize() {
	in.Paths = uniqueBy(in.Paths, func(p InstancePath) string { return p.Path })
	in.Files = uniqueBy(in.Files, func(f InstanceFileRecord) string { return f.Path })
	in.AdminFiles = uniqueBy(in.AdminFiles, func(p InstancePath) string { return p.Path })
	in.Units = sortedOnce(in.Units)
	in.Secrets.Items = uniqueBy(in.Secrets.Items, func(s InstanceSecret) string { return s.Name })
	in.Packages = uniqueBy(in.Packages, func(p InstancePackage) string { return p.Name })
	in.AptSources = uniqueBy(in.AptSources, func(a InstanceAptSource) string { return a.Path })
}
