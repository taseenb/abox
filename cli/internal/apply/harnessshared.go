package apply

import "github.com/taseenb/abox/cli/internal/box"

// A plugin configuration every harness's render places at one path in the agents' home (a memory extension's one file
// with an entry per harness) is written once, merged: each render writes the whole file, so without the merge
// the last write would win and the other harnesses' entries would be lost.

// mergeShared gives every render that places a home file another render places too the merged text: the renders'
// JSON objects merged in order (the default's first), an object key by key, any other value the first's. Every
// harness's write, plan and drift then agree. A text that is not a JSON object is left as its render made it.
func (h *harnessRendered) mergeShared() {
	var renders []*harnessRendered
	if h.ID != "" {
		renders = append(renders, h)
	}
	for i := range h.Others {
		if h.Others[i].Err == nil {
			renders = append(renders, &h.Others[i])
		}
	}
	placed := map[string][]*harnessRendered{}
	for _, r := range renders {
		for rel := range r.R.Home {
			placed[rel] = append(placed[rel], r)
		}
	}
	for rel, rs := range placed {
		if len(rs) < 2 {
			continue
		}
		texts := make([]string, len(rs))
		for i, r := range rs {
			texts[i] = r.R.Home[rel]
		}
		if merged, ok := mergedObjects(texts); ok {
			for _, r := range rs {
				r.R.Home[rel] = merged
			}
		}
	}
}

// mergedObjects: texts' JSON objects merged in order (mergeValue), formatted; false when one is not a JSON object.
func mergedObjects(texts []string) (string, bool) {
	var out any
	for _, t := range texts {
		v, err := box.ParseDoc([]byte(t))
		if _, isObject := v.(*box.Object); err != nil || !isObject {
			return "", false
		}
		if out == nil {
			out = v
		} else {
			out = mergeValue(out, v)
		}
	}
	return string(box.Format(out)), true
}

// mergeValue: b merged into a: objects key by key (a's keys first, in a's order, then b's new ones), else a.
func mergeValue(a, b any) any {
	ao, aok := a.(*box.Object)
	bo, bok := b.(*box.Object)
	if !aok || !bok {
		return a
	}
	for _, k := range bo.Keys() {
		bv, _ := bo.Get(k)
		if av, ok := ao.Get(k); ok {
			ao.Set(k, mergeValue(av, bv))
		} else {
			ao.Set(k, bv)
		}
	}
	return ao
}
