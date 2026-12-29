package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `abox config sync`: ~/.abox/config.json, the prompt overrides and the harnesses' admin files (~/.abox/DIR/) against
// the box's deployed copies, three-way per file over syncstate, then the apply. On the box ~/.abox/ is the admin's and
// the last sync is the box's record; from a client it is this machine's record of that box.

// side is the box: this machine (root, in process) or one a client reaches (the hidden verbs over SSH).
type side interface {
	state(ctx context.Context, files bool) (*ops.ConfigSyncState, error)
	write(ctx context.Context, args ops.ConfigWriteArgs) (*ops.ConfigWritten, error)
	name() string
	onBox() bool
}

type syncRequest struct {
	prefer   string
	yes, dry bool
}

// ConfigSynced: what a sync moved (Pushed, Pulled), the backups of what it replaced, and the apply's outcome.
type ConfigSynced struct {
	Box    string   `json:"box"`
	Dir    string   `json:"dir"`
	DryRun bool     `json:"dry_run,omitempty"`
	Pushed []string `json:"pushed"`
	Pulled []string `json:"pulled"`
	// Merged: config.json changed on both sides in different keys, merged per key (then in Pushed and Pulled)
	Merged      bool     `json:"merged,omitempty"`
	Backup      string   `json:"backup,omitempty"`
	LocalBackup string   `json:"local_backup,omitempty"`
	Applied     bool     `json:"applied"`
	Restarted   []string `json:"restarted"`
	Reloaded    []string `json:"reloaded,omitempty"`
}

// Human: what moved, in a line or two, and the backups of what it replaced in one.
func (s *ConfigSynced) Human(w io.Writer, _ *render.Renderer) {
	switch {
	case s.DryRun && len(s.Pushed) == 0 && len(s.Pulled) == 0:
		fmt.Fprintf(w, "config: %s and %s are in sync\n", s.Dir, s.Box)
	case s.DryRun:
		fmt.Fprintf(w, "config: a sync would send %s to %s and bring %d to %s. Nothing was changed\n", render.Count(len(s.Pushed), "file"), s.Box, len(s.Pulled), s.Dir)
		for _, k := range s.Pushed {
			fmt.Fprintf(w, "  -> %s\n", k)
		}
		for _, k := range s.Pulled {
			fmt.Fprintf(w, "  <- %s\n", k)
		}
	case len(s.Pushed) == 0 && len(s.Pulled) == 0:
		fmt.Fprintf(w, "config: %s and %s are in sync\n", s.Dir, s.Box)
	default:
		fmt.Fprintf(w, "config: sent %s to %s and brought %d to %s\n", render.Count(len(s.Pushed), "file"), s.Box, len(s.Pulled), s.Dir)
	}
	if s.Merged {
		fmt.Fprintf(w, "config: %s changed on both sides, so its keys were merged one by one\n", configsync.KeyConfig)
	}
	switch {
	case s.Backup != "" && s.LocalBackup != "":
		fmt.Fprintf(w, "the box's replaced copies are backed up in %s, and this machine's in %s\n", s.Backup, s.LocalBackup)
	case s.Backup != "":
		fmt.Fprintf(w, "the box's replaced copies are backed up in %s\n", s.Backup)
	case s.LocalBackup != "":
		fmt.Fprintf(w, "this machine's replaced copies are backed up in %s\n", s.LocalBackup)
	}
}

func syncCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"config", "sync"},
		Summary: "sync ~/.abox with the box, both ways, then apply it",
		Long: "A file changed on one side goes to the other. A file changed on both sides is asked about, unless " +
			"config.json changed in different keys. Replaced files are backed up first.",
		Examples: []string{
			"abox config sync --prefer box --yes",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *syncRequest) {
		fs.StringVar(&r.prefer, "prefer", "", "the side that wins a conflict: `local` or box")
		fs.BoolVar(&r.yes, "yes", false, "sync without asking (needed without a terminal)")
		fs.BoolVar(&r.dry, "dry-run", false, "show what would change")
	}, func(ctx context.Context, e *cli.Env, r *syncRequest, args []string) (cli.Result, error) {
		if len(args) > 0 {
			return nil, flow.Usagef("config sync takes no arguments")
		}
		if r.prefer != "" && r.prefer != syncstate.PreferLocal && r.prefer != syncstate.PreferBox {
			return nil, flow.Usagef("--prefer is local or box")
		}
		q, done := e.Quiet()
		s, err := sideOf(q, client, "config sync")
		if err != nil {
			return nil, done(err)
		}
		w, err := whereOf(ctx, q)
		if err != nil {
			return nil, done(err)
		}
		res, err := runSync(ctx, q, w, s, r)
		return res, done(err)
	})
}

// runSync runs with e quiet (cli.Env.Quiet): what moves and the question stay visible, the apply is one step and its
// log the details.
func runSync(ctx context.Context, e *cli.Env, w where, s side, r *syncRequest) (cli.Result, error) {
	st, err := s.state(ctx, true)
	if err != nil {
		return nil, err
	}
	boxSideOf(st, s.onBox())
	tree := configsync.HomeTree(w.home, st.AdminDir)
	mine, mineFiles, err := tree.Read(e.FS, true)
	if err != nil {
		return nil, err
	}
	stateFile := configsync.ClientStateFile(w.home, s.name())
	var base syncstate.Manifest
	switch {
	case !s.onBox():
		if base, err = syncstate.Load(e.FS, stateFile); err != nil {
			return nil, err
		}
	case st.Synced != nil:
		base = st.Synced
	default:
		// no sync yet: the deployed set is the last apply, so the admin's changes go to it
		base = st.Files
	}
	dir := filepath.Join(w.home, ".abox")
	out := &ConfigSynced{Box: s.name(), Dir: dir, DryRun: r.dry, Pushed: []string{}, Pulled: []string{}, Restarted: []string{}}
	plan := syncstate.Three(base, mine, st.Files)
	merged, both := mergeConfig(&plan, baseConfigOf(e, st, base, w.home, s.name(), s.onBox()), mine, mineFiles, st)
	out.Merged = merged
	terminal := e.InTTY && !e.JSON
	var ask syncstate.Asker
	if terminal && !r.yes && !r.dry {
		ask = func(key string) (string, error) {
			if key == configsync.KeyConfig && len(both) > 0 {
				fmt.Fprintf(e.Out, "  keys changed on both sides: %s\n", strings.Join(both, ", "))
			}
			for _, l := range conflictDiff(key, mineFiles[key], st.Content[key]) {
				fmt.Fprintf(e.Out, "  %s\n", l)
			}
			return syncstate.Ask(e.Prompt, key, s.name())
		}
	}
	settled, err := syncstate.Resolve(plan, r.prefer, ask)
	switch {
	case errors.Is(err, syncstate.ErrUnresolved):
		return nil, fmt.Errorf("config: %w", err)
	case errors.Is(err, syncstate.ErrCancelled):
		fmt.Fprintln(e.Out, "nothing was synced")
		return nil, flow.Exit(1)
	case errors.Is(err, sys.ErrInterrupted):
		return nil, flow.Exit(130)
	case err != nil:
		return nil, err
	}
	for _, k := range settled.Push {
		if _, ok := mine[k]; !ok && k == configsync.KeyConfig {
			return nil, fmt.Errorf("config: %s is not on this machine, so nothing was synced. Run abox config sync --prefer box to bring the box's copy", tree.Config)
		}
	}
	keepLayout(&settled, mine, mineFiles, st)
	out.Pushed, out.Pulled = nonNil(settled.Push), nonNil(settled.Pull)
	if r.dry {
		if s.onBox() && !e.JSON && len(settled.Pull) == 0 {
			// what the apply would change (the admin's files are what it deploys), asked for: shown
			if err := adminfiles.RunApply(ctx, &e.Shown().Env, "", true, false); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	if moves := len(settled.Push) + len(settled.Pull); moves > 0 && !r.yes {
		if !terminal {
			return nil, fmt.Errorf("config: %s to send to %s and %d to bring here. Nothing was synced, because there is no terminal to ask. Run it again with --yes",
				render.Count(len(settled.Push), "file"), s.name(), len(settled.Pull))
		}
		for _, k := range settled.Push {
			fmt.Fprintf(e.Out, "  -> %s  %s\n", s.name(), syncstate.Way(k, mine))
		}
		for _, k := range settled.Pull {
			fmt.Fprintf(e.Out, "  <- here  %s\n", syncstate.Way(k, st.Files))
		}
		answer, err := e.Prompt.Ask("Sync these changes? [y/N] ")
		if err != nil {
			if errors.Is(err, sys.ErrInterrupted) {
				return nil, flow.Exit(130)
			}
			return nil, err
		}
		if !flow.Yes(answer, false) {
			fmt.Fprintln(e.Out, "nothing was synced")
			return nil, flow.Exit(1)
		}
	}
	// the box's changes first: on the box, the apply reads the admin's files
	if err := pull(ctx, e, w, tree, settled.Pull, st, out); err != nil {
		return nil, err
	}
	change := ops.ConfigWriteArgs{Digest: st.Digest, Put: map[string][]byte{}}
	for _, k := range settled.Push {
		if data, ok := mineFiles[k]; ok {
			change.Put[k] = data
		} else {
			change.Remove = append(change.Remove, k)
		}
	}
	var res *ops.ConfigWritten
	e.Step("Applying the configuration", func() (bool, string) {
		res, err = s.write(ctx, change)
		if err != nil {
			var failed []string
			if res != nil {
				failed = res.ExtensionsFailed
			}
			return false, apply.NotAppliedWords(err, failed)
		}
		return true, "Applied · " + apply.UnitWords(res.Restarted, res.Reloaded)
	})
	if res != nil {
		out.Backup, out.Applied, out.Restarted, out.Reloaded = res.Backup, res.Applied, nonNil(res.Restarted), res.Reloaded
	}
	if err != nil {
		return nil, err
	}
	if !s.onBox() {
		next := settled.Shared(base, mine, st.Files)
		if err := syncstate.Save(e.FS, stateFile, next); err != nil {
			return nil, err
		}
		if err := saveBaseConfig(e, w.home, s.name(), next, mineFiles, st); err != nil {
			return nil, err
		}
		w.give(ctx, e, filepath.Dir(filepath.Dir(stateFile)))
	}
	return out, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// conflictDiff: the two sides of a file changed on both, as `diff -u` (config.json in its pretty JSON form).
func conflictDiff(key string, here, there []byte) []string {
	if key == configsync.KeyConfig {
		here, there = pretty(here), pretty(there)
	}
	lines := func(b []byte) []string {
		if len(b) == 0 {
			return nil
		}
		return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	}
	return apply.UnifiedDiff("here/"+key, "box/"+key, lines(here), lines(there))
}

func pretty(data []byte) []byte {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return data
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return data
	}
	return append(out, '\n')
}

// pull writes the box's files here (a file the box removed is removed), what they replace kept first.
func pull(ctx context.Context, e *cli.Env, w where, tree configsync.Tree, keys []string, st *ops.ConfigSyncState, out *ConfigSynced) error {
	if len(keys) == 0 {
		return nil
	}
	stamp := filepath.Join(w.home, ".abox", "backups", "config-"+syncstate.Stamp(e.Now()))
	for _, k := range keys {
		file, err := tree.Path(k)
		if err != nil {
			return err
		}
		kept, err := syncstate.KeepFile(e.FS, file, filepath.Join(stamp, filepath.FromSlash(k)))
		if err != nil {
			return fmt.Errorf("nothing was synced, because the backup failed: %w", err)
		}
		if kept {
			out.LocalBackup = stamp
		}
	}
	if out.LocalBackup != "" {
		w.give(ctx, e, filepath.Dir(stamp))
	}
	root := filepath.Join(w.home, ".abox")
	for _, k := range keys {
		file, _ := tree.Path(k)
		data, ok := st.Content[k]
		if !ok {
			if _, there := st.Files[k]; there {
				return fmt.Errorf("the box did not send %s", k)
			}
			if err := e.FS.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		if now, err := e.FS.ReadFileLimit(file, configsync.MaxFile); err == nil && bytes.Equal(now, data) {
			continue // as it is here already: not rewritten
		}
		if err := syncstate.EnsureBelow(e.FS, root, filepath.Dir(file)); err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if k == configsync.KeyConfig {
			mode = 0o600
		}
		if err := e.FS.WriteFile(file, data, mode); err != nil {
			return err
		}
		w.give(ctx, e, file)
	}
	return nil
}
