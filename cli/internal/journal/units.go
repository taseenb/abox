package journal

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Unit is a unit by short name; Service "" is the harnesses' (Query.Harnesses, each its manifest's unit: the core names
// none).
type Unit struct{ Name, Service string }

// HarnessUnit: an installed harness's id, its unit and the words that name it in a unit list (its id, alias, service).
type HarnessUnit struct {
	ID, Unit string
	Words    []string
}

// Units by short name, the harnesses' first (whichever unit each manifest names; ParseUnits also takes a harness's
// words, for that harness alone).
var Units = []Unit{
	{Harness, ""},
	{"agentd", "abox-agentd.service"},
	{"web", "abox-web.service"},
	{"secrets-proxy", "abox-secrets-proxy.*"}, // the proxy's service and its socket (box.SecretsProxyUnit, SecretsProxySocketUnit)
	{"helper", "abox-admin@*.service"},
	{"gateway", "abox-gateway.*"}, // the git gateway's service and its socket (box.GatewayUnit, GatewaySocketUnit)
	{"session", "abox-dev-*"},     // the person's units (box.DevUnitPrefix): the session's server and its TUIs
}

// ParseUnits: the units of a short-name list in Units' order; a harness's word (its id, alias or service) names that
// harness alone, given as its id at the harnesses' place (after harness, which reads them all).
func ParseUnits(list string, harnesses []HarnessUnit) ([]string, error) {
	want := map[string]bool{}
	for _, name := range strings.Split(list, ",") {
		if i := slices.IndexFunc(harnesses, func(h HarnessUnit) bool { return slices.Contains(h.Words, name) }); i >= 0 && name != "" {
			name = harnesses[i].ID
		} else if _, ok := serviceOf(name); !ok {
			return nil, fmt.Errorf("%q is not one of the units: %s", name, unitNames(harnesses))
		}
		want[name] = true
	}
	var out []string
	for _, u := range Units {
		if want[u.Name] {
			out = append(out, u.Name)
		}
		if u.Name != Harness {
			continue
		}
		for _, h := range harnesses {
			if want[h.ID] && !want[Harness] && !slices.Contains(out, h.ID) {
				out = append(out, h.ID)
			}
		}
	}
	return out, nil
}

// unitNames: the short names, then each harness's id.
func unitNames(harnesses []HarnessUnit) string {
	var names []string
	for _, u := range Units {
		names = append(names, u.Name)
	}
	for _, h := range harnesses {
		names = append(names, h.ID)
	}
	return strings.Join(names, ", ")
}

func serviceOf(name string) (string, bool) {
	for _, u := range Units {
		if u.Name == name {
			return u.Service, true
		}
	}
	return "", false
}

// UnitArgs: journalctl's -u for q's units (Default when none), in Units' order: harness gives every harness's unit, a
// harness's id its own.
func (q Query) UnitArgs() ([]string, error) {
	pick := q.Units
	if len(pick) == 0 {
		pick = Default
	}
	chosen := map[string]bool{}
	for _, name := range pick {
		if _, ok := serviceOf(name); !ok && !slices.ContainsFunc(q.Harnesses, func(h HarnessUnit) bool { return h.ID == name }) {
			return nil, fmt.Errorf("%q is not one of the units: %s", name, unitNames(q.Harnesses))
		}
		chosen[name] = true
	}
	var args []string
	for _, u := range Units {
		if u.Name != Harness {
			if chosen[u.Name] {
				args = append(args, "-u", u.Service)
			}
			continue
		}
		for _, h := range q.Harnesses {
			if (chosen[Harness] || chosen[h.ID]) && h.Unit != "" && !slices.Contains(args, h.Unit) {
				args = append(args, "-u", h.Unit)
			}
		}
	}
	return args, nil
}

// nameOf: the short name of a line's unit svc ("" for none of q's): a harness's is harness, or its id on a box that
// holds more than one.
func (q Query) nameOf(svc string) string {
	if svc == "" {
		return ""
	}
	for _, h := range q.Harnesses {
		if h.Unit == svc {
			if len(q.Harnesses) > 1 {
				return h.ID
			}
			return Harness
		}
	}
	for _, u := range Units {
		if ok, _ := path.Match(u.Service, svc); ok && u.Service != "" {
			return u.Name
		}
	}
	return ""
}
