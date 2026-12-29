package extcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
)

type (
	Entry  = extflow.Entry
	List   = extflow.List
	Status = extflow.Status
)

type typesWritten struct{ file, imports string }

func (t typesWritten) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "wrote the types for an extension's main.ts to %s. Import them with: import type { %s } from \"abox:ext\"\n", t.file, t.imports)
}

type typesRequest struct{ out, dir string }

func typesCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "types"},
		Summary: "print the TypeScript types of an extension's main.ts",
		Long:    "Prints the module \"abox:ext\" for main.ts and a page.",
		Examples: []string{
			"abox ext types --for my-ext --out my-ext/abox-ext.d.ts",
		},
		// the author's tooling: DIR read and FILE written here, never on a box (no remote form: -b is refused)
		Where:  cli.Anywhere,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *typesRequest) {
		fs.StringVar(&r.out, "out", "", "write them to `FILE`")
		fs.StringVar(&r.dir, "for", "", "type `DIR`'s options and exports")
	}, func(ctx context.Context, e *cli.Env, r *typesRequest, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("ext types takes no arguments. Use --for DIR for an extension's own types, --out FILE to write them to a file")
		}
		types, imports := ext.EntryTypes(), "Op, Service, Check, Hook"
		if r.dir != "" {
			var err error
			if types, err = typesFor(ctx, e, filepath.Clean(r.dir)); err != nil {
				return nil, err
			}
			imports = "Ops, Options"
		}
		if r.out == "" {
			_, err := e.Out.Write(types)
			return nil, err
		}
		file := filepath.Clean(r.out)
		if err := e.FS.WriteFile(file, types, 0o644); err != nil {
			return nil, fmt.Errorf("ext types: %w", err)
		}
		return typesWritten{file, imports}, nil
	})
}

// typesFor: ext.EntryTypesFor src's manifest, when src validates as ext validate checks it; else validate's problems,
// printed.
func typesFor(ctx context.Context, e *cli.Env, src string) ([]byte, error) {
	own := ownIDs(ctx, e)
	checked, tree, _ := validateOutside(ctx, e, src, own)
	if !checked.OK {
		return nil, printed(e, (*Validated)(checked))
	}
	m, problems := ext.LoadOutside(ext.FilesReader(src, tree.Files), src, own)
	if m == nil {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	return ext.EntryTypesFor(m)
}
