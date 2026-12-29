package extcmd

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
)

type Validated ext.Validation

func (v *Validated) Human(w io.Writer, _ *render.Renderer) {
	if v.OK {
		fmt.Fprintf(w, "ok %s %s %s\n", v.ID, v.Version, v.Digest)
	}
	for _, p := range v.Problems {
		fmt.Fprintln(w, p)
	}
	for _, n := range v.Notes {
		fmt.Fprintln(w, "note: "+n)
	}
	for _, n := range v.Warnings {
		fmt.Fprintln(w, "warning: "+n)
	}
}

type ValidatedOutside ext.OutsideValidation

func (v *ValidatedOutside) Human(w io.Writer, r *render.Renderer) {
	for i := range v.Extensions {
		(*Validated)(&v.Extensions[i]).Human(w, r)
	}
}

// validateCommand checks a folder or zip before anyone adds it; `--installed` checks the box's outside entries.
func validateCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "validate"},
		Args:    "[PATH]",
		Summary: "check an extension before you add it",
		Long:    "Checks a folder or zip as abox ext add would, with no box and no root.",
		Examples: []string{
			"abox ext validate ./my-ext --show",
		},
		Where:  cli.Anywhere,
		Remote: cli.RemotePassthrough,
	}, func(fs *flag.FlagSet, req *validateRequest) {
		fs.BoolVar(&req.installed, "installed", false, "check the box's outside extensions against this release (as root)")
		fs.BoolVar(&req.show, "show", false, "also print the risk, consent, units and page")
	}, func(ctx context.Context, e *cli.Env, req *validateRequest, args []string) (cli.Result, error) {
		if req.installed {
			if len(args) != 0 || req.show {
				return nil, flow.Usagef("ext validate --installed takes no PATH and no --show")
			}
			return validateInstalled(ctx, e)
		}
		if len(args) != 1 {
			return nil, flow.Usagef("ext validate takes an extension's folder or zip")
		}
		src := filepath.Clean(args[0])
		own := ownIDs(ctx, e)
		checked, tree, kind := validateOutside(ctx, e, src, own)
		v := (*Validated)(checked)
		if !v.OK {
			return nil, printed(e, v)
		}
		if !req.show {
			return v, nil
		}
		s := show(v, *tree, kind, src, own, contractsOf(ctx, e))
		if !s.OK {
			return nil, printed(e, &s.Validated)
		}
		return s, nil
	})
}

type validateRequest struct {
	installed, show bool
}

// contractsOf: this machine's release contracts folder, or on a bare client, which has none, the binary's own copies.
func contractsOf(ctx context.Context, e *cli.Env) ext.ContractLookup {
	if p, err := e.BoxPaths(ctx, false); err == nil {
		registry := engine.ContractRegistry(apply.SourceTree(e.Getenv, p))
		if info, err := e.FS.Stat(registry); err == nil && info.IsDir() {
			return ext.KnownContracts(e.FS.ReadFile, registry)
		}
	}
	return ext.BinaryContracts()
}

// validateInstalled checks the box's outside catalog (root's) against this release.
func validateInstalled(ctx context.Context, e *cli.Env) (cli.Result, error) {
	if err := e.Require(cli.NeedRoot, "ext validate --installed"); err != nil {
		return nil, err
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	v := (*ValidatedOutside)(ext.ValidateEntries(apply.Outside(e.FS, apply.SourceTree(e.Getenv, p), p)))
	if v.OK {
		return v, nil
	}
	return nil, printed(e, v)
}

// validateOutside: src checked and its tree; an unreadable folder still has its manifest checked, so all is said.
func validateOutside(ctx context.Context, e *cli.Env, src string, own []string) (*ext.Validation, *exttree.Tree, string) {
	info, err := e.FS.Stat(src)
	if err != nil {
		return failed(fmt.Sprintf("%s is not a folder or a zip", src)), nil, ""
	}
	var tree exttree.Tree
	kind := "folder"
	if info.IsDir() {
		tree, err = exttree.FromDir(ctx, e.Session, src)
	} else {
		kind = "zip"
		tree, err = exttree.FromZip(e.FS, src)
	}
	if err != nil {
		if _, lerr := e.FS.Lstat(filepath.Join(src, ext.ManifestFile)); !info.IsDir() || lerr != nil {
			return failed(err.Error()), nil, ""
		}
		v := ext.ValidateOutside(e.FS, src, own)
		v.Problems = append(v.Problems, unknownPageOps(e.FS, src)...)
		v.Problems = append(v.Problems, err.Error())
		v.OK = false
		return v, nil, ""
	}
	r := ext.FilesReader(src, tree.Files)
	v := ext.ValidateOutside(r, src, own)
	v.Problems = append(v.Problems, unknownPageOps(r, src)...)
	if len(v.Problems) == 0 {
		if m, _ := ext.LoadOutside(r, src, own); m != nil {
			problems, notes := checkExports(ctx, e, m, tree)
			v.Problems, v.Notes = append(v.Problems, problems...), append(v.Notes, notes...)
			problems, notes = checkPageStrip(ctx, e, m, tree)
			v.Problems, v.Notes = append(v.Problems, problems...), append(v.Notes, notes...)
		}
	}
	v.OK = len(v.Problems) == 0
	v.Digest = tree.Digest
	return v, &tree, kind
}

// unknownPageOps: each web.ops name the admin helper has no operation for (ext checks the rest).
func unknownPageOps(r ext.Reader, dir string) []string {
	data, err := r.ReadFile(filepath.Join(dir, ext.ManifestFile))
	if err != nil {
		return nil
	}
	m, err := ext.Parse(data, dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, name := range m.PageOps() {
		// only a core namespace's op is the helper's; an extension's is Check's to judge
		if ns, _, _ := strings.Cut(name, "."); !slices.Contains(ops.CoreNamespaces(), ns) {
			continue
		}
		if _, ok := ops.Lookup(name); !ok && ext.IsOpName(name) {
			out = append(out, fmt.Sprintf("extension %s: web.ops: %s is not an operation of this abox's admin helper", m.ID, name))
		}
	}
	return out
}

// failed: nothing could be read: one problem and no note.
func failed(problem string) *ext.Validation {
	return &ext.Validation{Problems: []string{problem}, Notes: []string{}}
}

// ownIDs: the release tree's first-party ids (none on a client: the box checks them).
func ownIDs(ctx context.Context, e *cli.Env) []string {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil
	}
	cat, _ := apply.Catalog(e.FS, apply.SourceTree(e.Getenv, p), p)
	var own []string
	for _, id := range cat.IDs() {
		if cat[id].Origin == ext.OriginAbox {
			own = append(own, id)
		}
	}
	return own
}
