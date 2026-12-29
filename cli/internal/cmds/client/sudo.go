package client

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys/sudoagent"
)

// RegisterSudo adds what remembers a box's sudo password typed here: `remember` (the limit, and what is remembered
// now), `lock` (forget now), and the hidden `sudo-agent` the client starts.
func RegisterSudo(reg *cli.Registry) {
	reg.Add(rememberCommand(), lockCommand(), sudoAgentCommand())
}

const sudoAbout = "abox keeps a typed sudo password in memory, never on disk. Any program running as you can ask for it, " +
	"so run abox lock when you leave."

type Remembered struct {
	Limit      string            `json:"limit"`
	Seconds    int64             `json:"seconds"`
	From       string            `json:"from"`
	Problem    string            `json:"problem,omitempty"`
	Remembered []sudoagent.Entry `json:"remembered"`
	note       string
}

func (r Remembered) Human(w io.Writer, _ *render.Renderer) {
	if r.note != "" {
		fmt.Fprintln(w, r.note)
	}
	if r.Problem != "" {
		fmt.Fprintf(w, "! %s\n", r.Problem)
	}
	if r.Seconds == 0 {
		fmt.Fprintf(w, "A typed sudo password is used for its command only (%s).\n", r.From)
	} else {
		fmt.Fprintf(w, "A typed sudo password is remembered for %s (%s).\n", r.Limit, r.From)
	}
	if len(r.Remembered) == 0 {
		fmt.Fprintln(w, "None is remembered now.")
		return
	}
	fmt.Fprintln(w, "Remembered now:")
	for _, e := range r.Remembered {
		fmt.Fprintf(w, "  %-16s until %s\n", render.Line(e.Box), e.Until.Local().Format("Mon 2 Jan 15:04"))
	}
	fmt.Fprintln(w, "Run abox lock to forget them now.")
}

// Duration words a limit: 48h, 12h30m, 45m.
func Duration(d time.Duration) string {
	d = d.Round(time.Minute)
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case d <= 0:
		return "0"
	case m == 0:
		return fmt.Sprintf("%dh", h)
	case h == 0:
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dh%dm", h, m)
}

func rememberCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:     []string{"remember"},
		Args:     "[DURATION]",
		Summary:  "show or set how long abox remembers a sudo password",
		Long:     sudoAbout + " DURATION (default 48h, at most 720h, 0 for one command) applies to passwords typed from now on.",
		Examples: []string{"abox remember 12h"},
		Where:    cli.OnClient,
	}, func(_ context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("remember takes one DURATION, or nothing")
		}
		note, current := "", remote.NewResolver(e.FS, e.Getenv)
		if len(args) == 1 {
			reg, err := registry(e)
			if err != nil {
				return nil, err
			}
			if err := reg.SetSudoRemember(args[0]); err != nil {
				return nil, flow.Usagef("%v", err)
			}
			if err := reg.Save(); err != nil {
				return nil, err
			}
			note = "Saved. A password remembered before keeps its own limit. Run abox lock to forget it."
			if e.Getenv("ABOX_SUDO_REMEMBER") != "" {
				note += "\n! ABOX_SUDO_REMEMBER is set in your environment and wins over this setting."
			}
		}
		limit, from, problem := remote.RememberFor(e.Getenv, current)
		out := Remembered{Limit: Duration(limit), Seconds: int64(limit / time.Second), From: from, note: note}
		if problem != nil {
			out.Problem = problem.Error()
		}
		list, err := remote.SudoAgent(e.Getenv).List()
		if err != nil {
			return nil, fmt.Errorf("the sudo agent did not answer: %w", err)
		}
		out.Remembered = list
		if out.Remembered == nil {
			out.Remembered = []sudoagent.Entry{}
		}
		return out, nil
	})
}

type Locked struct {
	Box    string `json:"box,omitempty"`
	Forgot int    `json:"forgot"`
}

func (l Locked) Human(w io.Writer, _ *render.Renderer) {
	switch {
	case l.Forgot == 0 && l.Box != "":
		fmt.Fprintf(w, "No sudo password was remembered for %s.\n", render.Line(l.Box))
	case l.Forgot == 0:
		fmt.Fprintln(w, "No sudo password was remembered.")
	case l.Box != "":
		fmt.Fprintf(w, "Forgot the sudo password of %s.\n", render.Line(l.Box))
	case l.Forgot == 1:
		fmt.Fprintln(w, "Forgot the sudo password of 1 box.")
	default:
		fmt.Fprintf(w, "Forgot the sudo passwords of %d boxes.\n", l.Forgot)
	}
}

func lockCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:     []string{"lock"},
		Args:     "[BOX]",
		Summary:  "forget the remembered sudo passwords now (all, or BOX's)",
		Long:     "The next command that needs sudo asks again.",
		Examples: []string{"abox lock box-1"},
		Where:    cli.OnClient,
	}, func(_ context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("lock takes one BOX, or nothing")
		}
		box := ""
		if len(args) == 1 {
			box = args[0]
		}
		n, err := remote.SudoAgent(e.Getenv).Forget(box)
		if err != nil {
			return nil, fmt.Errorf("the sudo agent did not answer: %w", err)
		}
		return Locked{Box: box, Forgot: n}, nil
	})
}

type agentRequest struct{ dir string }

func sudoAgentCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"sudo-agent"},
		Summary: "keep the sudo passwords typed here in memory (started by abox)",
		Where:   cli.OnClient,
		Hidden:  true,
		NoJSON:  true,
	}, func(fs *flag.FlagSet, r *agentRequest) {
		fs.StringVar(&r.dir, "dir", "", cli.HiddenFlag+"the per-user control `DIR`")
	}, func(_ context.Context, e *cli.Env, r *agentRequest, args []string) (cli.Result, error) {
		if len(args) > 0 || r.dir == "" {
			return nil, flow.Usagef("sudo-agent is started by abox: sudo-agent --dir DIR")
		}
		if want, _ := remote.SocketPath(e.Getenv, ""); r.dir != want {
			return nil, flow.Usagef("sudo-agent serves this user's control directory only (%s)", want)
		}
		err := sudoagent.Serve(r.dir, sudoagent.Options{Harden: true})
		if errors.Is(err, sudoagent.ErrRunning) {
			return nil, nil
		}
		return nil, err
	})
}
