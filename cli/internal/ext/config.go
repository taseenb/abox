package ext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// DesiredOf: the extensions cfg asks for, each with its options resolved, and the problems that refuse them.
func DesiredOf(cat Catalog, cfg *box.Config) (Desired, []string) {
	desired := Desired{}
	if cfg.ExtensionsInvalid {
		return nil, []string{"extensions must be an object (id: options)"}
	}
	if cfg.Extensions == nil {
		return desired, nil
	}
	var problems []string
	for _, e := range cfg.Extensions {
		id := e.ID
		m := cat[id]
		if m == nil {
			problems = append(problems, unknownLine(cat, id))
			continue
		}
		given, err := plain(e.Value)
		if err != nil {
			problems = append(problems, fmt.Sprintf("extensions.%s: %v", id, err))
			continue
		}
		resolved, p := Resolve(m.Options, given, "extensions."+id)
		problems = append(problems, p...)
		desired[id] = resolved
	}
	if problems == nil {
		if _, err := cat.Order(sortedKeys(desired)); err != nil {
			problems = append(problems, err.Error())
		}
	}
	return desired, problems
}

func unknownLine(cat Catalog, id string) string {
	return fmt.Sprintf("extensions.%s: no such extension. The catalog has %s", id, strings.Join(cat.IDs(), ", "))
}

// LeftOut: one line per outside extension the catalog leaves out, with its first problem.
func LeftOut(cat Catalog, problems []string, entries []OutsideEntry) (out, ids []string, only bool) {
	why := map[string]string{}
	for _, e := range entries {
		if len(e.Problems) > 0 && cat[e.ID] == nil {
			why[e.ID] = strings.TrimPrefix(e.Problems[0], "extension "+e.ID+": ")
		}
	}
	only = len(problems) > 0
	for _, p := range problems {
		id := ""
		for candidate := range why {
			if p == unknownLine(cat, candidate) {
				id = candidate
			}
		}
		switch {
		case id != "":
			ids = append(ids, id)
			out = append(out, fmt.Sprintf("extensions.%s: the outside extension %s is on this box, but the catalog leaves it out "+
				"because %s. Run sudo abox doctor to see the problem", id, id, why[id]))
		default:
			out = append(out, p)
			only = false
		}
	}
	return out, ids, only && len(ids) > 0
}

func CheckConfig(cat Catalog, cfg *box.Config) []string {
	_, problems := DesiredOf(cat, cfg)
	return problems
}

func plain(v any) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(box.FormatCompact(v)))
	dec.UseNumber()
	var out any
	err := dec.Decode(&out)
	return out, err
}
