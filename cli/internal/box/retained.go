package box

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"slices"

	"github.com/taseenb/abox/cli/internal/jsonx"
)

const RetainedSchema = "abox/retained@1"

// Retained is what a default uninstall kept (/var/lib/abox/retained.json); optional keys only when set.
type Retained struct {
	Schema        string              `json:"schema"`
	SchemaVersion int                 `json:"schema_version"`
	InstallID     string              `json:"install_id"`
	UninstalledAt string              `json:"uninstalled_at"`
	Paths         []string            `json:"paths"`
	Credentials   []string            `json:"credentials"`
	Packages      []InstancePackage   `json:"packages"`
	AptSources    []InstanceAptSource `json:"apt_sources"`
	ExtensionData []string            `json:"extension_data,omitempty"`
	CredentialKey string              `json:"credential_key,omitempty"`
}

// NewRetained is an uninstall's record, each list sorted and unique (the first of a name or path kept).
func NewRetained(installID, at string, paths, credentials []string, packages []InstancePackage, aptSources []InstanceAptSource) *Retained {
	return &Retained{
		Schema: RetainedSchema, SchemaVersion: 1, InstallID: installID, UninstalledAt: at,
		Paths:       sortedOnce(paths),
		Credentials: sortedOnce(credentials),
		Packages:    uniqueBy(packages, func(p InstancePackage) string { return p.Name }),
		AptSources:  uniqueBy(aptSources, func(a InstanceAptSource) string { return a.Path }),
	}
}

func sortedOnce(l []string) []string {
	return append([]string{}, slices.Compact(slices.Sorted(slices.Values(l)))...)
}

func uniqueBy[T any](l []T, key func(T) string) []T {
	sorted := slices.Clone(l)
	slices.SortStableFunc(sorted, func(a, b T) int { return cmp.Compare(key(a), key(b)) })
	return append([]T{}, slices.CompactFunc(sorted, func(a, b T) bool { return key(a) == key(b) })...)
}

// ReadRetained decodes retained.json strictly: an unknown key or a value of the wrong type is an error naming the key.
func ReadRetained(data []byte) (*Retained, error) {
	if t := bytes.TrimLeft(data, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return nil, errors.New("not a JSON object")
	}
	var r Retained
	if err := jsonx.Strict(data, &r); err != nil {
		return nil, instanceError(err)
	}
	return &r, nil
}

// Marshal is the record's bytes, as the manifest's are written.
func (r *Retained) Marshal() ([]byte, error) { return marshalIndented(r) }

func marshalIndented(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
