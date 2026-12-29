package look

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// art.json is generated from the brand's text art (brand/text/art.json, with each role's name from brand/roles.json,
// by node brand/build.mjs): never edit it by hand.
//
//go:embed art.json
var artJSON []byte

// BadgeCols is the width of the badge's three rows.
const BadgeCols = 7

// Art is the terminal's drawings: the badge (a box from its corner) and the four roles' names.
type Art struct {
	Badge Badge     `json:"badge"`
	Roles []ArtRole `json:"roles"`
}

// Badge is a hexagon's outline with a solid in it, three rows of BadgeCols.
type Badge struct {
	Rows []string `json:"rows"`
}

// ArtRole is one role and its name (the brand's: a rename is one value in brand/roles.json).
type ArtRole struct {
	Role string `json:"role"`
	Name string `json:"name"`
}

func LoadArt() (*Art, error) { return ParseArt(artJSON) }

// brandArt is the embedded art, read once: nil only if it does not read, which this package's tests refuse.
var brandArt, _ = LoadArt()

// RoleName is the name a person reads for an agent wherever the CLI prints one: a role's (from
// brand/roles.json: triage is the triager), any other agent its own id.
func RoleName(agent string) string {
	if brandArt != nil {
		for _, r := range brandArt.Roles {
			if r.Role == agent {
				return r.Name
			}
		}
	}
	return agent
}

func ParseArt(raw []byte) (*Art, error) {
	var f struct {
		V int `json:"v"`
		Art
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("art: %w", err)
	}
	if f.V != 3 {
		return nil, fmt.Errorf("art: version %d, want 3", f.V)
	}
	if len(f.Badge.Rows) != 3 {
		return nil, fmt.Errorf("art: the badge has %d rows, want three", len(f.Badge.Rows))
	}
	for i, row := range f.Badge.Rows {
		if n := utf8.RuneCountInString(row); n != BadgeCols {
			return nil, fmt.Errorf("art: badge row %d is %d columns, want %d", i+1, n, BadgeCols)
		}
	}
	if len(f.Roles) != 4 {
		return nil, fmt.Errorf("art: %d roles, want four", len(f.Roles))
	}
	for i, r := range f.Roles {
		if r.Role != AgentRoles[i] || r.Name == "" {
			return nil, fmt.Errorf("art: role %d is not %s with a name", i+1, AgentRoles[i])
		}
	}
	return &f.Art, nil
}
