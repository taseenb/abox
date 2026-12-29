package box

import (
	"encoding/json"
)

// exportInstance is the manifest's part of `abox export`, never a file a secret could be read from.
type exportInstance struct {
	Schema        string              `json:"schema"`
	SchemaVersion int                 `json:"schema_version"`
	InstallID     string              `json:"install_id"`
	Account       *InstanceAccount    `json:"account"`
	Packages      []InstancePackage   `json:"packages"`
	AptSources    []InstanceAptSource `json:"apt_sources"`
	Units         []string            `json:"units"`
	Secrets       struct {
		Key   *string        `json:"key"`
		Items []exportSecret `json:"items"`
	} `json:"secrets"`
}

// exportSecret: a credential's name and provenance, never its file.
type exportSecret struct {
	Name       string `json:"name"`
	Provenance string `json:"provenance"`
}

// ExportDoc is `abox export`'s document (abox/export@1): config and the manifest, never anything a secret is read from.
func ExportDoc(config any, in *Instance, version, at string) (*Object, error) {
	proj := exportInstance{Schema: in.Schema, SchemaVersion: in.SchemaVersion, InstallID: in.InstallID,
		Packages: in.Packages, AptSources: in.AptSources, Units: in.Units}
	if in.Account != (InstanceAccount{}) {
		proj.Account = &in.Account
	}
	proj.Secrets.Key = in.Secrets.Key
	proj.Secrets.Items = []exportSecret{}
	for _, item := range in.Secrets.Items {
		proj.Secrets.Items = append(proj.Secrets.Items, exportSecret{Name: item.Name, Provenance: item.Provenance})
	}
	data, err := json.Marshal(proj)
	if err != nil {
		return nil, err
	}
	instance, err := ParseDoc(data)
	if err != nil {
		return nil, err
	}

	doc := NewObject()
	doc.Set("schema", "abox/export@1")
	doc.Set("schema_version", json.Number("1"))
	doc.Set("abox_version", version)
	doc.Set("exported_at", at)
	doc.Set("config", config)
	doc.Set("instance", instance)
	return doc, nil
}
