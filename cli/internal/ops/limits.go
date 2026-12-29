package ops

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// The limits: keys set or removed (null: the default), planned first; the ranges are the validator's.

func init() {
	register(&Op{Name: "limits.set", Write: true, Root: true, Plan: true, Timeout: configTimeout, Decode: strict[LimitsSetArgs],
		Run: typed(limitsSet), AuditArgs: limitsAudit})
}

type LimitsSetArgs struct {
	Values map[string]json.RawMessage `json:"values"`
	Step   string                     `json:"step"`
	Digest string                     `json:"digest"`
}

func (a LimitsSetArgs) limitValues() (map[string]any, error) {
	if len(a.Values) == 0 {
		return nil, BadRequest("values names at least one limit")
	}
	out := map[string]any{}
	for key, raw := range a.Values {
		if !slices.Contains(box.LimitKeys, key) {
			return nil, BadRequest("%s is not a limit. The limits are %s", quotedName(key), strings.Join(box.LimitKeys, ", "))
		}
		v, err := box.ParseDoc(raw)
		if err != nil {
			return nil, BadRequest("the value of %s is not JSON", key)
		}
		switch v.(type) {
		case nil, json.Number, string, bool:
			out[key] = v
		default:
			return nil, BadRequest(`the value of %s is a number, "auto", true, false or null`, key)
		}
	}
	return out, nil
}

func limitsSet(ctx context.Context, d Deps, args LimitsSetArgs) (any, error) {
	values, err := args.limitValues()
	if err != nil {
		return nil, err
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	return planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		cfg := box.EditConfig(doc)
		if !cfg.IsObject() {
			return Refused("%s is not a JSON object", a.File)
		}
		for _, key := range box.LimitKeys {
			v, asked := values[key]
			ok := true
			switch {
			case !asked:
			case v == nil:
				ok = cfg.DropLimit(key)
			default:
				ok = cfg.SetLimit(key, v)
			}
			if !ok {
				return Refused("limits in %s is not an object. config.replace can fix it", a.File)
			}
		}
		return nil
	}))
}

// auditValue is what the audit line keeps: a number, null, true, false or an id-shaped word, 16 bytes at most.
var auditValue = regexp.MustCompile(`^(null|true|false|-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?|"[a-z][a-z0-9_-]*")$`)

func limitsAudit(args any) map[string]any {
	a, ok := args.(LimitsSetArgs)
	if !ok {
		return nil
	}
	set := make([]string, 0, len(a.Values))
	for k, v := range a.Values {
		if !slices.Contains(box.LimitKeys, k) {
			continue
		}
		if len(v) > 16 || !auditValue.Match(v) {
			v = []byte("…")
		}
		set = append(set, k+"="+string(v))
	}
	sort.Strings(set)
	out := map[string]any{"limits": strings.Join(set, ",")}
	if a.Step == StepPlan || a.Step == StepApply {
		out["step"] = a.Step
	}
	return out
}
