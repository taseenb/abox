// Package box is the domain of an abox box: plain values and rules, no I/O (cli/internal/layers guards it).
package box

import (
	"encoding/json"
	"math"
)

// The versions of the two documents the CLI and the runner share, versioned separately.
const (
	InstanceSchemaVersion = 1
	ConfigSchemaVersion   = 4
)

// ConfigSchemaVersionOf: a configuration's schema_version, 0 when it is not a whole, non-negative number.
func ConfigSchemaVersionOf(data []byte) int {
	v, err := ParseDoc(data)
	if err != nil || v == nil {
		return 0
	}
	obj, ok := v.(*Object)
	if !ok {
		return 0
	}
	cur, _ := obj.Get("schema_version")
	n, ok := alt(cur, nil).(json.Number)
	if !ok {
		return 0
	}
	f, err := n.Float64()
	if err != nil || f < 0 || !whole(f) || f >= 1e17 {
		return 0
	}
	return int(math.Round(f))
}
