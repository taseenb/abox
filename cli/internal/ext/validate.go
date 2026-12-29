package ext

import "fmt"

type Validation struct {
	OK       bool     `json:"ok"`
	ID       string   `json:"id"`
	Version  string   `json:"version"`
	Digest   string   `json:"digest"`
	Problems []string `json:"problems"`
	Notes    []string `json:"notes"`
	// Warnings: what refuses nothing but the author or the admin should know (the manifest's Warnings)
	Warnings []string `json:"warnings,omitempty"`
}

const ownNote = "whether its id is one of abox's own extensions': checked when it is added"

// ValidateOutside: every rule plus the outside ones (own: abox's own ids, none known: a note), skills, and
// single-extension catalog checks. The caller sets the digest.
func ValidateOutside(r Reader, dir string, own []string) *Validation {
	v := &Validation{Problems: []string{}, Notes: []string{}}
	m, problems := LoadOutside(r, dir, own)
	v.Problems = append(v.Problems, problems...)
	if m != nil {
		v.ID, v.Version, v.Warnings = m.ID, m.Version, m.Warnings
		alone := Catalog{m.ID: m}
		v.Problems = append(append(v.Problems, alone.checkAgentsEnv()...), alone.checkDeclared()...)
		_, notes := m.reviewTree(r, m.readAsText())
		v.Notes = append(v.Notes, notes...)
		for _, id := range m.Requires {
			v.Notes = append(v.Notes, fmt.Sprintf("requires %s: checked when it is added", id))
		}
	}
	if len(own) == 0 {
		v.Notes = append(v.Notes, ownNote)
	}
	v.OK = len(v.Problems) == 0
	return v
}

type OutsideValidation struct {
	OK         bool         `json:"ok"`
	Extensions []Validation `json:"extensions"`
}

func ValidateEntries(entries []OutsideEntry) *OutsideValidation {
	out := &OutsideValidation{OK: true, Extensions: []Validation{}}
	for _, e := range entries {
		v := Validation{ID: e.ID, Problems: append([]string{}, e.Problems...), Notes: []string{}}
		if e.Manifest != nil {
			v.Version, v.Warnings = e.Manifest.Version, e.Manifest.Warnings
		}
		if e.Source != nil {
			v.Digest = e.Source.Digest
		}
		v.OK = len(v.Problems) == 0
		out.OK = out.OK && v.OK
		out.Extensions = append(out.Extensions, v)
	}
	return out
}
