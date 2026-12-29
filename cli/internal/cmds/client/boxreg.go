// Package client holds the client-only commands: the box registry, `disconnect`, and Install.
package client

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// RegisterBoxes adds the box registry's commands; they never act on a box.
func RegisterBoxes(reg *cli.Registry) {
	reg.Add(addCommand(), listCommand(), showCommand(), removeCommand(), purgeCommand(), defaultCommand())
}

func nameOrDefault(reg *remote.Registry, args []string) (string, error) {
	if len(args) == 1 {
		return args[0], nil
	}
	if name := reg.Default(); name != "" {
		return name, nil
	}
	return "", flow.Usagef("no default box. Name one with -b BOX, or set one with abox default NAME. Run abox list to see the registered boxes")
}

// boxItems: the registered boxes as a choice: the default first, marked, then the others by name.
func boxItems(boxes []remote.Box, def string) []ui.Item {
	items := make([]ui.Item, 0, len(boxes))
	for _, b := range boxes {
		item := ui.Item{Name: b.Name, Note: render.Line("ssh " + b.Dest)}
		if b.Name == def {
			item.Note += " · the default"
			items = append([]ui.Item{item}, items...)
			continue
		}
		items = append(items, item)
	}
	return items
}

func registry(e *cli.Env) (*remote.Registry, error) {
	path, err := remote.ConfigPath(e.Getenv)
	if err != nil {
		return nil, err
	}
	return remote.Load(e.FS, path)
}

type BoxInfo struct {
	remote.Box
	Default bool `json:"default,omitempty"`
}

func (b BoxInfo) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "  Name:      %s\n  Reached:   ssh %s\n", b.Name, b.Dest)
	if b.WebPort != 0 {
		fmt.Fprintf(w, "  Web port:  %d\n", b.WebPort)
	}
	if b.Default {
		fmt.Fprintf(w, "  Default:   yes\n")
	}
}

type BoxList struct {
	Boxes   []remote.Box `json:"boxes"`
	Default string       `json:"default,omitempty"`
	// Kept: boxes that are not registered any more, but left data on this machine.
	Kept []string `json:"kept,omitempty"`
}

func (l BoxList) Human(w io.Writer, _ *render.Renderer) {
	if len(l.Kept) > 0 {
		defer fmt.Fprintf(w, "\nThis machine still keeps data for boxes that are not registered: %s. Run abox purge NAME to delete it\n", strings.Join(l.Kept, ", "))
	}
	if len(l.Boxes) == 0 {
		fmt.Fprintln(w, "no boxes are registered. Add one with abox add NAME user@host")
		return
	}
	tbl := render.Table{}
	tbl.Row("  NAME", "DESTINATION", "WEB PORT")
	for _, b := range l.Boxes {
		port := "-"
		if b.WebPort != 0 {
			port = strconv.Itoa(b.WebPort)
		}
		mark := "  "
		if b.Name == l.Default {
			mark = "* "
		}
		tbl.Row(mark+b.Name, b.Dest, port)
	}
	_ = tbl.Write(w)
}

type addRequest struct{ webPort int }

func addCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"add"},
		Args:    "NAME DESTINATION",
		Summary: "register a box this machine can reach over SSH",
		Long:    "DESTINATION is anything ssh accepts, such as user@host:port or an alias from ~/.ssh/config.",
		Examples: []string{
			"abox add home pi@10.0.0.7:2222 --web-port 50000",
		},
		Where: cli.OnClient,
	}, func(fs *flag.FlagSet, r *addRequest) {
		fs.IntVar(&r.webPort, "web-port", 0, "the web tunnel's local `PORT` (default: the next free one)")
	}, func(_ context.Context, e *cli.Env, r *addRequest, args []string) (cli.Result, error) {
		if len(args) != 2 {
			return nil, flow.Usagef("add needs a NAME and a DESTINATION, got %d argument(s)", len(args))
		}
		reg, err := registry(e)
		if err != nil {
			return nil, err
		}
		box := remote.Box{Name: args[0], Dest: args[1], WebPort: r.webPort}
		if err := reg.Add(box, e.Registry.HasWord); err != nil {
			return nil, err
		}
		if err := reg.Save(); err != nil {
			return nil, err
		}
		return &Added{BoxInfo: BoxInfo{Box: box, Default: reg.Default() == box.Name}}, nil
	})
}

type Added struct {
	BoxInfo
}

func (a *Added) Human(w io.Writer, r *render.Renderer) {
	fmt.Fprintf(w, "box %s registered (ssh %s)\n", a.Name, a.Dest)
	if a.Default {
		fmt.Fprintf(w, "it is the default box: box commands go to it when no box is named. Change it with abox default NAME\n")
	}
	fmt.Fprintf(w, "Next, run abox -b %s version. On the first connection, ssh asks about the host key if it is new.\n", a.Name)
}

func listCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"list"},
		Summary: "list the registered boxes (the default one marked *)",
		Examples: []string{
			"abox list --json",
		},
		Where: cli.OnClient,
	}, func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		reg, err := registry(e)
		if err != nil {
			return nil, err
		}
		list := BoxList{Boxes: reg.Boxes(), Default: reg.Default()}
		for _, name := range remote.Kept(e.Session) {
			if _, ok := reg.Get(name); !ok {
				list.Kept = append(list.Kept, name)
			}
		}
		return list, nil
	})
}

func showCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"show"},
		Args:    "[NAME]",
		Summary: "show a registered box (without NAME, the default box)",
		Examples: []string{
			"abox show home",
		},
		Where: cli.OnClient,
	}, func(_ context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("show takes one NAME, or none for the default box")
		}
		reg, err := registry(e)
		if err != nil {
			return nil, err
		}
		name, err := nameOrDefault(reg, args)
		if err != nil {
			return nil, err
		}
		box, ok := reg.Get(name)
		if !ok {
			return nil, fmt.Errorf("no box named %q. Run abox list to see the registered boxes", name)
		}
		return BoxInfo{Box: box, Default: reg.Default() == box.Name}, nil
	})
}

type removeRequest struct{ purge bool }

func removeCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"remove"},
		Args:    "[NAME]",
		Summary: "forget a registered box (the box itself is untouched)",
		Long:    "Without NAME, it asks on a terminal, else it forgets the default box.",
		Examples: []string{
			"abox remove spare",
		},
		Where: cli.OnClient,
	}, func(fs *flag.FlagSet, r *removeRequest) {
		fs.BoolVar(&r.purge, "purge", false, "also delete the data this machine keeps for it")
	}, func(ctx context.Context, e *cli.Env, r *removeRequest, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("remove takes one NAME, or none for the default box")
		}
		reg, err := registry(e)
		if err != nil {
			return nil, err
		}
		var name string
		if len(args) == 0 && cli.CanAsk(e) {
			name, err = cli.Need(ctx, e, args, 0, "box", nil, func() ([]ui.Item, error) {
				return boxItems(reg.Boxes(), reg.Default()), nil
			})
		} else {
			name, err = nameOrDefault(reg, args)
		}
		if err != nil {
			return nil, err
		}
		if err := reg.Remove(name); err != nil {
			return nil, err
		}
		if err := reg.Save(); err != nil {
			return nil, err
		}
		if !r.purge {
			_, _ = remote.SudoAgent(e.Getenv).Forget(name) // its remembered sudo password goes with it (best effort)
			return cli.Say("removed the box %s from this machine's registry. The box itself is not changed", name), nil
		}
		if _, err := remote.PurgeKept(e.Session, name); err != nil {
			return nil, fmt.Errorf("the box %s is removed from this machine's registry, but its data here was not deleted: %w", name, err)
		}
		return cli.Say("removed the box %s from this machine's registry, and the data this machine kept for it. The box itself is not changed", name), nil
	})
}

func purgeCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"purge"},
		Args:    "NAME",
		Summary: "delete the data this machine keeps for a box",
		Long:    "It works for a removed box too. The box does not change.",
		Examples: []string{
			"abox purge spare",
		},
		Where: cli.OnClient,
	}, func(_ context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 1 {
			return nil, flow.Usagef("purge needs the NAME of one box, got %d argument(s)", len(args))
		}
		deleted, err := remote.PurgeKept(e.Session, args[0])
		if err != nil {
			return nil, err
		}
		if !deleted {
			return cli.Say("this machine keeps no data for %s", args[0]), nil
		}
		return cli.Say("deleted the data this machine kept for %s. The box itself is not changed", args[0]), nil
	})
}

type DefaultBox struct {
	Default *string `json:"default"`
	note    string
}

func (d DefaultBox) Human(w io.Writer, _ *render.Renderer) {
	if d.note != "" {
		fmt.Fprintln(w, d.note)
		return
	}
	if d.Default != nil {
		fmt.Fprintln(w, *d.Default)
	}
}

type defaultRequest struct{ unset bool }

func defaultCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"default"},
		Args:    "[NAME]",
		Summary: "show, set or clear the default box",
		Long: "Box commands go to the default box when neither -b BOX nor ABOX_BOX (in the environment or ./.env) names " +
			"one. The first box you add becomes the default.",
		Examples: []string{
			"abox default home",
		},
		Where: cli.OnClient,
	}, func(fs *flag.FlagSet, r *defaultRequest) {
		fs.BoolVar(&r.unset, "unset", false, "clear the default box")
	}, func(_ context.Context, e *cli.Env, r *defaultRequest, args []string) (cli.Result, error) {
		if len(args) > 1 || (r.unset && len(args) == 1) {
			return nil, flow.Usagef("default takes one NAME, or --unset, or nothing")
		}
		reg, err := registry(e)
		if err != nil {
			return nil, err
		}
		switch {
		case r.unset:
			reg.ClearDefault()
			if err := reg.Save(); err != nil {
				return nil, err
			}
			return DefaultBox{note: "no default box: name one with -b BOX or ABOX_BOX"}, nil
		case len(args) == 1:
			if err := reg.SetDefault(args[0]); err != nil {
				return nil, err
			}
			if err := reg.Save(); err != nil {
				return nil, err
			}
			name := args[0]
			return DefaultBox{Default: &name, note: fmt.Sprintf("box %s is the default box", name)}, nil
		}
		name := reg.Default()
		if name == "" {
			if e.JSON {
				return DefaultBox{}, nil
			}
			return nil, fmt.Errorf("no default box. Set one with abox default NAME, or run abox list to see the registered boxes")
		}
		return DefaultBox{Default: &name}, nil
	})
}
