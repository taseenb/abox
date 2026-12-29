package box

import (
	"bytes"
	"encoding/json"
)

// The upgrade's snapshot record (cli/testdata/upgrade-vectors.json holds its bytes).

const UpgradeSnapshotSchema = "abox/upgrade@1"

const UpgradeKeepSnapshots = 3

const UpgradeAPI = 1

// UpgradeUnits: the core's units an upgrade's snapshot records and its rollback restarts: the firewall before everything
// it closes, then the harnesses'.
func UpgradeUnits(harnesses ...string) []string {
	out := []string{FirewallUnit}
	for _, h := range harnesses {
		if h != "" {
			out = append(out, h)
		}
	}
	return append(out, "abox-agentd.service", "abox-web.service", "abox-backup.timer",
		WorkspaceSocketUnit, AdminSocketUnit, SecretsProxySocketUnit, SecretsProxyUnit, GatewaySocketUnit, GatewayUnit,
		ScratchTimerUnit, RestartOwedPathUnit)
}

type UpgradeSnapshot struct {
	At, From, To, Source, Dir string
	AdminConfig, State        string
	// Dumps are the extensions' data dumps, each in its own directory (<snapshot>/data/<id>/).
	Dumps           map[string]string
	Active, Enabled []string
}

func (s UpgradeSnapshot) Doc() *Object {
	orNull := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	list := func(items []string) []any {
		l := make([]any, 0, len(items))
		for _, i := range items {
			l = append(l, i)
		}
		return l
	}
	o := NewObject()
	o.Set("schema", UpgradeSnapshotSchema)
	o.Set("schema_version", json.Number("1"))
	o.Set("created_at", s.At)
	o.Set("from_version", s.From)
	o.Set("to_version", s.To)
	o.Set("source", s.Source)
	o.Set("snapshot_dir", s.Dir)
	o.Set("tree_backup", s.Dir+"/tree")
	o.Set("etc_backup", s.Dir+"/etc")
	o.Set("units_backup", s.Dir+"/units")
	o.Set("admin_config_backup", orNull(s.AdminConfig))
	o.Set("state_backup", orNull(s.State))
	dumps := NewObject()
	for _, id := range sortedKeys(s.Dumps) {
		dumps.Set(id, s.Dumps[id])
	}
	o.Set("data_dumps", dumps)
	o.Set("active_units", list(s.Active))
	o.Set("enabled_units", list(s.Enabled))
	o.Set("status", "in-progress")
	return o
}

// SnapshotSetStatus edits the status; write is false when the file is not a JSON object: it is left as it was.
func SnapshotSetStatus(data []byte, status, at string) (out []byte, write bool) {
	return snapshotEdit(data, "status", status, "finished_at", at)
}

func SnapshotSetField(data []byte, key, value string) (out []byte, write bool) {
	return snapshotEdit(data, key, value)
}

func snapshotEdit(data []byte, kv ...string) ([]byte, bool) {
	v, err := ParseDoc(data)
	if err != nil {
		return nil, false
	}
	if v == nil {
		v = NewObject()
	}
	o, ok := v.(*Object)
	if !ok {
		return nil, false
	}
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i], kv[i+1])
	}
	return Format(o), true
}

// SnapshotRecord is what the rollback and the prune read of a record; ok is false when it is not a JSON object.
type SnapshotRecord struct {
	Status, From    string
	Dumps           map[string]string
	Active, Enabled []string
}

func ReadSnapshot(data []byte) (SnapshotRecord, bool) {
	v, err := ParseDoc(data)
	if err != nil || !SnapshotReads(data) {
		return SnapshotRecord{}, false
	}
	o, ok := v.(*Object)
	if !ok {
		return SnapshotRecord{}, true
	}
	str := func(k string) string {
		x, _ := o.Get(k)
		if x == nil || x == false {
			return ""
		}
		return rawString(x)
	}
	strs := func(k string) []string {
		x, _ := o.Get(k)
		l, _ := x.([]any)
		var out []string
		for _, i := range l {
			if i == nil {
				continue
			}
			out = append(out, rawString(i))
		}
		return out
	}
	dumps := map[string]string{}
	if d, _ := o.Get("data_dumps"); d != nil {
		if do, ok := d.(*Object); ok {
			for _, id := range do.Keys() {
				if v, _ := do.Get(id); v != nil {
					if p := rawString(v); p != "" {
						dumps[id] = p
					}
				}
			}
		}
	}
	return SnapshotRecord{Status: str("status"), From: str("from_version"), Dumps: dumps,
		Active: strs("active_units"), Enabled: strs("enabled_units")}, true
}

// SnapshotReads: data is a JSON value jq -e would take as true (not null, not false).
func SnapshotReads(data []byte) bool {
	v, err := ParseDoc(data)
	if err != nil {
		return false
	}
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	}
	return true
}

// rawString is jq's -r of a value: a string as it is, anything else as compact JSON.
func rawString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return string(bytes.TrimSuffix(FormatCompact(v), []byte("\n")))
}
