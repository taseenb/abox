// Package skillscmd is `abox skills add|remove|list|sync`: the box's skills store, read by every harness's agents
// (AGENT_HOME/.agents/skills, root's). A client reads a folder or clones a git URL itself (the box never fetches a
// skill), checks each skill and sends it; root checks it again and writes it (skills.write).
package skillscmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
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
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"github.com/taseenb/abox/cli/internal/ui"
)

func Register(reg *cli.Registry, client *remote.Client) {
	reg.Add(addCommand(client), removeCommand(client), listCommand(client), syncCommand(client), exportCommand(), stateCommand(), writeCommand())
}

// where: ~/.abox's skills: the admin's home on a box (sudo's HOME is root's), $HOME on a client.
type where struct {
	home  string
	admin sys.Admin
	// owned: files written here as root go to the admin
	owned bool
}

func whereOf(ctx context.Context, e *cli.Env) (where, error) {
	if e.BoxName != "" {
		home := e.Getenv("HOME")
		if home == "" {
			return where{}, errors.New("HOME is not set")
		}
		return where{home: home}, nil
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return where{}, err
	}
	root := e.IsRoot != nil && e.IsRoot()
	a, err := sys.AdminOf(ctx, e.Session, p, root)
	if err != nil {
		return where{}, err
	}
	return where{home: a.Home, admin: a, owned: root && !testhooks.Test(e.Getenv) && a.User != "root"}, nil
}

func (w where) give(ctx context.Context, e *cli.Env, paths ...string) {
	if !w.owned {
		return
	}
	for _, p := range paths {
		if _, err := e.FS.Lstat(p); err != nil {
			continue
		}
		res, err := e.Runner.Run(ctx, sys.Cmd{Name: "chown", Args: []string{"-R", "--no-dereference", w.admin.User + ":", "--", p},
			Timeout: sys.TimeoutQuick})
		if err != nil || !res.OK() {
			e.Warnf("could not give %s to %s", p, w.admin.User)
		}
	}
}

// ---- list

type Row struct {
	Name   string `json:"name"`
	Owner  string `json:"owner"`
	Source string `json:"source"`
	Sync   string `json:"sync"`
}

type List struct {
	Box    string `json:"box"`
	Dir    string `json:"dir"`
	Local  string `json:"local"`
	Skills []Row  `json:"skills"`
}

// Human: a row per skill, its owner (admin, or ext:ID for an extension's), what a sync would do and its source last
// (cut to the terminal's width; a commit shown by its first 12 digits).
func (l *List) Human(w io.Writer, r *render.Renderer) {
	if len(l.Skills) == 0 {
		fmt.Fprintf(w, "no skills in %s. Run sudo abox skills add PATH|GIT-URL to add one\n", l.Dir)
		return
	}
	t := ui.Table{Columns: []ui.Column{{Title: "NAME"}, {Title: "OWNER"}, {Title: "SYNC"}, {Title: "SOURCE", Flex: true, Min: 12}}}
	for _, s := range l.Skills {
		t.Row(render.Line(s.Name), render.Line(s.Owner), s.Sync, render.Line(shortSource(s.Source)))
	}
	width := 0
	if r != nil {
		width = r.Width
	}
	_, _ = io.WriteString(w, t.Render(width, ui.Paint{Plain: true}))
}

// shortSource: a git source's commit (URL#SUBDIR@COMMIT) by its first 12 digits; anything else as it is.
func shortSource(source string) string {
	if at := strings.LastIndexByte(source, '@'); at > 0 && commitRule.MatchString(source[at+1:]) {
		return source[:at+1] + source[at+1:at+13]
	}
	return source
}

func listCommand(client *remote.Client) *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"skills", "list"},
		Summary: "list the box's skills with their owner and sync state",
		Long: "OWNER is admin (yours) or ext:ID (an extension's, which comes and goes with it). SYNC shows what " +
			"abox skills sync would do.",
		Examples: []string{
			"abox skills list",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("skills list takes no arguments")
		}
		s, err := sideOf(e, client, "skills list")
		if err != nil {
			return nil, err
		}
		w, err := whereOf(ctx, e)
		if err != nil {
			return nil, err
		}
		st, err := s.state(ctx, false)
		if err != nil {
			return nil, err
		}
		v, err := readViews(e, w, s, defaultDir(w), st)
		if err != nil {
			return nil, err
		}
		return v.list(), nil
	})
}

// ---- add

type Added struct {
	Box    string   `json:"box"`
	Skills []string `json:"skills"`
	Source string   `json:"source"`
	Backup string   `json:"backup,omitempty"`
}

// Human: what the steps did not say (they name the skills and the box): where the copies it replaced are.
func (a *Added) Human(w io.Writer, _ *render.Renderer) {
	if a.Backup != "" {
		fmt.Fprintf(w, "the replaced copies are backed up in %s\n", a.Backup)
	}
}

func addCommand(client *remote.Client) *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"skills", "add"},
		Args:    "[PATH | GIT-URL[#SUBDIR]]",
		Summary: "add skills from a folder here or a git repository",
		Long: "PATH is a skill's folder (with SKILL.md) or a folder of skills. A GIT-URL is cloned on this machine. A " +
			"skill with the same name is replaced, after a backup.",
		Examples: []string{
			"abox skills add https://git.example.com/acme/skills#review",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		usage := flow.Usagef("skills add takes one PATH or GIT-URL[#SUBDIR]")
		if len(args) > 1 || len(args) == 0 && !cli.CanAsk(e) {
			return nil, usage
		}
		s, err := sideOf(e, client, "skills add")
		if err != nil {
			return nil, err
		}
		w, err := whereOf(ctx, e)
		if err != nil {
			return nil, err
		}
		arg := ""
		if len(args) == 1 {
			arg = args[0]
		} else if err := cli.Form(ctx, e, "Add skills to "+boxWord(s), ui.Field{Label: "Path or git URL", TextInput: &arg,
			Placeholder: "./review-checklist", Check: func(text string) error {
				if strings.TrimSpace(text) == "" {
					return errors.New("enter a skill's folder, a folder of skills or a git URL")
				}
				return nil
			}}); err != nil {
			return nil, err
		}
		q, done := e.Quiet()
		res, err := add(ctx, q, w, s, strings.TrimSpace(arg))
		return res, done(err)
	})
}

// add reads arg's skills (one step; each skill's files in the details), then writes them to the box (one step).
func add(ctx context.Context, e *cli.Env, w where, s side, arg string) (cli.Result, error) {
	if err := checkSource(arg); err != nil {
		return nil, err
	}
	var read []skills.Skill
	var source string
	var err error
	verb := "Reading"
	if strings.Contains(arg, "://") {
		verb = "Cloning"
	}
	e.Step(verb+" "+render.Line(arg), func() (bool, string) {
		if read, source, err = readSource(ctx, e, w, arg); err != nil {
			return false, verb + " " + render.Line(arg) + " failed"
		}
		for _, sk := range read {
			fmt.Fprintf(e.Logged().Out, "   %s: %d files from %s\n", sk.Name, len(sk.Files), render.Line(source))
		}
		return true, fmt.Sprintf("Read %s from %s", names(read), render.Line(shortSource(source)))
	})
	if err != nil {
		return nil, err
	}
	var st *ops.SkillsState
	if err := opverb.Waiting(e, "Reading "+boxWord(s)+"'s skills", func() (err error) { st, err = s.state(ctx, false); return err }); err != nil {
		return nil, err
	}
	put := ops.SkillsWriteArgs{Digest: st.Digest}
	out := &Added{Box: s.name(), Source: source}
	for _, sk := range read {
		if id := ownerOf(st, sk.Name); id != "" {
			return nil, fmt.Errorf("skill %s belongs to extension %s on %s. Give your skill another name", sk.Name, id, s.name())
		}
		put.Put = append(put.Put, ops.SkillPut{Name: sk.Name, Source: source, Files: sk.Files})
		out.Skills = append(out.Skills, sk.Name)
	}
	e.Step("Adding "+names(read)+" to "+boxWord(s), func() (bool, string) {
		var res *ops.SkillsWritten
		if res, err = s.write(ctx, put); err != nil {
			return false, "Adding " + names(read) + " to " + boxWord(s) + " failed"
		}
		out.Backup = res.Backup
		return true, "Added " + names(read) + " to " + boxWord(s)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func names(read []skills.Skill) string {
	words := make([]string, len(read))
	for i, sk := range read {
		words[i] = sk.Name
	}
	return strings.Join(words, ", ")
}

// boxWord: the box as a line names it: a client's name for it, or "this box" on the box itself.
func boxWord(s side) string {
	if _, here := s.(local); here {
		return "this box"
	}
	return s.name()
}

func ownerOf(st *ops.SkillsState, name string) string {
	for _, r := range st.Skills {
		if r.Name == name {
			return skills.ExtensionOf(r.Owner)
		}
	}
	return ""
}

// ---- remove

type Removed struct {
	Box    string `json:"box"`
	Skill  string `json:"skill"`
	Backup string `json:"backup,omitempty"`
}

// Human: what the step did not say: where the removed skill's copy is.
func (r *Removed) Human(w io.Writer, _ *render.Renderer) {
	if r.Backup != "" {
		fmt.Fprintf(w, "a backup of it is in %s\n", r.Backup)
	}
}

func removeCommand(client *remote.Client) *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"skills", "remove"},
		Args:    "[NAME]",
		Summary: "remove one of your skills from the box",
		Long:    "Keeps a copy in /var/backups/abox/ first. An extension's skill goes away only with its extension.",
		Examples: []string{
			"abox skills remove review-checklist",
		},
		Where:   cli.OnBox,
		Remote:  cli.RemoteLocal,
		BoxForm: true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		usage := flow.Usagef("skills remove takes one skill's NAME")
		if len(args) > 1 || len(args) == 0 && !cli.CanAsk(e) {
			return nil, usage
		}
		s, err := sideOf(e, client, "skills remove")
		if err != nil {
			return nil, err
		}
		st, err := s.state(ctx, false)
		if err != nil {
			return nil, err
		}
		name, err := cli.Need(ctx, e, args, 0, "skill", usage, func() ([]ui.Item, error) { return adminItems(st), nil })
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(st.Skills, func(r ops.SkillRow) bool { return r.Name == name }) {
			return nil, fmt.Errorf("%s has no skill %s. Run sudo abox skills list to see its skills", s.name(), render.Line(name))
		}
		if id := ownerOf(st, name); id != "" {
			return nil, fmt.Errorf("skill %s belongs to extension %s and goes away only with it. Run sudo abox ext remove %s to remove the extension", name, id, id)
		}
		q, done := e.Quiet()
		out := &Removed{Box: s.name(), Skill: name}
		q.Step("Removing "+name+" from "+boxWord(s), func() (bool, string) {
			var res *ops.SkillsWritten
			if res, err = s.write(ctx, ops.SkillsWriteArgs{Remove: []string{name}, Digest: st.Digest}); err != nil {
				return false, "Removing " + name + " from " + boxWord(s) + " failed"
			}
			out.Backup = res.Backup
			return true, "Removed " + name + " from " + boxWord(s)
		})
		if err != nil {
			return nil, done(err)
		}
		return out, done(nil)
	})
}

// adminItems: the admin's skills to choose from (never an extension's), each with its description.
func adminItems(st *ops.SkillsState) []ui.Item {
	var items []ui.Item
	for _, r := range st.Skills {
		if r.Owner == skills.OwnerAdmin {
			items = append(items, ui.Item{Name: r.Name, Note: render.Line(r.Description)})
		}
	}
	return items
}

// ---- the box's hidden halves, for a client

type stateRequest struct{ files bool }

type State ops.SkillsState

func (s *State) Human(w io.Writer, _ *render.Renderer) {
	for _, r := range s.Skills {
		fmt.Fprintf(w, "%s %s %s\n", r.Name, r.Owner, render.Line(r.Source))
	}
}

func stateCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"skills", "state"},
		Summary: "(called by a client's abox skills) the skills store's state",
		Where:   cli.OnBox,
		Needs:   cli.NeedRoot,
		Remote:  cli.RemotePassthrough,
		Hidden:  true,
	}, func(fs *flag.FlagSet, r *stateRequest) {
		fs.BoolVar(&r.files, "files", false, "the admin's skills' files too")
	}, func(ctx context.Context, e *cli.Env, r *stateRequest, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("skills state takes no arguments")
		}
		st, err := local{e: e}.state(ctx, r.files)
		if err != nil {
			return nil, err
		}
		return (*State)(st), nil
	})
}

type Written ops.SkillsWritten

func (w *Written) Human(out io.Writer, _ *render.Renderer) {
	fmt.Fprintf(out, "put %s; removed %s\n", strings.Join(w.Put, ","), strings.Join(w.Removed, ","))
}

const maxWrite = 256 << 20

func writeCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"skills", "write"},
		Summary: "(called by a client's abox skills) write the skills on standard input to the store",
		Where:   cli.OnBox,
		Needs:   cli.NeedRoot,
		Remote:  cli.RemotePassthrough,
		Hidden:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("skills write takes no arguments. The change comes on standard input")
		}
		data, err := io.ReadAll(io.LimitReader(e.In, maxWrite+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxWrite {
			return nil, fmt.Errorf("the change sent is larger than %d MiB", maxWrite>>20)
		}
		op := ops.Must("skills.write")
		decoded, err := op.Decode(data)
		if err != nil {
			return nil, err
		}
		w, err := local{e: e}.write(ctx, decoded.(ops.SkillsWriteArgs))
		if err != nil {
			return nil, err
		}
		return (*Written)(w), nil
	})
}

func defaultDir(w where) string { return filepath.Join(w.home, ".abox", "skills") }

func stateFile(w where, boxName string) string {
	return filepath.Join(w.home, ".abox", "state", boxName, "skills.json")
}
