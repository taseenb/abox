package skillscmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/skills/firstparty"
)

// exportDir: where a project's coding agent reads its skills, from the current folder.
const exportDir = ".agents/skills"

// Exported: the skills written, each with its files (slash paths from its folder).
type Exported struct {
	Dir     string          `json:"dir"`
	Version string          `json:"abox_version"`
	Skills  []ExportedSkill `json:"skills"`
}

type ExportedSkill struct {
	Name  string   `json:"name"`
	Dir   string   `json:"dir"`
	Files []string `json:"files"`
}

func (x *Exported) Human(w io.Writer, _ *render.Renderer) {
	for _, s := range x.Skills {
		fmt.Fprintf(w, "✓ %s → %s (%d files)\n", s.Name, render.Line(s.Dir), len(s.Files))
	}
	fmt.Fprintf(w, "a coding agent that reads skills from %s now knows abox %s. After abox update, run abox skills export --force again\n",
		render.Line(x.Dir), x.Version)
}

type exportRequest struct {
	dir   string
	force bool
}

// exportCommand writes abox's own skills for the user's coding agent, on this machine; never installed on a box.
func exportCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"skills", "export"},
		Args:    "[NAME]",
		Summary: "write abox's own skills for your coding agent",
		Long: "Writes abox's two skills, or only NAME, into the folder your coding agent reads " +
			"skills from. abox never replaces a skill folder it did not write.",
		Examples: []string{
			"abox skills export abox-extension-developer --dir ~/agent/skills",
		},
		Where: cli.OnClient,
	}, func(fs *flag.FlagSet, r *exportRequest) {
		fs.StringVar(&r.dir, "dir", exportDir, "the skills folder `DIR`")
		fs.BoolVar(&r.force, "force", false, "replace a skill another abox version wrote")
	}, func(_ context.Context, e *cli.Env, r *exportRequest, args []string) (cli.Result, error) {
		names := firstparty.Names()
		switch {
		case len(args) > 1:
			return nil, flow.Usagef("skills export takes at most one NAME. abox has %s", strings.Join(names, ", "))
		case len(args) == 1:
			if _, err := firstparty.Files(args[0]); err != nil {
				return nil, flow.Usagef("skills export: abox has no skill %q. It has %s", args[0], strings.Join(names, ", "))
			}
			names = args
		}
		if r.dir == "" {
			return nil, flow.Usagef("skills export takes --dir DIR, the folder your coding agent reads skills from")
		}
		dir := filepath.Clean(r.dir)
		// every target is checked before any is written: a refusal writes nothing
		for _, name := range names {
			if err := exportMayWrite(e, filepath.Join(dir, name), r.force); err != nil {
				return nil, err
			}
		}
		out := &Exported{Dir: dir, Version: buildinfo.Version}
		for _, name := range names {
			s, err := exportSkill(e, dir, name)
			if err != nil {
				return nil, fmt.Errorf("skills export: %w", err)
			}
			out.Skills = append(out.Skills, s)
		}
		return out, nil
	})
}

// developerSkill: the skill whose references the extension code also makes (ext.DeveloperReferences).
const developerSkill = "abox-extension-developer"

// skillFiles: the skill's files for this abox version, sorted by path: its own, and the developer skill's references
// made from the extension code (the manifest's reference, its schema, ext init's example).
func skillFiles(name string) ([]firstparty.File, error) {
	files, err := firstparty.Files(name)
	if err != nil || name != developerSkill {
		return files, err
	}
	for _, f := range ext.DeveloperReferences(buildinfo.Version) {
		files = append(files, firstparty.File{Path: f.Path, Data: f.Data})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func exportSkill(e *cli.Env, dir, name string) (ExportedSkill, error) {
	target := filepath.Join(dir, name)
	s := ExportedSkill{Name: name, Dir: target}
	files, err := skillFiles(name)
	if err != nil {
		return s, err
	}
	for _, f := range files {
		path := filepath.Join(target, filepath.FromSlash(f.Path))
		if err := e.FS.EnsureDir(filepath.Dir(path), 0o755); err != nil {
			return s, err
		}
		if err := e.FS.WriteFile(path, f.Data, 0o644); err != nil {
			return s, err
		}
		s.Files = append(s.Files, f.Path)
	}
	return s, nil
}

// exportMayWrite: target is new, or a skill abox wrote, removed to be written whole again (never written into: a link
// planted inside it would lead the files elsewhere); another version's needs force. A folder abox did not write is
// never removed (a link in DIR may lead anywhere): the refusal names where it leads.
func exportMayWrite(e *cli.Env, target string, force bool) error {
	if _, err := e.FS.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("skills export: %w", err)
	}
	data, err := e.FS.ReadFileLimit(filepath.Join(target, "SKILL.md"), 1<<20)
	written := ""
	if err == nil {
		written = firstparty.Version(data)
	}
	switch {
	case written == "":
		return fmt.Errorf("skills export: %s is not a skill abox wrote. Move it away first, because --force replaces only a skill abox wrote",
			leadsTo(e, target))
	case written != buildinfo.Version && !force:
		return fmt.Errorf("skills export: abox %s wrote %s. Run the command again with --force to replace it", written, leadsTo(e, target))
	}
	if err := e.FS.RemoveAll(target); err != nil {
		return fmt.Errorf("skills export: %w", err)
	}
	return nil
}

// leadsTo: path, with the path its links lead to when it has any.
func leadsTo(e *cli.Env, path string) string {
	real, err := e.FS.Resolve(path)
	if err != nil {
		return path
	}
	abs, err1 := filepath.Abs(path)
	realAbs, err2 := filepath.Abs(real)
	if err1 != nil || err2 != nil || abs == realAbs {
		return path
	}
	return path + " (" + real + ")"
}
