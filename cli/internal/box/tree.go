package box

import (
	"regexp"
	"strings"
)

// An admin's tree as read: each entry by relative path, its kind and a file's bytes; never a link followed.

type TreeEntry struct {
	Path string
	Kind EntryKind
	Data []byte
}

type EntryKind int

const (
	EntryFile EntryKind = iota
	EntryDir
	EntryOther
)

// EditorDropping: a file an editor leaves beside the one it edits (a backup, a lock, a swap file): no part of a tree.
func EditorDropping(name string) bool {
	switch {
	case name == ".DS_Store", strings.HasSuffix(name, "~"), strings.HasPrefix(name, ".#"):
		return true
	case len(name) > 2 && strings.HasPrefix(name, "#") && strings.HasSuffix(name, "#"):
		return true
	case strings.HasPrefix(name, ".") && (strings.HasSuffix(name, ".swp") || strings.HasSuffix(name, ".swo") || strings.HasSuffix(name, ".swx")):
		return true
	}
	return false
}

// The admin tree's limits: a file, the whole tree, its entries.
const (
	AdminFileLimit    = 256 << 10
	AdminTotalLimit   = 8 << 20
	AdminEntriesLimit = 4096
)

// PieceName: a piece's name (an admin piece's, an extension's plugin's).
var PieceName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// SkillName is a skill's name as the harnesses take it (PieceName accepts foo- and a--b, which a harness may refuse).
var SkillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

const (
	SkillNameMax        = 64
	SkillDescriptionMax = 1024
)
