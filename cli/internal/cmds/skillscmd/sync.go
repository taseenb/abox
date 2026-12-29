package skillscmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

// views: a sync's three manifests, keyed SKILL/FILE: the last sync's (kept per box), the local folder's and the box's.
type views struct {
	box, dir, stateFile string
	st                  *ops.SkillsState
	owned               map[string]string
	base, local, far    syncstate.Manifest
	localFiles          map[string][]byte
	farFiles            map[string][]byte
}

func readViews(e *cli.Env, w where, s side, dir string, st *ops.SkillsState) (*views, error) {
	v := &views{box: s.name(), dir: dir, stateFile: stateFile(w, s.name()), st: st, owned: map[string]string{},
		local: syncstate.Manifest{}, far: syncstate.Manifest{}, localFiles: map[string][]byte{}, farFiles: map[string][]byte{}}
	base, err := syncstate.Load(e.FS, v.stateFile)
	if err != nil {
		return nil, err
	}
	v.base = base
	for _, r := range st.Skills {
		if id := skills.ExtensionOf(r.Owner); id != "" {
			v.owned[r.Name] = id
			continue
		}
		for rel, h := range r.Files {
			v.far[r.Name+"/"+rel] = h
			if data, ok := r.Content[rel]; ok {
				v.farFiles[r.Name+"/"+rel] = data
			}
		}
	}
	mine, err := skills.ReadAll(e.FS, dir)
	if err != nil {
		return nil, err
	}
	for _, sk := range mine {
		if id, ok := v.owned[sk.Name]; ok {
			return nil, fmt.Errorf("skill %s in %s belongs to extension %s on %s. Give your skill another name", sk.Name, dir, id, v.box)
		}
		for rel, data := range sk.Files {
			v.local[sk.Name+"/"+rel] = syncstate.Hash(data)
			v.localFiles[sk.Name+"/"+rel] = data
		}
	}
	return v, nil
}

// noFolder: a skill the store's manifest lists with no folder (or no file) on the box.
const noFolder = "no folder on the box"

func skillOf(key string) string { name, _, _ := strings.Cut(key, "/"); return name }

// syncOf: what a sync would do with the skill
func (v *views) syncOf(name string) string {
	pick := func(m syncstate.Manifest) syncstate.Manifest {
		out := syncstate.Manifest{}
		for k, h := range m {
			if skillOf(k) == name {
				out[k] = h
			}
		}
		return out
	}
	p := syncstate.Three(pick(v.base), pick(v.local), pick(v.far))
	switch {
	case p.Empty():
		return "in sync"
	case len(p.Conflicts) > 0 || (len(p.Push) > 0 && len(p.Pull) > 0):
		return "changed on both"
	case len(p.Push) > 0:
		return "changed here"
	}
	return "changed on the box"
}

func (v *views) list() *List {
	out := &List{Box: v.box, Dir: v.st.Dir, Local: v.dir, Skills: []Row{}}
	seen := map[string]bool{}
	for _, r := range v.st.Skills {
		seen[r.Name] = true
		row := Row{Name: r.Name, Owner: r.Owner, Source: r.Source, Sync: "owned"}
		switch _, owned := v.owned[r.Name]; {
		case len(r.Files) == 0:
			row.Sync = noFolder // the manifest's row, read against the disk
		case !owned:
			row.Sync = v.syncOf(r.Name)
		}
		out.Skills = append(out.Skills, row)
	}
	for k := range v.local {
		if name := skillOf(k); !seen[name] {
			seen[name] = true
			out.Skills = append(out.Skills, Row{Name: name, Owner: skills.OwnerAdmin, Source: "(here only)", Sync: v.syncOf(name)})
		}
	}
	slices.SortFunc(out.Skills, func(a, b Row) int { return strings.Compare(a.Name, b.Name) })
	return out
}

type syncRequest struct {
	prefer string
	yes    bool
}

type Synced struct {
	Box    string   `json:"box"`
	Dir    string   `json:"dir"`
	Pushed []string `json:"pushed"`
	Pulled []string `json:"pulled"`
	// Backup: the box's copies replaced; LocalBackup: this machine's
	Backup      string `json:"backup,omitempty"`
	LocalBackup string `json:"local_backup,omitempty"`
}

func (s *Synced) Human(w io.Writer, _ *render.Renderer) {
	name := s.Box
	if name == (local{}).name() {
		name = "this box"
	}
	if len(s.Pushed) == 0 && len(s.Pulled) == 0 {
		fmt.Fprintf(w, "skills: %s and %s are in sync\n", s.Dir, name)
		return
	}
	fmt.Fprintf(w, "skills: sent %s to %s and brought %d to %s\n", render.Count(len(s.Pushed), "file"), name, len(s.Pulled), s.Dir)
	if s.Backup != "" {
		fmt.Fprintf(w, "the box's replaced copies are backed up in %s\n", s.Backup)
	}
	if s.LocalBackup != "" {
		fmt.Fprintf(w, "this machine's replaced copies are backed up in %s\n", s.LocalBackup)
	}
}

func syncCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"skills", "sync"},
		Args:    "[DIR]",
		Summary: "sync ~/.abox/skills/ with the box's skills, both ways",
		Long: "A file changed or removed on one side goes to the other. For a file changed on both sides, abox asks which " +
			"copy to keep. Replaced files are backed up first.",
		Examples: []string{
			"abox skills sync ~/work/skills --prefer local --yes",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(fs *flag.FlagSet, r *syncRequest) {
		fs.StringVar(&r.prefer, "prefer", "", "the side that wins a conflict: `local` or box")
		fs.BoolVar(&r.yes, "yes", false, "sync without asking (needed without a terminal)")
	}, func(ctx context.Context, e *cli.Env, r *syncRequest, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("skills sync takes at most one DIR")
		}
		if r.prefer != "" && r.prefer != syncstate.PreferLocal && r.prefer != syncstate.PreferBox {
			return nil, flow.Usagef("--prefer is local or box")
		}
		q, done := e.Quiet()
		res, err := syncSkills(ctx, q, client, r, args)
		return res, done(err)
	})
}

// syncSkills runs with e quiet (cli.Env.Quiet): what moves and the question stay visible (in the details with --yes),
// the box's change is one step.
func syncSkills(ctx context.Context, e *cli.Env, client *remote.Client, r *syncRequest, args []string) (cli.Result, error) {
	s, err := sideOf(e, client, "skills sync")
	if err != nil {
		return nil, err
	}
	w, err := whereOf(ctx, e)
	if err != nil {
		return nil, err
	}
	dir := defaultDir(w)
	_, statErr := e.FS.Stat(dir)
	gone := errors.Is(statErr, fs.ErrNotExist)
	if len(args) == 1 {
		if dir, err = filepath.Abs(args[0]); err != nil {
			return nil, err
		}
		gone = false
		// a mistyped DIR would count every skill of the last sync as removed here
		if _, err := e.FS.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("the folder %s does not exist, so nothing was synced. Check the path, or create the folder first", dir)
		}
	}
	var st *ops.SkillsState
	if err := opverb.Waiting(e, "Reading "+boxWord(s)+"'s skills", func() (err error) { st, err = s.state(ctx, true); return err }); err != nil {
		return nil, err
	}
	v, err := readViews(e, w, s, dir, st)
	if err != nil {
		return nil, err
	}
	if gone { // the default folder was deleted: a first sync again, which brings the box's skills here, never removes them
		v.base = syncstate.Manifest{}
	}
	return v.sync(ctx, e, w, s, r)
}

func (v *views) sync(ctx context.Context, e *cli.Env, w where, s side, r *syncRequest) (cli.Result, error) {
	out := &Synced{Box: v.box, Dir: v.dir, Pushed: []string{}, Pulled: []string{}}
	plan := syncstate.Three(v.base, v.local, v.far)
	terminal := e.InTTY && !e.JSON
	var ask syncstate.Asker
	if terminal && !r.yes {
		ask = func(key string) (string, error) { return syncstate.Ask(e.Prompt, key, v.box) }
	}
	settled, err := syncstate.Resolve(plan, r.prefer, ask)
	switch {
	case errors.Is(err, syncstate.ErrCancelled):
		fmt.Fprintln(e.Out, "nothing was synced")
		return nil, flow.Exit(1)
	case errors.Is(err, sys.ErrInterrupted):
		return nil, flow.Exit(130)
	case err != nil:
		return nil, err
	}
	if len(settled.Push) == 0 && len(settled.Pull) == 0 {
		if err := syncstate.Save(e.FS, v.stateFile, settled.Shared(v.base, v.local, v.far)); err != nil {
			return nil, err
		}
		return out, nil
	}
	if !r.yes && !terminal {
		return nil, fmt.Errorf("skills: %s to send to %s and %d to bring here. Nothing was synced, because there is no terminal to ask. Run it again with --yes",
			render.Count(len(settled.Push), "file"), v.box, len(settled.Pull))
	}
	moves := e.Out // what moves: read before the question, else the details
	if r.yes {
		moves = e.Logged().Out
	}
	for _, k := range settled.Push {
		fmt.Fprintf(moves, "  -> %s  %s\n", v.box, syncstate.Way(k, v.local))
	}
	for _, k := range settled.Pull {
		fmt.Fprintf(moves, "  <- here  %s\n", syncstate.Way(k, v.far))
	}
	if !r.yes {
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
	// the box's side first, checked whole: an invalid skill stops the sync before any change
	change := ops.SkillsWriteArgs{Digest: v.st.Digest}
	for _, name := range skillsOf(settled.Push) {
		files := map[string][]byte{}
		for k, data := range v.farFiles {
			if skillOf(k) == name {
				files[strings.TrimPrefix(k, name+"/")] = data
			}
		}
		for _, k := range settled.Push {
			if skillOf(k) != name {
				continue
			}
			rel := strings.TrimPrefix(k, name+"/")
			if data, ok := v.localFiles[k]; ok {
				files[rel] = data
			} else {
				delete(files, rel)
			}
		}
		if len(files) == 0 {
			change.Remove = append(change.Remove, name)
			continue
		}
		sk := skills.Skill{Name: name, Files: files}
		if err := skills.Check(&sk); err != nil {
			return nil, fmt.Errorf("nothing was synced: %w", err)
		}
		change.Put = append(change.Put, ops.SkillPut{Name: name, Source: "local", Files: files})
	}
	if len(settled.Pull) > 0 {
		stamp := filepath.Join(w.home, ".abox", "backups", "skills-"+syncstate.Stamp(e.Now()))
		var replaced []string
		for _, k := range settled.Pull {
			if _, ok := v.local[k]; ok {
				replaced = append(replaced, k)
			}
		}
		if len(replaced) > 0 {
			if err := syncstate.EnsureDirs(e.FS, filepath.Dir(stamp)); err != nil {
				return nil, err
			}
			if err := syncstate.Backup(e.FS, v.dir, stamp, replaced); err != nil {
				return nil, fmt.Errorf("nothing was synced, because the backup failed: %w", err)
			}
			out.LocalBackup = stamp
			w.give(ctx, e, filepath.Dir(stamp))
		}
	}
	if len(change.Put) > 0 || len(change.Remove) > 0 {
		changed := skillsOf(settled.Push)
		e.Step("Sending "+strings.Join(changed, ", ")+" to "+boxWord(s), func() (bool, string) {
			var res *ops.SkillsWritten
			if res, err = s.write(ctx, change); err != nil {
				return false, "Sending " + strings.Join(changed, ", ") + " to " + boxWord(s) + " failed"
			}
			out.Backup = res.Backup
			return true, "Sent " + strings.Join(changed, ", ") + " to " + boxWord(s)
		})
		if err != nil {
			return nil, err
		}
	}
	out.Pushed = settled.Push
	if err := v.pull(e, settled.Pull); err != nil {
		return nil, err
	}
	w.give(ctx, e, v.dir)
	out.Pulled = settled.Pull
	if err := syncstate.Save(e.FS, v.stateFile, settled.Shared(v.base, v.local, v.far)); err != nil {
		return nil, err
	}
	w.give(ctx, e, filepath.Dir(filepath.Dir(v.stateFile)))
	return out, nil
}

func skillsOf(keys []string) []string {
	var out []string
	for _, k := range keys {
		if n := skillOf(k); !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// pull writes the box's files here (removing what the box removed, and a skill folder left empty).
func (v *views) pull(e *cli.Env, keys []string) error {
	for _, k := range keys {
		file := filepath.Join(v.dir, filepath.FromSlash(k))
		data, ok := v.farFiles[k]
		if !ok {
			if _, there := v.far[k]; there {
				return fmt.Errorf("the box did not send %s", k)
			}
			if err := e.FS.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			for d := filepath.Dir(file); len(d) > len(v.dir); d = filepath.Dir(d) {
				if entries, err := e.FS.ReadDir(d); err != nil || len(entries) > 0 || e.FS.Remove(d) != nil {
					break
				}
			}
			continue
		}
		if err := syncstate.EnsureBelow(e.FS, v.dir, filepath.Dir(file)); err != nil {
			return err
		}
		if err := e.FS.WriteFile(file, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
