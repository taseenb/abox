package ext

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
)

// An outside extension's hooks get /run/ID read-write, and its own-account services RuntimeDirectory=ID. Staging
// refuses an id whose folder exists; a package installed later could make one the extension would then share, so every
// apply refuses a folder the record does not own.

func NamespaceFolders(id string) []string {
	return []string{"/run/" + id, "/var/lib/" + id, "/var/cache/" + id, "/var/log/" + id, "/var/backups/" + id}
}

func PresentFolders(lstat func(string) (fs.FileInfo, error), root, id string) []string {
	out := []string{}
	for _, dir := range NamespaceFolders(id) {
		if _, err := lstat(root + dir); err == nil {
			out = append(out, dir)
		}
	}
	return out
}

var unitFolderKeys = map[string]string{"RuntimeDirectory": "/run/", "StateDirectory": "/var/lib/",
	"CacheDirectory": "/var/cache/", "LogsDirectory": "/var/log/"}

// UnitFolders: the namespace folders a unit abox wrote names in its *Directory= keys (one key a line).
func UnitFolders(id, text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		parent := unitFolderKeys[strings.TrimSpace(key)]
		if !ok || parent == "" {
			continue
		}
		for _, w := range strings.Fields(value) {
			if w == id {
				out = Add(out, parent+id)
			}
		}
	}
	return out
}

func FoldersOwned(id string, r *Installed, present []string, unitText func(unit string) string) []string {
	if r == nil {
		return nil
	}
	own := r.Folders()
	for _, u := range r.All().Units {
		if unitText != nil && strings.HasSuffix(u, ".service") {
			for _, f := range UnitFolders(id, unitText(u)) {
				own = Add(own, f)
			}
		}
	}
	return own
}

func FolderProblems(id string, present, own []string) []string {
	var problems []string
	for _, dir := range present {
		if !slices.Contains(own, dir) {
			problems = append(problems, fmt.Sprintf("%s is not a folder %s made (a package or a person made it after %s was added): its hooks and units would share it (move it away, or remove %s)", dir, id, id, id))
		}
	}
	return problems
}
