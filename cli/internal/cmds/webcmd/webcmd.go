// Package webcmd holds the web UI commands as the client runs them: `abox -b BOX web` opens the SSH tunnel, logs you in
// and holds it. The UI is reached only through the tunnel: no inbound port.
package webcmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Register(reg *cli.Registry, client *remote.Client) {
	w := &web{client: client}
	reg.Add(w.tunnelCommand(), w.closeCommand(), w.statusCommand(), switchCommand("enable"), switchCommand("disable"))
}

type web struct{ client *remote.Client }

// The JSON is the box's field for field (nullable ones are pointers), so different releases still read each other.
type Status struct {
	Installed     bool    `json:"installed"`
	EnabledChoice bool    `json:"enabled_choice"`
	Active        string  `json:"active"`
	Enabled       string  `json:"enabled"`
	Port          int     `json:"port"`
	Listening     bool    `json:"listening"`
	Version       *string `json:"version"`
}

func (s Status) Human(w io.Writer, r *render.Renderer) {
	fmt.Fprint(w, "abox web\n\n")
	s.unit(w, r, "")
	fmt.Fprintf(w, "\n  A login link: %s\n", r.Hint(true, "web"))
}

// unit: the box's web unit, its port and build; box names the box when a client shows them (the port is the box's).
func (s Status) unit(w io.Writer, r *render.Renderer, box string) {
	if !s.Installed {
		fmt.Fprintf(w, "  Unit:       abox-web.service is not installed (%s)\n", r.Hint(true, "doctor --fix"))
	} else {
		active := s.Active
		if active == "" || active == "unknown" {
			active = "inactive"
		}
		enabled := s.Enabled
		if enabled == "" {
			enabled = "unknown"
		}
		fmt.Fprintf(w, "  Unit:       %-18s %-10s %s\n", "abox-web.service", active, enabled)
	}
	if s.Listening {
		version := ""
		if s.Version != nil {
			version = *s.Version
		}
		on := ""
		if box != "" {
			on = " on " + box
		}
		fmt.Fprintf(w, "  Listening:  127.0.0.1:%d%s (healthz ok, abox %s)\n", s.Port, on, version)
	} else {
		of := ""
		if box != "" {
			of = box + "'s "
		}
		fmt.Fprintf(w, "  Listening:  nothing answers on %s127.0.0.1:%d\n", of, s.Port)
	}
	if s.EnabledChoice {
		fmt.Fprintln(w, "  Choice:     on")
	} else {
		fmt.Fprintf(w, "  Choice:     off (%s)\n", r.Hint(true, "web enable"))
	}
}

// ClientStatus is web status from a client: what holds the box's local web port (the tunnel; null: nothing), then the
// box's own answer, its fields unchanged.
type ClientStatus struct {
	Status
	Tunnel *remote.TunnelState `json:"tunnel"`

	block tunnelBlock
}

func (c ClientStatus) Human(w io.Writer, r *render.Renderer) {
	c.block.Human(w, r)
	fmt.Fprintln(w)
	c.Status.unit(w, r, c.block.box)
}

func (w *web) statusCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"web", "status"},
		Summary: "show the web tunnel and the UI's service",
		Long:    "From a client: first, what holds the box's local web port.",
		Examples: []string{
			"abox -b prod web status",
		},
		Where:  cli.OnBox,
		Remote: cli.RemoteLocal,
		// on a box `sudo abox web status` reads its unit (boxStatus); through a client it adds the tunnel
		BoxForm: true,
	}, func(ctx context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		if e.BoxName == "" {
			return boxStatus(ctx, e)
		}
		return w.clientStatus(ctx, e)
	})
}

func (w *web) clientStatus(ctx context.Context, e *cli.Env) (cli.Result, error) {
	w.assignPorts(ctx, e)
	box, err := w.client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	var st Status
	if err := w.decodeFrom(ctx, e, box, []string{"web", "status"}, false, &st); err != nil {
		return nil, err
	}
	port := localPort(box)
	boxes, _ := w.client.Boxes()
	held := remote.TunnelAt(ctx, e.Session, boxes, box, port)
	return ClientStatus{Status: st, Tunnel: held, block: newTunnelBlock(box.Name, held, e.Now())}, nil
}

type tunnelRequest struct {
	print, noLogin, detach bool
	open                   string
}

func (w *web) tunnelCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"web"},
		Summary: "open the box's web UI and log in",
		Long: "Opens an SSH tunnel and a login link (works once, 5 minutes), until Ctrl-C or abox web close. " +
			"With several boxes and none named: one page of all. On the box: the tunnel's command and link.",
		Examples: []string{
			"abox -b prod web --detach",
		},
		Where:  cli.OnBox,
		Remote: cli.RemoteLocal,
		// on a box `sudo abox web` mints the link (boxLink); through a client it opens the tunnel
		BoxForm:     true,
		BoxOptional: true, // with none named: the page of all the boxes (all.go)
		NamesTheBox: true,
	}, func(fs *flag.FlagSet, r *tunnelRequest) {
		fs.BoolVar(&r.print, "print", false, "print the login link, not open it")
		fs.BoolVar(&r.noLogin, "no-login", false, "open the page without a new login")
		fs.BoolVar(&r.detach, "detach", false, "keep the tunnel open in the background")
		fs.StringVar(&r.open, "open", "", "open `PATH` after login: /tasks/KEY, /settings/x/ID, /config/extensions?op=ID.NAME")
	}, w.runTunnel)
}

func (w *web) decodeFrom(ctx context.Context, e *cli.Env, box remote.Box, verb []string, root bool, into any) error {
	out, err := w.client.Exec(ctx, e.Session, remote.Request{From: e, Box: box, Verb: verb, Mode: remote.ModeDecode, Root: root})
	if err != nil {
		return flow.WithExitCode(err)
	}
	if err := json.Unmarshal(out.Stdout, into); err != nil {
		return fmt.Errorf("the box's answer to `abox %s --json` is not what this client expects (a client and a box of very different releases?): %w", verb[0], err)
	}
	return nil
}

func (w *web) runTunnel(ctx context.Context, e *cli.Env, r *tunnelRequest, args []string) (cli.Result, error) {
	if len(args) > 0 {
		return nil, flow.Usagef("web takes no arguments, got %q", args[0])
	}
	if r.open != "" {
		if err := checkOpen(r.open); err != nil {
			return nil, err
		}
	}
	if w.all(e, r) {
		return w.runAll(ctx, e)
	}
	e.SayBoxNote()
	if e.BoxName == "" {
		if !e.OnABox() {
			return nil, cli.NeedsABox("web")
		}
		if r.print || r.noLogin || r.detach {
			return nil, flow.Usagef("--print, --no-login and --detach work only for the tunnel a client opens. Run abox -b BOX web")
		}
		return boxLink(ctx, e, r.open)
	}
	if e.JSON {
		return nil, flow.Usagef("the tunnel has no --json. Use --print to show the login link")
	}
	if r.print && r.noLogin {
		return nil, flow.Usagef("--print and --no-login do not go together. Use one of them")
	}
	w.assignPorts(ctx, e)
	box, err := w.client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	ports, err := w.prepare(ctx, e, box)
	if err != nil {
		return nil, err
	}
	others := w.lookAround(ctx, e, box.Name)
	if err := w.free(ctx, e, box, ports); err != nil {
		var held *remote.PortHeld
		if !errors.As(err, &held) {
			return nil, err
		}
		return w.throughHeld(ctx, e, box, ports, held.State, others, r)
	}

	var grant secret.Secret
	if !r.noLogin {
		if grant, err = w.mint(ctx, e, box, ports.Box); err != nil {
			return nil, err
		}
		defer grant.Destroy()
	}

	if r.detach {
		return w.detached(ctx, e, box, ports, grant, others, r)
	}
	return w.foreground(ctx, e, box, ports, grant, others, r)
}

func (w *web) prepare(ctx context.Context, e *cli.Env, box remote.Box) (remote.Ports, error) {
	var st Status
	if err := w.decodeFrom(ctx, e, box, []string{"web", "status"}, false, &st); err != nil {
		return remote.Ports{}, err
	}
	switch {
	case !st.Installed:
		return remote.Ports{}, fmt.Errorf("%s has no web UI unit. Run sudo abox doctor --fix on the box", box.Name)
	case !st.EnabledChoice:
		return remote.Ports{}, fmt.Errorf("the web UI is turned off on %s. Turn it on with abox -b %s web enable", box.Name, box.Name)
	case !st.Listening:
		return remote.Ports{}, fmt.Errorf("the web UI is not running on %s. Try abox -b %s web enable, or run sudo abox doctor on the box", box.Name, box.Name)
	case st.Port < 1 || st.Port > 65535:
		return remote.Ports{}, fmt.Errorf("%s reports web port %d, which is not a port", box.Name, st.Port)
	}
	return remote.Ports{Local: localPort(box), Box: st.Port}, nil
}

func (w *web) free(ctx context.Context, e *cli.Env, box remote.Box, ports remote.Ports) error {
	boxes, _ := w.client.Boxes()
	return remote.FreePort(ctx, e.Session, boxes, box, ports.Local)
}

// throughHeld: box's local port is held. Box's own tunnel (an abox web in another terminal, or --detach's) takes a
// fresh login link and nothing new opens; anything else is shown with the ways to free it, and the page stays closed.
func (w *web) throughHeld(ctx context.Context, e *cli.Env, box remote.Box, ports remote.Ports, st remote.TunnelState, others *around, r *tunnelRequest) (cli.Result, error) {
	block := newTunnelBlock(box.Name, &st, e.Now())
	if !st.Usable() {
		block.Human(e.Err, e.Render)
		fmt.Fprintln(e.Err)
		if st.Own() {
			return nil, &flow.ExitError{Code: 1, Err: fmt.Errorf("%s's page was not opened: lsof does not name what holds %s, so abox does not send a login link to it", box.Name, hostPort(st.Port))}
		}
		return nil, &flow.ExitError{Code: 1, Err: fmt.Errorf("%s's page was not opened: what holds %s is not a tunnel to %s", box.Name, hostPort(st.Port), box.Name)}
	}
	if r.detach && r.open == "" {
		fmt.Fprintf(e.Err, "the tunnel to %s is already open: nothing new was started\n", box.Name)
		return block, nil
	}
	fmt.Fprintf(e.Err, "the tunnel to %s is already open: the page opens through it\n", box.Name)
	var grant secret.Secret
	if !r.noLogin {
		var err error
		if grant, err = w.mint(ctx, e, box, ports.Box); err != nil {
			return nil, err
		}
		defer grant.Destroy()
	}
	// the held tunnel's switch service is its own: this page switches boxes through abox web, as --detach's does
	w.present(ctx, e, ports.Local, grant, r, w.fragment(box.Name, ports.Local, nil, others)+toPart(r.open), nil)
	if r.print { // standard output holds the link alone
		fmt.Fprintln(e.Err)
		block.Human(e.Err, e.Render)
		return nil, nil
	}
	return block, nil
}

func (w *web) mint(ctx context.Context, e *cli.Env, box remote.Box, boxPort int) (secret.Secret, error) {
	var link struct {
		URL string `json:"url"`
	}
	if err := w.decodeFrom(ctx, e, box, []string{"web"}, true, &link); err != nil {
		return secret.Secret{}, err
	}
	return remote.ParseLoginLink(link.URL, boxPort)
}

func (w *web) foreground(ctx context.Context, e *cli.Env, box remote.Box, ports remote.Ports, grant secret.Secret, others *around, r *tunnelRequest) (cli.Result, error) {
	fmt.Fprintf(e.Err, "opening the tunnel to %s ...\n", box.Name)
	t, err := remote.StartTunnel(ctx, e.Session, box, ports)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	removeSession, err := remote.WriteSession(e.Session, remote.WebSession{PID: os.Getpid(), Box: box.Name, Port: ports.Local,
		Started: e.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		e.Warnf("another abox web cannot tell this session from a tunnel left behind: %v", err)
	}
	defer removeSession()

	sw, err := w.startSwitch(ctx, e, box.Name, ports, nil)
	if err != nil {
		e.Warnf("the page cannot switch boxes or mint fresh links through this command: %v", err)
	} else {
		defer sw.Close()
	}
	w.present(ctx, e, ports.Local, grant, r, w.fragment(box.Name, ports.Local, sw, others)+toPart(r.open), sw)
	fmt.Fprintf(e.Err, "tunnel up: %s (Ctrl-C closes it)\n", remote.BaseURL(ports.Local))
	select {
	case <-ctx.Done():
	case <-t.Done():
	}
	t.Close()
	if ctx.Err() == nil {
		if failure := t.Failure(); failure != nil {
			return nil, fmt.Errorf("the tunnel to %s stopped: %w", box.Name, failure)
		}
	}
	return cli.Say("tunnel to %s closed", box.Name), nil
}

func (w *web) detached(ctx context.Context, e *cli.Env, box remote.Box, ports remote.Ports, grant secret.Secret, others *around, r *tunnelRequest) (cli.Result, error) {
	if _, err := remote.StartDetached(ctx, e.Session, box, ports); err != nil {
		return nil, err
	}
	w.present(ctx, e, ports.Local, grant, r, w.fragment(box.Name, ports.Local, nil, others)+toPart(r.open), nil) // no switch service: it would end with this command
	return cli.Say("the tunnel to %s is open in the background on %s. Close it with abox -b %s web close", box.Name, remote.BaseURL(ports.Local), box.Name), nil
}

// present opens the browser on the page, or prints the link when asked or no browser opens. With a switch service the
// browser opens its one-use start link: the token is in the fragment, never an argument (the opener's is in the process
// list).
func (w *web) present(ctx context.Context, e *cli.Env, port int, grant secret.Secret, r *tunnelRequest, fragment string, sw *switcher) {
	base := remote.BaseURL(port)
	opener := sys.OpenerFor(runtime.GOOS, e.Getenv)
	if sw != nil && !r.print {
		start, err := sw.startURL(base, grant, fragment)
		if err == nil {
			if res, rerr := e.Runner.Run(ctx, sys.Cmd{Name: opener, Args: []string{start}, Timeout: sys.TimeoutOpener}); rerr == nil && res.OK() {
				if !r.noLogin {
					fmt.Fprintln(e.Err, "opened the login link in your browser (it works once, for 5 minutes)")
				}
				return
			}
			sw.dropStart()
			err = fmt.Errorf("could not open a browser with %s", opener)
		}
		if r.noLogin {
			fmt.Fprintf(e.Err, "open %s in your browser\n", base)
			return
		}
		e.Warnf("%v. Here is a login link instead, which works once for 5 minutes:", err)
		_ = sys.PrintLink(e.Out, base, grant, "&"+fragment)
		return
	}
	switch {
	case r.noLogin:
		if res, err := e.Runner.Run(ctx, sys.Cmd{Name: opener, Args: []string{base + "#" + fragment}, Timeout: sys.TimeoutOpener}); err != nil || !res.OK() {
			fmt.Fprintf(e.Err, "open %s in your browser\n", base)
		}
	case r.print:
		_ = sys.PrintLink(e.Out, base, grant, "&"+fragment)
		fmt.Fprintln(e.Err, "that login link works once, for 5 minutes")
	default:
		if err := sys.OpenLink(ctx, e.Runner, opener, base, grant, "&"+fragment); err != nil {
			e.Warnf("%v. Here is a login link instead, which works once for 5 minutes:", err)
			_ = sys.PrintLink(e.Out, base, grant, "&"+fragment)
			return
		}
		fmt.Fprintln(e.Err, "opened the login link in your browser (it works once, for 5 minutes)")
	}
}

func (w *web) closeCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:     []string{"web", "close"},
		Summary:  "close the box's web tunnel",
		Long:     "Another program on the port is named, never stopped.",
		Examples: []string{"abox -b prod web close"},
		Where:    cli.OnBox,
		Remote:   cli.RemoteLocal,
		NoJSON:   true,
	}, w.runClose)
}

func (w *web) runClose(ctx context.Context, e *cli.Env, _ []string) (cli.Result, error) {
	w.assignPorts(ctx, e)
	box, err := w.client.Box(e.BoxName)
	if err != nil {
		return nil, err
	}
	port := localPort(box)
	closed, err := remote.CloseDetached(ctx, e.Session, box)
	if err != nil {
		return nil, err
	}
	if closed {
		return cli.Say("Closed the tunnel to %s (abox web --detach, %s).", box.Name, remote.BaseURL(port)), nil
	}
	boxes, _ := w.client.Boxes()
	st, stopped, err := remote.StopTunnel(ctx, e.Session, boxes, box, port)
	switch {
	case err != nil:
		return nil, err
	case st == nil:
		return newTunnelBlock(box.Name, nil, e.Now()), nil
	case stopped && st.Kind == remote.TunnelLeftover:
		return cli.Say("Closed the tunnel abox left behind on %s (ssh, pid %d).", st.URL, st.PID), nil
	case stopped:
		return cli.Say("Closed the tunnel to %s (abox web, pid %d).", box.Name, st.PID), nil
	}
	newTunnelBlock(box.Name, st, e.Now()).Human(e.Err, e.Render)
	fmt.Fprintln(e.Err)
	return nil, &flow.ExitError{Code: 1, Err: fmt.Errorf("nothing was closed: what holds %s is not a tunnel to %s that web close stops", hostPort(st.Port), box.Name)}
}
