package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup/setupcli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Install(env *cli.Env, client *remote.Client) {
	env.KnownBox = client.Resolver().Known
	env.Word = setupcli.RunWords(client, nil)
	env.BoxNames = client.Resolver().Names
	env.DefaultBox = client.Resolver().Default
	env.Remote = func(ctx context.Context, e *cli.Env, name string, c *cli.Command, args []string) (cli.Result, error) {
		if c.Remote == cli.RemoteNone { // the author's tooling (ext init, run, preview, types, schema): this machine's files
			return nil, flow.Usagef("%s runs on this machine only, so it takes no box. Run it without -b", c.Name())
		}
		box, err := client.Box(name)
		if err != nil {
			return nil, flow.Usagef("%v", err)
		}
		args = c.BoxArgs(args) // -v goes once, before the verb (Request.From)
		req := remote.Request{From: e, Box: box, Verb: c.Path, Args: args, Root: c.Needs&cli.NeedRoot != 0 || c.SudoOnBox}
		if len(c.ClientSecrets) > 0 {
			if req.Args, req.Stdin, err = clientSecret(e, c.ClientSecrets, args); err != nil {
				return nil, err
			}
			req.StdinApart = req.Stdin != nil && !secretOnStdin(c.ClientSecrets, args)
		}
		mode := c.Remote
		if req.Stdin != nil {
			mode = cli.RemotePassthrough // the secret is on the remote command's standard input, not a terminal's
		}
		// no terminal here, ABOX_NON_INTERACTIVE=1 or a JSON answer: none for the box either (it never asks, it gives its
		// usage error), and the client reads its streams (hints in this machine's form, JSON as the box wrote it)
		json := e.JSON || slices.Contains(args, "--json")
		if none := e.NoTerminalForBox(json); mode == cli.RemoteInteractive && none != "" {
			if c.NeedsTerminal(args) {
				return nil, fmt.Errorf("%s needs a terminal, but %s. %s", strings.Join(c.Path, " "), none, c.TerminalOnly)
			}
			req.NoTerminal = true
		}
		if !c.NamesTheBox {
			e.SayBoxNote()
		}
		switch mode {
		case cli.RemoteDecode:
			req.Mode = remote.ModeDecode
		case cli.RemotePassthrough:
			req.Mode = remote.ModePassthrough
		case cli.RemoteInteractive:
			req.Mode = remote.ModeInteractive
		default:
			return nil, fmt.Errorf("%q has no remote form", c.Name()) // RemoteLocal runs here, RemoteNone is refused above
		}
		s := e.Session
		if req.Mode == remote.ModePassthrough || req.Mode == remote.ModeInteractive && req.NoTerminal {
			// the box's own hints say `sudo abox VERB`; relayed here they name this machine's command (never --json)
			var done func()
			s, done = e.RelayHints(box.Name, !json)
			defer done()
		}
		// e's options go before the verb; without ssh -t this terminal draws the box's spinner (cli.Env.ToBox)
		out, err := client.Exec(ctx, s, req)
		withClient := func(res cli.Result) { statusClient(e, client, box, res) }
		// the box's config.json may have changed: this machine's copy follows it (not after a bare show)
		if err == nil && c.PullsConfig && !(c.ShowsWithoutArgs && onlyFlags(args)) {
			PullAfter(ctx, e, client, box)
		}
		if err != nil {
			if code, ok := remote.ExitCodeOf(err); ok {
				if shown := decodedFailure(e, c, err, withClient); shown {
					return nil, flow.Exit(code) // the box's answer says why (status: an invalid instance manifest)
				}
				if re := (*remote.RemoteError)(nil); errors.As(err, &re) && re.Shown {
					return nil, flow.Exit(code) // the box printed its own error: the code alone
				}
				return nil, &flow.ExitError{Code: code, Err: err}
			}
			return nil, err
		}
		if c.Remote == cli.RemoteDecode {
			res, err := c.Decode(out.Stdout)
			if err == nil {
				withClient(res)
			}
			return res, err
		}
		return nil, nil
	}
}

// onlyFlags: no word in args but flags.
func onlyFlags(args []string) bool {
	return !slices.ContainsFunc(args, func(a string) bool { return !strings.HasPrefix(a, "-") })
}

// statusClient: a box's status gets this machine's part (its abox, its box registry and config, the default box, the
// box's address and how it was chosen) and the syncs owed: the box's digests of both against this machine's files and
// its last sync's record. No extra connection.
func statusClient(e *cli.Env, client *remote.Client, b remote.Box, res cli.Result) {
	sd, ok := res.(*diag.StatusData)
	if !ok {
		return
	}
	home := e.Getenv("HOME")
	c := &diag.StatusClient{Version: buildinfo.Version, Box: b.Name, Dest: b.Dest, Chosen: e.BoxChosen, Home: home, Machine: "machine"}
	if runtime.GOOS == "darwin" {
		c.Machine = "Mac"
	}
	if reg, err := client.Resolver().Registry(); err == nil {
		c.Boxes = reg.Path()
	}
	if e.DefaultBox != nil {
		c.Default, _ = e.DefaultBox()
	}
	if file := configsync.HomeTree(home, "").Config; home != "" {
		if info, err := e.FS.Stat(file); err == nil && info.Mode().IsRegular() {
			c.Config = file
		}
	}
	sd.Client = c
	if sd.Sync == nil || home == "" {
		return
	}
	if dir := sd.Sync.AdminDir; dir != "" && ext.CheckAdminDir(dir) != nil {
		return // not a harness's folder: the box's answer names nothing else to read here
	}
	sd.Sync.Owed = configsync.OwedSyncs(e.FS, home, b.Name, sd.Sync.AdminDir, sd.Sync.Config, sd.Sync.Skills)
	sd.Sync.Notice = configsync.Notice(sd.Sync.Owed, e.BoxHint(b.Name))
}

// decodedFailure: a decoded non-zero answer on stdout is shown as a success would be (with this machine's part,
// withClient); false when none.
func decodedFailure(e *cli.Env, c *cli.Command, err error, withClient func(cli.Result)) bool {
	var re *remote.RemoteError
	if c.Remote != cli.RemoteDecode || !errors.As(err, &re) || re.NeverRan || len(bytes.TrimSpace(re.Stdout)) == 0 {
		return false
	}
	res, derr := c.Decode(re.Stdout)
	if derr != nil || res == nil {
		return false
	}
	withClient(res)
	if e.JSON {
		_, _ = e.Out.Write(re.Stdout)
	} else {
		res.Human(e.Out, e.Render)
	}
	return true
}

// clientSecret: a declared secret flag names a file on this machine, or - for stdin: read here and sent on the remote
// command's stdin (after sudo's password), the value becoming - (KEY=-), never a command-line word. One secret per
// command. A secret flag after -- is refused: the box would read it.
func clientSecret(e *cli.Env, flags []cli.SecretFlag, args []string) ([]string, io.Reader, error) {
	out := append([]string(nil), args...)
	var stdin io.Reader
	match := func(a string) (cli.SecretFlag, string, bool, bool) {
		for _, f := range flags {
			for _, dash := range []string{"--", "-"} {
				switch {
				case a == dash+f.Name:
					return f, "", false, true
				case strings.HasPrefix(a, dash+f.Name+"="):
					return f, strings.TrimPrefix(a, dash+f.Name+"="), true, true
				}
			}
		}
		return cli.SecretFlag{}, "", false, false
	}
	for i := 0; i < len(out); i++ {
		a := out[i]
		if a == "--" {
			for _, rest := range out[i+1:] {
				if f, _, _, ok := match(rest); ok {
					return nil, nil, flow.Usagef("--%s after -- would be read on the box. Put it before --", f.Name)
				}
			}
			return out, stdin, nil
		}
		f, value, inline, ok := match(a)
		if !ok {
			continue
		}
		if !inline {
			if i+1 >= len(out) {
				return out, stdin, nil
			}
			i++
			value = out[i]
		}
		key, path, label := "", value, "--"+f.Name
		if f.Keyed {
			var cut bool
			if key, path, cut = strings.Cut(value, "="); !cut || path == "" {
				continue // the box's own words for it
			}
			label += " " + key
		} else if path == "" {
			continue
		}
		if stdin != nil {
			return nil, nil, flow.Usagef("a client sends only one secret to the box, on its standard input. Run the command on the box to pass the others")
		}
		var data []byte
		var err error
		limit, most, shown := secretFileMax, secretFileMax, path
		if f.Keyed {
			limit, most = ext.OpArgMaxLen, ext.OpArgMaxLen+2 // an op argument may end with a line end
		}
		if path == "-" {
			// read whole here: the box's stdin starts with sudo's password
			shown = "standard input"
			if data, err = io.ReadAll(io.LimitReader(e.In, int64(most)+1)); err == nil && len(data) > most {
				err = sys.ErrTooLarge
			}
		} else {
			if rest, ok := strings.CutPrefix(path, "~/"); ok {
				path = filepath.Join(e.Getenv("HOME"), rest)
			}
			data, err = e.FS.ReadFileLimit(path, int64(most))
		}
		if errors.Is(err, sys.ErrTooLarge) {
			return nil, nil, flow.Usagef("%s: %s is longer than %d bytes", label, shown, limit)
		}
		if err != nil {
			return nil, nil, flow.Usagef("%s: cannot read %s on this machine: %v", label, shown, err)
		}
		stdin = bytes.NewReader(data)
		sent := "-"
		if f.Keyed {
			sent = key + "=-"
		}
		if inline {
			out[i] = a[:strings.Index(a, "=")+1] + sent
		} else {
			out[i] = sent
		}
	}
	return out, stdin, nil
}

// secretFileMax: a --secret-file's size on the box (sys.LoadSecretSource).
const secretFileMax = 1 << 20

func secretOnStdin(flags []cli.SecretFlag, args []string) bool {
	for i, a := range args {
		if a == "--" {
			return false
		}
		for _, f := range flags {
			for _, dash := range []string{"--", "-"} {
				value, ok := "", false
				switch {
				case a == dash+f.Name && i+1 < len(args):
					value, ok = args[i+1], true
				case strings.HasPrefix(a, dash+f.Name+"="):
					value, ok = strings.TrimPrefix(a, dash+f.Name+"="), true
				}
				if ok && (value == "-" || strings.HasSuffix(value, "=-")) {
					return true
				}
			}
		}
	}
	return false
}
