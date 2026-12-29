package extcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
)

type Initialised struct {
	Dir      string   `json:"dir"`
	ID       string   `json:"id"`
	Version  string   `json:"version"`
	Provides string   `json:"provides,omitempty"`
	Files    []string `json:"files"`
	// hello: the scaffold has the op hello, which ext run runs here
	hello bool
}

func (i *Initialised) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "created the extension %s %s in %s:\n", i.ID, i.Version, i.Dir)
	for _, f := range i.Files {
		fmt.Fprintln(w, "  "+f)
	}
	fmt.Fprintf(w, "Next: edit the files. Each file explains what it does.\nCheck the extension with `abox ext validate %s`.\n", i.Dir)
	if i.hello {
		fmt.Fprintf(w, "Run its op on this machine, with no box: `abox ext run %s op hello`.\n", i.Dir)
	}
	if i.Provides != "" {
		fmt.Fprintf(w, "Run its tests on this machine with `npm test` in %s. They need Node 26, not a box.\n", i.Dir)
	}
	fmt.Fprintf(w, "Then add it to a box you can wipe: `abox -b BOX ext add --from %s`\n", i.Dir)
}

func initCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "init"},
		Args:    "DIR",
		Summary: "create an extension folder",
		Long:    "Writes extension.json, main.ts (op hello) and icon.png into DIR, new or empty. No box, no root.",
		Examples: []string{
			"abox ext init my-ext --service --typecheck",
		},
		Where: cli.Anywhere,
	}, func(fs *flag.FlagSet, req *initRequest) {
		fs.StringVar(&req.id, "id", "", "the extension's `ID` (default: DIR's name)")
		fs.BoolVar(&req.variant.Service, "service", false, "add a service and its check")
		fs.BoolVar(&req.variant.Compose, "compose", false, "add a compose.yaml")
		fs.BoolVar(&req.variant.Page, "page", false, "add a web page (page.ts)")
		fs.BoolVar(&req.variant.Skill, "skill", false, "add a skill for the agents (skills/ID/SKILL.md)")
		fs.BoolVar(&req.variant.Typecheck, "typecheck", false, "add the files that typecheck main.ts")
		fs.Var(&req.provides, "provides", "serve the contract `K` ("+strings.Join(ext.InitContracts(), ", ")+"), with tests (Node 26, npm test)")
	}, func(ctx context.Context, e *cli.Env, req *initRequest, args []string) (cli.Result, error) {
		if len(args) != 1 {
			return nil, flow.Usagef("ext init takes the new extension's folder")
		}
		if req.provides.times > 1 {
			return nil, flow.Usagef("ext init takes --provides once, not %d times", req.provides.times)
		}
		variant := req.variant
		variant.Provides = req.provides.value
		if err := variant.Check(); err != nil {
			return nil, flow.Usagef("ext init: %v", err)
		}
		id := req.id
		dir := filepath.Clean(args[0])
		if id == "" {
			id = filepath.Base(dir)
		}
		if !ext.IsID(id) {
			return nil, flow.Usagef("ext init: %q is not a valid extension id. An id has 2 to 32 lowercase letters, digits and dashes, "+
				"and starts with a letter. Name the folder after the id, or pass --id", id)
		}
		fresh, err := emptyOrMissing(e, dir)
		if err != nil {
			return nil, err
		}
		files, err := variant.Files(id, buildinfo.Version)
		if err != nil {
			return nil, fmt.Errorf("ext init: %w", err)
		}
		tree := map[string][]byte{}
		for _, f := range files {
			tree[f.Path] = f.Data
		}
		if v := ext.ValidateOutside(ext.FilesReader(dir, tree), dir, ownIDs(ctx, e)); !v.OK {
			return nil, fmt.Errorf("ext init: an extension with the id %s would not pass abox ext validate, so nothing was written:\n%s",
				id, strings.Join(v.Problems, "\n"))
		}
		if fresh {
			if err := e.FS.EnsureDir(dir, 0o755); err != nil {
				return nil, fmt.Errorf("ext init: %w", err)
			}
		}
		out := &Initialised{Dir: dir, ID: id, Version: "0.1.0", Provides: variant.Provides}
		if m, err := ext.Parse(tree[ext.ManifestFile], dir); err == nil {
			_, out.hello = m.Ops["hello"]
		}
		for _, f := range files {
			path := filepath.Join(dir, filepath.FromSlash(f.Path))
			if sub := filepath.Dir(path); sub != dir {
				if err := e.FS.EnsureDir(sub, 0o755); err != nil {
					return nil, fmt.Errorf("ext init: %w", err)
				}
			}
			mode := fs.FileMode(0o644)
			if f.Exec {
				mode = 0o755
			}
			if err := e.FS.WriteFile(path, f.Data, mode); err != nil {
				return nil, fmt.Errorf("ext init: %w", err)
			}
			out.Files = append(out.Files, f.Path)
		}
		return out, nil
	})
}

type initRequest struct {
	id       string
	variant  ext.Init
	provides onceFlag
}

// onceFlag: a flag's value, and how many times it was given (ext init's --provides is given once).
type onceFlag struct {
	value string
	times int
}

func (f *onceFlag) String() string { return f.value }

func (f *onceFlag) Set(v string) error {
	f.value, f.times = v, f.times+1
	return nil
}

func emptyOrMissing(e *cli.Env, dir string) (fresh bool, err error) {
	info, err := e.FS.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("ext init: %w", err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("ext init: %s exists and is not a folder", dir)
	}
	entries, err := e.FS.ReadDir(dir)
	if err != nil {
		return false, fmt.Errorf("ext init: %w", err)
	}
	if len(entries) > 0 {
		return false, fmt.Errorf("ext init: %s is not empty. Give a new or empty folder", dir)
	}
	return false, nil
}
