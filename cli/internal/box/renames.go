package box

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// ProjectRename is one line of the renames file (ProjectRenamesFile): the project called From was renamed To, at At.
type ProjectRename struct {
	From string `json:"from"`
	To   string `json:"to"`
	At   string `json:"at"`
}

// ParseProjectRenames: the renames file's lines, in order; none when it does not parse.
func ParseProjectRenames(data []byte) []ProjectRename {
	var doc struct {
		Renames []ProjectRename `json:"renames"`
	}
	_ = json.Unmarshal(data, &doc)
	return doc.Renames
}

// RenamedTo: the name the project once called name has now, the renames followed in order (the runner's renamedTo);
// "" when name was never renamed away, or its renames lead back to it. A name it gives is not taken again:
// a new project, or a rename's target, other than the project it leads to.
func RenamedTo(renames []ProjectRename, name string) string {
	now := name
	for _, r := range renames {
		if r.From != "" && r.To != "" && strings.EqualFold(r.From, now) {
			now = r.To
		}
	}
	if strings.EqualFold(now, name) {
		return ""
	}
	return now
}

// ProjectBank: the name the bank of the project called name takes, project.FIRST, FIRST the first name in its rename
// chain, so a rename keeps what the project learned. The renames are walked back from the newest, each step
// to an earlier line, so a chain that comes back to a name (shop, store, shop) ends. The walk stops at a name renamed
// away after the project took the name it has (a project added again under it), and before a name another configured
// project has now (a renames file edited by hand).
func (c *Config) ProjectBank(renames []ProjectRename, name string) string {
	cur := name
	for i := len(renames) - 1; i >= 0; i-- {
		r := renames[i]
		if strings.EqualFold(r.From, cur) {
			break
		}
		if r.From == "" || !strings.EqualFold(r.To, cur) {
			continue
		}
		if _, other := c.ProjectNamed(r.From); other && !strings.EqualFold(r.From, name) {
			break
		}
		cur = r.From
	}
	return ProjectFolder(cur)
}

// ReadProjectRenames: the renames file's lines through read; a missing file holds none.
func ReadProjectRenames(read func(string) ([]byte, error), p Paths) ([]ProjectRename, error) {
	data, err := read(ProjectRenamesFile(p))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", ProjectRenamesFile(p), err)
	}
	return ParseProjectRenames(data), nil
}
