// Package diag registers `abox status`, the doctor and `abox run` (the report is cli/internal/diag).
package diag

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
)

func Commands() []*cli.Command {
	return []*cli.Command{statusCommand(), doctorCommand(), runCommand()}
}

// statusCommand is `abox status`, read-only. On the box it needs no root (the run state then says it needs root); a
// client runs it with sudo on the box and renders it itself, so its hints name the client's commands.
func statusCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"status"},
		Summary: "show the box: harness, agents, runs, spend, models, extensions",
		Long:    "Problems come last, each with the command that fixes it. From a client, it runs with sudo on the box.",
		Examples: []string{
			"abox -b prod status -v",
		},
		Where:       cli.OnBox,
		Remote:      cli.RemoteDecode,
		Decode:      cli.DecodeAs[*diag.StatusData],
		SudoOnBox:   true,
		NamesTheBox: true,
	}, func(ctx context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		e.WarnNoModel(p)
		adminConfig := ""
		if admin, err := e.Admin(ctx, p); err == nil {
			adminConfig = admin.File
		}
		data := diag.Collect(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot(), adminConfig)
		if data.Manifest.State == "invalid" {
			if e.JSON {
				out, err := json.Marshal(data)
				if err != nil {
					return nil, err
				}
				_, _ = e.Out.Write(render.EscapeJSON(append(out, '\n')))
			} else {
				fmt.Fprint(e.Out, diag.Render(data, e.Render).Text)
			}
			return nil, flow.Exit(1)
		}
		return data, nil
	})
}

// doctorCommand: --fix repairs first, quiet (doctorfix.go). A human run writes $ABOX_LOG_DIR/doctor-<UTC>.log (and
// latest-doctor.log); --json prints the report indented, no log, but the install's (--after-install --json): its counts
// are read from the JSON, its report goes to standard error (the install's details) and to the log as a human run's.
// A failed check exits 1.
func doctorCommand() *cli.Command {
	type request struct {
		fix, json, afterInstall bool
	}
	return cli.Define(cli.Spec{
		Path:    []string{"doctor"},
		Summary: "check the install, and repair safe drift with --fix",
		Long:    "Checks the box, from its platform to its backups. abox logs shows the last run's output.",
		Examples: []string{
			"sudo abox doctor --fix",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemotePassthrough,
		// its own --json: the object indented, not the framework's one line
		NoJSON: true,
		// --fix's repairs are steps: from a client, its terminal draws their spinner
		Progress: true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.fix, "fix", false, "repair safe drift first (ownership, modes, units, configuration), then check")
		fs.BoolVar(&r.json, "json", false, "print JSON")
		fs.BoolVar(&r.afterInstall, "after-install", false, cli.HiddenFlag+"the install's check: a code host's credential not set yet is a warning")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) > 0 {
			return nil, flow.Usagef("doctor does not take %s", args[0])
		}
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		opt := diag.DoctorOptions{Fix: r.fix, JSON: r.json, AfterInstall: r.afterInstall, ProbeProgram: e.ProbeProgram(p)}
		if admin, err := e.Admin(ctx, p); err == nil {
			opt.AdminUser, opt.AdminHome = admin.User, admin.Home
		}
		root := e.IsRoot != nil && e.IsRoot()
		s := e.Session
		var log io.Writer
		path := ""
		// jsonOnly: the JSON is all (the install's --json run keeps the report a human reads, and the log)
		jsonOnly := r.json && !r.afterInstall
		if jsonOnly {
			// under --json the report alone is the output
			s.Out = e.Err
		} else {
			var file io.WriteCloser
			path, file, err = diag.OpenLog(ctx, e.Session, p, root)
			if err != nil {
				return nil, err
			}
			defer func() { _ = file.Close() }()
			log = file
			shown := e.Out
			if r.json {
				shown = e.Err
			}
			s.Out = io.MultiWriter(shown, file)
			s.Err = s.Out
			// the checks print as they run: a run cut short leaves what it checked on screen and in the log
			opt.Live = s.Out
		}
		opt.CommandCheck = engine.CommandCheckOf
		d := diag.NewDoctor(ctx, s, p, root, opt)
		if r.fix {
			if err := repair(e, d, log, r.json); err != nil {
				fmt.Fprintf(s.Err, "abox: %v\n", err)
				return nil, flow.Exit(1)
			}
		}
		report := d.Run()
		if !jsonOnly {
			var buf bytes.Buffer
			report.Summary(&buf)
			if report.Failed() {
				fmt.Fprintf(&buf, "\nRun sudo abox doctor --fix to repair safe drift.\nThis check's log:         %s\nInstall logs:             %s\n",
					path, p.LogDir)
			}
			_, _ = s.Out.Write(buf.Bytes())
		}
		if r.json {
			if _, err := e.Out.Write(report.JSON()); err != nil {
				return nil, err
			}
		}
		if report.Failed() {
			return nil, flow.Exit(1)
		}
		return nil, nil
	})
}

func runCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"run"},
		Summary: "run one cycle of the daemon now",
		Long:    "Runs agentd --once as the service account. A dry run writes nothing to the repository host.",
		Examples: []string{
			"sudo abox run --dry-run --thread acme/web#7",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemotePassthrough,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *diag.CycleOptions) {
		fs.BoolVar(&r.DryRun, "dry-run", false, "list what each waiting /abox mention would do")
		fs.BoolVar(&r.IgnorePause, "ignore-pause", false, "run even on standby")
		fs.StringVar(&r.Repo, "repo", "", "only `OWNER/REPO`")
		fs.StringVar(&r.Thread, "thread", "", "act as if a bare /abox was posted on `THREAD`")
	}, func(ctx context.Context, e *cli.Env, r *diag.CycleOptions, _ []string) (cli.Result, error) {
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		if err := diag.DeployedConfigError(e.FS, p); err != nil {
			return nil, err
		}
		e.WarnNoModel(p)
		if err := e.Require(cli.NeedInstalled, "run"); err != nil {
			return nil, err
		}
		code, err := diag.Cycle(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot(), *r)
		if err != nil {
			return nil, err
		}
		if code != 0 {
			return nil, flow.Exit(code)
		}
		return nil, nil
	})
}
