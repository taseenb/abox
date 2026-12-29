package ext

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// checkNodePrograms: a {{node}} command (a service's run and stop, an operation's run, a check's command) whose next
// word is {{ext.dir}}/FILE is refused when Node resolves FILE to nothing in the folder, so when it cannot start. With an
// option first nothing is checked: which options take a word is Node's to know. A refusal stops the box's upgrade too
// (Upgrade.checkOutside), so it must never be a guess.
func (m *Manifest) checkNodePrograms(r Reader, label string, has Payload) []string {
	p := problems{prefix: cmp.Or(m.ID, label)}
	check := func(at string, words []string) {
		if len(words) < 2 || words[0] != "{{node}}" {
			return
		}
		rel, ok := strings.CutPrefix(words[1], "{{ext.dir}}/")
		if rel = path.Clean(rel); ok && !strings.Contains(rel, "{{") && !m.nodeRuns(r, rel, has) {
			p.add("%s: %s %s", at, rel, missingWords(rel))
		}
	}
	for _, name := range m.ServiceNames() {
		check("services."+name+".run", m.Services[name].Run)
		check("services."+name+".stop", m.Services[name].Stop)
	}
	for _, name := range m.OpNames() {
		check("ops."+name+".run", m.Ops[name].Run)
	}
	for i, c := range m.Checks {
		check(fmt.Sprintf("checks[%d].command", i), c.Command)
	}
	return p.list
}

// nodeRuns: whether `node REL` finds a program, as Node resolves its first word: the file, the file with .js, .json or
// .node, else a folder's package.json main or its index. A path with ".." is taken as found: it may leave the folder.
func (m *Manifest) nodeRuns(r Reader, rel string, has Payload) bool {
	file := func(rel string) bool {
		return strings.Contains(rel, "..") || has(rel) || has(rel+".js") || has(rel+".json") || has(rel+".node")
	}
	if file(rel) || file(path.Join(rel, "index")) {
		return true
	}
	pkg := path.Join(rel, "package.json")
	if !has(pkg) {
		return false
	}
	data, err := r.ReadFile(filepath.Join(m.Dir, filepath.FromSlash(pkg)))
	var doc struct {
		Main any `json:"main"`
	}
	if err != nil || json.Unmarshal(data, &doc) != nil {
		return false
	}
	entry, _ := doc.Main.(string)
	if entry == "" {
		return false
	}
	main := path.Join(rel, entry)
	return path.IsAbs(entry) || file(main) || file(path.Join(main, "index"))
}
