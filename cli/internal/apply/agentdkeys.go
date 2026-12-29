package apply

import (
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// What agentd reads: of the deployed configuration, what runner/src/config.ts's parseConfig reads; of capacity.json,
// what runner/src/capacity.ts's readCapacity reads. Its config:agentd and capacity:agentd reload inputs and its plan line
// count only these values, so an extension's option, a repository's settings or a remeasured machine leave it alone.
// A key is a dotted path: NAME[] is each item of list NAME, * each key of an object, the value at the path's end counts
// whole, and HARNESS is each harness the document holds under extensions (agentd reads every installed
// harness's models, a run may start on any). cli/testdata/agentd-config-keys.json is this table: a Go
// test keeps them equal, and runner/test/agentd-keys.test.ts checks parseConfig and readCapacity read these keys only.

// HarnessKey is the AgentdKeys path name standing for each harness id the document holds.
const HarnessKey = "HARNESS"

type AgentdReads struct {
	Config   []string `json:"config"`
	Capacity []string `json:"capacity"`
}

var AgentdKeys = AgentdReads{
	Config: []string{
		"schema_version",
		"repos[].slug", "repos[].base", "repos[].setup", "repos[].test", "repos[].timeout_min", "repos[].enabled",
		"repos[].max_parallel_runs", "repos[].harness", "repos[].new_thread_hint",
		"repos[].handoff_tokens", "repos[].plan_first", "repos[].plan_folder", "repos[].keep_plan",
		"projects[].name", "projects[].repos", "projects[].max_parallel_runs", "projects[].timeout_min", "projects[].harness",
		"projects[].handoff_tokens", "projects[].plan_first", "projects[].people", "people", "bindings",
		"limits.max_fix_loops", "limits.max_cost_per_run_usd", "limits.max_cost_per_day_usd",
		"limits.trail_retention_days", "limits.trail_max_mb", "limits.max_parallel_runs", "limits.max_builders_per_run",
		"limits.stall_min", "limits.stall_nudge", "limits.max_run_min", "limits.max_sessions",
		"limits.max_question_rounds",
		"mentions.prefix",
		"extensions." + HarnessKey + ".models", "providers.*.env",
	},
	Capacity: []string{"slots", "computed", "limited_by", "override"},
}

// agentdValues: agentd's values of a JSON document at paths, one sorted "PATH VALUE" line each (compact JSON). A list
// gives its length too; a value of an unexpected kind counts whole; a missing key gives nothing; non-JSON is its lines.
func agentdValues(data []byte, paths []string) []string {
	doc, err := box.ParseDoc(data)
	if err != nil {
		return strings.Split(string(data), "\n")
	}
	var out []string
	for _, p := range harnessPaths(paths, heldHarnesses(doc)) {
		out = valuesAt(out, doc, nil, strings.Split(p, "."))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// heldHarnesses: the release's harnesses each document holds under extensions, in the release's order, once each.
func heldHarnesses(docs ...any) []string {
	var out []string
	for _, id := range box.HarnessIDs() {
		for _, doc := range docs {
			root, _ := doc.(*box.Object)
			if root == nil {
				continue
			}
			exts, _ := root.Get("extensions")
			if o, ok := exts.(*box.Object); ok {
				if _, has := o.Get(id); has && !slices.Contains(out, id) {
					out = append(out, id)
				}
			}
		}
	}
	return out
}

// harnessPaths: paths with a HARNESS step made one path per harness in ids (none: such a path is dropped).
func harnessPaths(paths, ids []string) []string {
	var out []string
	for _, p := range paths {
		if !slices.Contains(strings.Split(p, "."), HarnessKey) {
			out = append(out, p)
			continue
		}
		for _, id := range ids {
			steps := strings.Split(p, ".")
			for i, s := range steps {
				if s == HarnessKey {
					steps[i] = id
				}
			}
			out = append(out, strings.Join(steps, "."))
		}
	}
	return out
}

func valuesAt(out []string, v any, at []any, path []string) []string {
	obj, isObject := v.(*box.Object)
	if len(path) == 0 || !isObject {
		return append(out, compactJSON(at)+" "+compactJSON(sortKeys(v)))
	}
	name, rest := path[0], path[1:]
	under := func(key any) []any { return append(slices.Clip(at), key) }
	switch {
	case name == "*":
		for _, k := range obj.Keys() {
			x, _ := obj.Get(k)
			out = valuesAt(out, x, under(k), rest)
		}
	case strings.HasSuffix(name, "[]"):
		name = strings.TrimSuffix(name, "[]")
		x, has := obj.Get(name)
		list, isList := x.([]any)
		switch {
		case !has:
		case !isList:
			out = valuesAt(out, x, under(name), nil)
		default:
			out = append(out, compactJSON(under(name))+" "+compactJSON(len(list))+" items")
			for i, item := range list {
				out = valuesAt(out, item, append(under(name), i), rest)
			}
		}
	default:
		if x, has := obj.Get(name); has {
			out = valuesAt(out, x, under(name), rest)
		}
	}
	return out
}

func compactJSON(v any) string { return strings.TrimSuffix(string(box.FormatCompact(v)), "\n") }

// agentdKeyChanges: the AgentdKeys.Config keys whose values differ between two configurations, in table order.
func agentdKeyChanges(old, now []byte) []string {
	var out []string
	// a HARNESS key is each harness either configuration holds, named: with none, no value differs
	var docs []any
	for _, data := range [][]byte{old, now} {
		if doc, err := box.ParseDoc(data); err == nil {
			docs = append(docs, doc)
		}
	}
	for _, k := range harnessPaths(AgentdKeys.Config, heldHarnesses(docs...)) {
		if !slices.Equal(agentdValues(old, []string{k}), agentdValues(now, []string{k})) {
			out = append(out, k)
		}
	}
	return out
}
