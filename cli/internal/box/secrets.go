package box

import "slices"

// The credentials of a box: their systemd names and the manifest's record of what was sealed. Pure.

// Provenance of a manifest's secret record: created by abox, adopted, or found (never removed by an uninstall).
const (
	ProvenanceCreated     = "created"
	ProvenanceAdopted     = "adopted"
	ProvenancePreExisting = "pre-existing"
)

// AddSecret upserts by name: a re-sealed credential must not leave a duplicate.
func (in *Instance) AddSecret(name, file, provenance string) {
	in.RemoveSecret(name)
	in.Secrets.Items = append(in.Secrets.Items, InstanceSecret{Name: name, File: file, Provenance: provenance})
}

func (in *Instance) RemoveSecret(name string) {
	in.Secrets.Items = slices.DeleteFunc(in.Secrets.Items, func(s InstanceSecret) bool { return s.Name == name })
}

// SetSecretKey records the credentials' key mode.
func (in *Instance) SetSecretKey(mode string) {
	in.Secrets.Key = &mode
}

// SecretKey: the recorded key mode ("" while none is).
func (in Instance) SecretKey() string {
	if in.Secrets.Key == nil {
		return ""
	}
	return *in.Secrets.Key
}

// SecretProvenance: the credential's recorded provenance ("" none); the first record decides.
func (in Instance) SecretProvenance(name string) string {
	for _, item := range in.Secrets.Items {
		if item.Name == name {
			return item.Provenance
		}
	}
	return ""
}
