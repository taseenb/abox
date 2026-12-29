package extflow

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A client's half of an outside add or update: the tree is read and checked here, packed for `ext stage --from -`.

type Sent struct {
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Ref      string `json:"ref,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Path     string `json:"path,omitempty"`
	Digest   string `json:"digest"`
}

type Outgoing struct {
	Args     []string
	Packed   []byte
	Digest   string
	Location string
	Files    int
}

// ToSend: a tree this machine refuses is its validation (not OK, no notes) and no Outgoing.
func ToSend(ctx context.Context, s sys.Session, from, path string, set []string, forID string) (*Outgoing, *ext.Validation, error) {
	tree, src, err := ReadSource(ctx, s, from, path, "")
	if err != nil {
		return nil, nil, err
	}
	root := filepath.Clean(from)
	if v := ext.ValidateOutside(ext.FilesReader(root, tree.Files), root, nil); !v.OK {
		v.Digest, v.Notes = tree.Digest, nil
		return nil, v, nil
	}
	sent, _ := json.Marshal(Sent{Kind: src.Kind, Location: src.Location, Ref: src.Ref, Commit: src.Commit, Path: src.Path, Digest: tree.Digest})
	args := []string{"--from", "-", "--source-json", string(sent)}
	if forID != "" {
		args = append(args, "--for", forID)
	}
	for _, kv := range set {
		args = append(args, "--set", kv)
	}
	return &Outgoing{Args: args, Packed: exttree.Pack(tree), Digest: tree.Digest, Location: src.Location, Files: len(tree.Files)}, nil, nil
}

// Received: a staged tree that is not the one sent is an error.
func (o *Outgoing) Received(raw []byte) (*Consent, error) {
	var c Consent
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("the box's answer to `abox ext stage` is not what this client expects (a client and a box of very different releases?): %w", err)
	}
	if c.OK && c.Digest != o.Digest {
		return nil, fmt.Errorf("the box staged %s, but this client sent %s, so nothing was changed", c.Digest, o.Digest)
	}
	return &c, nil
}
