package extcmd

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
)

type schemaWritten struct{ file, version string }

func (s schemaWritten) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "wrote the JSON Schema of the extension manifest for abox %[2]s to %[1]s\n", s.file, s.version)
}

func schemaCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "schema"},
		Summary: "print the extension manifest's JSON Schema, for editors",
		Long:    "abox ext validate is still the real check.",
		Examples: []string{
			"abox ext schema --out extension.schema.json",
		},
		// the author's tooling: FILE written here, never on a box (no remote form: -b is refused)
		Where:  cli.Anywhere,
		NoJSON: true,
	}, func(fs *flag.FlagSet, out *string) {
		fs.StringVar(out, "out", "", "write it to `FILE`")
	}, func(_ context.Context, e *cli.Env, out *string, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("ext schema takes no arguments. Use --out FILE to write the schema to a file")
		}
		data := ext.Schema(buildinfo.Version)
		if *out == "" {
			_, err := e.Out.Write(data)
			return nil, err
		}
		file := filepath.Clean(*out)
		if err := e.FS.WriteFile(file, data, 0o644); err != nil {
			return nil, fmt.Errorf("ext schema: %w", err)
		}
		return schemaWritten{file, buildinfo.Version}, nil
	})
}
