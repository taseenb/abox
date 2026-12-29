package config

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
)

// The client runs show and validate as passthrough and edit on the box's terminal (`ssh -t`).

func isFile(e *cli.Env, path string) bool {
	info, err := e.FS.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func showCommand() *cli.Command {
	type request struct {
		deployed bool
		file     string
	}
	return cli.Define(cli.Spec{
		Path:    []string{"config", "show"},
		Summary: "print config.json, or the copy the box runs",
		Long:    "From a client, it prints the box's file, not this machine's.",
		Examples: []string{
			"abox config show --deployed",
		},
		Where:  cli.OnBox,
		Remote: cli.RemotePassthrough,
		NoJSON: true, // the output is the file itself, already JSON
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.deployed, "deployed", false, "print the copy the box runs (/etc/abox/config.json)")
		fs.StringVar(&r.file, "file", "", "print another config `FILE`")
	}, func(ctx context.Context, e *cli.Env, r *request, _ []string) (cli.Result, error) {
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		e.WarnNoModel(p)
		var path string
		switch {
		case r.deployed:
			path = p.ConfigDeployed
			if !isFile(e, path) {
				return nil, fmt.Errorf("the box has no deployed configuration at %s", path)
			}
		case r.file != "":
			path = r.file
			if !isFile(e, path) {
				return nil, fmt.Errorf("file not found: %s", path)
			}
		default:
			a, err := e.Admin(ctx, p)
			if err != nil {
				return nil, err
			}
			path = a.File
			if !isFile(e, path) {
				return nil, fmt.Errorf("no admin configuration at %s. Run the installer first", path)
			}
		}
		data, err := e.FS.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("could not read %s: %w", path, err)
		}
		return raw(data), nil
	})
}

type Validated struct {
	File     string        `json:"file"`
	Valid    bool          `json:"valid"`
	Rendered bool          `json:"rendered"` // the harness's config rendered from it passed the harness's own check
	Problems []box.Problem `json:"problems,omitempty"`
}

// Human: a valid file (the steps say it under the quiet output; this is --json's object said in words).
func (v *Validated) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "valid: %s (schema %d)\n", v.File, box.ConfigSchemaVersion)
}

func validateCommand() *cli.Command {
	type request struct {
		file     string
		noRender bool
	}
	return cli.Define(cli.Spec{
		Path:    []string{"config", "validate"},
		Summary: "check config.json and the harness's configuration",
		Long:    "Checks config.json against its schema, then has the harness check its configuration, offline.",
		Examples: []string{
			"abox config validate --file ./config.json",
		},
		Where:  cli.OnBox,
		Remote: cli.RemotePassthrough,
	}, func(fs *flag.FlagSet, r *request) {
		fs.StringVar(&r.file, "file", "", "check this `FILE` instead (schema 4 only)")
		fs.BoolVar(&r.noRender, "no-render", false, "check the schema only")
	}, func(ctx context.Context, e *cli.Env, r *request, _ []string) (cli.Result, error) {
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		e.WarnNoModel(p)
		file, render := r.file, r.file == "" && !r.noRender
		if file == "" {
			a, err := e.Admin(ctx, p)
			if err != nil {
				return nil, err
			}
			file = a.File
		}
		if !isFile(e, file) {
			return nil, fmt.Errorf("no config file at %s. Check the path, or run the installer to create the admin configuration", file)
		}
		if e.JSON {
			return validateJSON(ctx, e, p, file, render)
		}
		q, done := e.Quiet()
		return nil, done(validateSteps(ctx, q, p, file, render))
	})
}

// validateSteps: the file's check, then the harness's render (render), each a step ("✓ Valid · …"); a problem is said
// a line each on standard error, exit 1.
func validateSteps(ctx context.Context, e *cli.Env, p box.Paths, file string, render bool) error {
	var bad []string
	e.Step("Checking "+file, func() (bool, string) {
		if _, bad = checkFileOn(e, p, file); bad != nil {
			return false, "Not valid · " + file
		}
		return true, fmt.Sprintf("Valid · %s (schema %d)", file, box.ConfigSchemaVersion)
	})
	if bad != nil {
		fmt.Fprintln(e.Err, strings.Join(bad, "\n"))
		return flow.Exit(1)
	}
	if !render {
		return nil
	}
	var problems []string
	var err error
	e.Step("Checking the harness's configuration made from it", func() (bool, string) {
		if problems, err = renderProblems(ctx, e, p, file); err != nil || problems != nil {
			return false, "Not valid · the harness's configuration made from it"
		}
		return true, "Valid · " + renderedWords(ctx, e, p, file)
	})
	switch {
	case err != nil:
		return err
	case problems != nil:
		fmt.Fprintln(e.Err, strings.Join(problems, "\n"))
		return flow.Exit(1)
	}
	return nil
}

// validateJSON: --json's answer, the object (a problem's too, with exit 1).
func validateJSON(ctx context.Context, e *cli.Env, p box.Paths, file string, render bool) (cli.Result, error) {
	if _, bad := checkFileOn(e, p, file); bad != nil {
		return nil, invalid(e, file, apply.SaidProblems(file, bad))
	}
	res := &Validated{File: file, Valid: true}
	if !render {
		return res, nil
	}
	problems, err := renderProblems(ctx, e, p, file)
	if err != nil {
		return nil, err
	}
	if problems != nil {
		return nil, invalid(e, file, apply.SaidProblems("", problems))
	}
	res.Rendered = true
	return res, nil
}

// renderedWords: what a passed render check says, naming the harness (one without a render has nothing to check).
func renderedWords(ctx context.Context, e *cli.Env, p box.Paths, file string) string {
	id, renders, err := apply.New(ctx, e.Session, p, false).HarnessOfSource(file)
	switch {
	case err != nil:
		return fmt.Sprintf("the harness could not be asked about its render: %v", err)
	case id == "":
		return "no harness configuration to render"
	case !renders:
		return fmt.Sprintf("%s renders no configuration of its own to check", id)
	}
	return fmt.Sprintf("rendered %s configuration (the harness's own checks)", id)
}

func invalid(e *cli.Env, file string, problems []box.Problem) error {
	if err := cli.WriteJSON(e.Out, &Validated{File: file, Problems: problems}); err != nil {
		return err
	}
	return flow.Exit(1)
}

func renderProblems(ctx context.Context, e *cli.Env, p box.Paths, file string) ([]string, error) {
	return apply.New(ctx, e.Session, p, false).CheckRender(file)
}

func editCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"config", "edit"},
		Summary: "edit config.json on the box, then apply it",
		Long: "Opens it as the admin in $VISUAL, $EDITOR or the admin's select-editor choice. abox checks your changes " +
			"and applies them after asking.",
		Examples: []string{
			"abox config edit",
		},
		Where:  cli.OnBox,
		Remote: cli.RemoteInteractive,
		// from the client, through its FIFO path with the remembered password: the apply needs root, and a sudo the
		// edit's own session asked for later would ask on the box each time
		SudoOnBox:    true,
		TerminalOnly: "It opens an editor. Run it from a terminal, without --json or ABOX_NON_INTERACTIVE=1",
		NoJSON:       true,
	}, func(ctx context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		e.WarnNoModel(p)
		a, err := e.Admin(ctx, p)
		if err != nil {
			return nil, err
		}
		if !isFile(e, a.File) {
			return nil, fmt.Errorf("no admin configuration at %s. Run the installer first", a.File)
		}
		ed := &adminfiles.Flow{Env: &e.Env, Admin: a}
		return nil, ed.Run(ctx, adminfiles.Target{
			Path:   a.File,
			LockID: "config",
			Check: func(ctx context.Context, _ []byte) []string {
				if _, bad := checkFileOn(e, p, a.File); bad != nil {
					return bad
				}
				problems, err := renderProblems(ctx, e, p, a.File)
				if err != nil {
					return []string{err.Error()}
				}
				return problems
			},
		})
	})
}
