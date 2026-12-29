package ext

import (
	"slices"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// HarnessSetIn: dir's harness set: its validated trusted catalog's harnesses (a manifest failing validation is not in
// it), their subscription, skills_link and env_prefixes, install.json's default when one of them, and the catalog's
// repo hosts' env_prefixes. The box layer's
// harness set (box.SetHarnessLoader).
func HarnessSetIn(r Reader, dir string) box.HarnessSet {
	cat, _ := Load(r, dir, OriginAbox)
	var s box.HarnessSet
	for _, id := range cat.Harnesses() {
		s.IDs = append(s.IDs, id)
		if pw := ServerPassword(cat[id]); pw != "" {
			s.Passwords = setOf(s.Passwords, id, pw)
		}
		p := cat[id].HarnessProfile()
		if p == nil {
			continue
		}
		if p.SkillsLink != "" {
			s.SkillsLink = setOf(s.SkillsLink, id, p.SkillsLink)
		}
		if p.Subscription != nil && p.Subscription.Provider != "" {
			s.Subscription = setOf(s.Subscription, id, p.Subscription.Provider)
		}
		if len(p.ReservedHome) > 0 {
			s.ReservedHome = setOf(s.ReservedHome, id, slices.Clone(p.ReservedHome))
		}
		if len(p.EnvPrefixes) > 0 {
			s.EnvPrefixes = setOf(s.EnvPrefixes, id, slices.Clone(p.EnvPrefixes))
		}
		if prefs := releasePrefsOf(p); len(prefs) > 0 {
			s.Prefs = setOf(s.Prefs, id, prefs)
		}
	}
	for _, id := range cat.ProvidersOf(RepoHostContract) {
		s.RepoHostEnvPrefixes = append(s.RepoHostEnvPrefixes, cat[id].Provides[RepoHostContract].EnvPrefixes...)
	}
	slices.Sort(s.RepoHostEnvPrefixes)
	s.RepoHostEnvPrefixes = slices.Compact(s.RepoHostEnvPrefixes)
	if in, _ := ReadInstalls(r, dir, cat); slices.Contains(s.IDs, in.Harness.Default) {
		s.Default = in.Harness.Default
	}
	return s
}

// releasePrefsOf: a harness profile's session prefs, as the box layer holds them.
func releasePrefsOf(p *Provide) []box.ReleasePref {
	if p.Session == nil {
		return nil
	}
	var out []box.ReleasePref
	for _, f := range p.Session.Prefs {
		out = append(out, box.ReleasePref{Path: f.Path, Max: f.Max, JSON: f.JSON})
	}
	return out
}

func setOf[V any](m map[string]V, k string, v V) map[string]V {
	if m == nil {
		m = map[string]V{}
	}
	m[k] = v
	return m
}

// the box layer's harness set is this validated catalog's (one source of trust)
func init() {
	box.SetHarnessLoader(func(dir string) box.HarnessSet { return HarnessSetIn(sys.OSFS{}, dir) })
}
