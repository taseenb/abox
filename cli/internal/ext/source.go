package ext

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/jsonx"
)

const SourceFile = "source.json"

const OutsideTree = "tree"

// StagedDir is the outside catalog's folder of trees waiting for consent: never an entry.
const StagedDir = ".staged"

// PrevDir is StagedDir's folder of previous trees: the catalog entry an update replaced, one per extension
// (PrevDir/ID, and PrevDir/ID.kept its time), never swept as a staged tree.
const PrevDir = "prev"

// PrevTree is id's previous tree in the outside catalog.
func PrevTree(catalog, id string) string { return filepath.Join(catalog, StagedDir, PrevDir, id) }

// Source: where an outside extension came from and what was approved, root 0600: a git URL or a folder's or zip's base
// name (an admin's local path is not the box's to keep).
type Source struct {
	V        int    `json:"v"`
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Ref      string `json:"ref,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Path     string `json:"path,omitempty"`
	Digest   string `json:"digest"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	AddedAt  string `json:"added_at"`
	AddedBy  string `json:"added_by"`
	Via      string `json:"via"`
	// Latest and CheckedAt: what `ext update --check` found (the newest version tag, maybe Ref itself) and when;
	// written by the check only.
	Latest    string `json:"latest,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
}

var (
	SourceKinds = []string{"dir", "zip", "git"}
	SourceVias  = []string{"cli", "web"}
)

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func ParseSource(data []byte) (*Source, error) {
	var s Source
	if err := jsonx.Strict(data, &s); errors.Is(err, jsonx.ErrTrailing) {
		return nil, errors.New("data after the source")
	} else if err != nil {
		return nil, errors.New(strings.TrimPrefix(err.Error(), "json: "))
	}
	switch {
	case s.V != 1:
		return nil, fmt.Errorf("v %d is not 1", s.V)
	case !slices.Contains(SourceKinds, s.Kind):
		return nil, fmt.Errorf("kind %q is not %s", s.Kind, orList(SourceKinds))
	case !digestPattern.MatchString(s.Digest):
		return nil, fmt.Errorf("digest %q is not sha256:HEX", s.Digest)
	}
	return &s, nil
}
