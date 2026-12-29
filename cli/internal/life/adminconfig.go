package life

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The installer's admin configuration step: ~/.abox/config.json created when absent (never overwritten).

type AdminConfig struct {
	Ctx              context.Context
	S                sys.Session
	P                box.Paths
	Box              *apply.Box
	Inst             *sys.InstanceFile
	Root, Test       bool
	Admin, AdminHome string
	// SeedModel, SeedSmall: the models a new configuration starts with (the installer's choice)
	SeedModel, SeedSmall string
	Repos                string
	NonInteractive       bool
	Exts                 []string
	NoDefaults           bool          // --ext none: no default extension added, none asked about
	Harness              string        // the harness it adds as a default one ("" none)
	Others               []string      // the harnesses it adds beside Harness (--harness ID,ID)
	Options              []GivenOption // --option ID.KEY=VALUE, set on each extension the install adds
	Prompt               sys.Prompter
	Keys                 func(file string) error // asks the keys of the harnesses beside the default in file (nil: none)
	// catalogOf: a harness's model catalog (nil: Box.CatalogOf; a test sets it)
	catalogOf func(id string) box.Catalog
}

func (a *AdminConfig) ctx() context.Context {
	if a.Ctx != nil {
		return a.Ctx
	}
	return context.Background()
}

func (a *AdminConfig) info(format string, args ...any) { a.Box.Info(format, args...) }

func (a *AdminConfig) file() string { return box.AdminConfigPath(a.AdminHome) }

func (a *AdminConfig) Run() error {
	file := a.file()
	if err := a.createSource(); err != nil {
		return err
	}
	if a.Repos == "" {
		if n, ok := a.repoCount(file); ok && n == 0 {
			a.info("no repositories are configured, so the daemon stays paused. Add one with sudo abox repos add, then run sudo abox config sync")
		}
	}
	if err := a.extensionsAndKeys(file); err != nil {
		return err
	}
	if err := a.apply(file); err != nil {
		return err
	}
	// the repositories are asked of the repo host the apply just converged, then applied
	if a.Repos != "" {
		added, err := a.setRepos(file, a.Repos)
		if err != nil {
			return err
		}
		if added {
			if err := a.apply(file); err != nil {
				return err
			}
		}
	}
	return a.Inst.Edit(func(in *box.Instance) error {
		in.AddAdminFile(file, "file")
		in.AddFile(a.P.ConfigDeployed, "file", "")
		return nil
	})
}

// extensions adds --ext's (or, on a terminal, those the admin says yes to) and the release's default ones, once per
// box, with their risk said and what each requires first. One that cannot run on this box is left out, said: the
// install does not fail for it.
func (a *AdminConfig) extensions(file string) error {
	cat, problems := apply.Catalog(a.S.FS, a.Box.Src, a.P)
	if problems != nil {
		return fmt.Errorf("the extension catalog has problems: %s", strings.Join(problems, "; "))
	}
	installs, problems := apply.Installs(a.S.FS, a.Box.Src, cat)
	if problems != nil {
		return fmt.Errorf("the installer's choices have problems: %s", strings.Join(problems, "; "))
	}
	data, err := a.S.FS.ReadFile(file)
	if err != nil {
		return err
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return fmt.Errorf("%s is not JSON: %w", file, err)
	}
	ids := slices.Clone(a.Exts)
	for _, id := range ids {
		if cat[id] == nil {
			return ext.UnknownID(id, cat.IDs())
		}
	}
	cfg := box.ConfigFrom(doc)
	configured := func(id string) bool { return cfg.Extension(id) != nil }
	refusal := func(id string) string {
		return engine.InstallRefusal(a.Box, cat[id], cfg, ext.ConfiguredOptions(cat[id], cfg))
	}
	if len(ids) == 0 && !a.NonInteractive && !a.NoDefaults && a.Prompt != nil {
		for _, id := range cat.IDs() {
			m := cat[id]
			if installs.Question(id) == "" || configured(id) {
				continue
			}
			if reason := refusal(id); reason != "" {
				a.info("%s is not offered: %s", m.Name, reason)
				continue
			}
			answer, err := a.Prompt.Ask(installs.Question(id) + " [y/N] ")
			if errors.Is(err, sys.ErrInterrupted) {
				return err
			}
			if v := strings.ToLower(strings.TrimSpace(answer)); err == nil && (v == "y" || v == "yes") {
				ids = append(ids, id)
			}
		}
	}
	// the default ones, once per box (defaults_added), so a removal sticks; none with --ext none. The seed places the
	// models under the chosen harness only, so every extension the seed adds is one of these, its consent said
	var defaults, pending, record []string
	for _, id := range cat.IDs() {
		switch {
		case !installs.Default(id) && id != a.Harness:
		case !configured(id) && a.NoDefaults && id != a.Harness:
		case !configured(id) && !slices.Contains(ids, id) && !DefaultAdded(a.S.FS, a.P, id):
			ids = append(ids, id)
			defaults = append(defaults, id)
		case configured(id):
			record = append(record, id)
			if !a.converged(id) {
				pending = append(pending, id)
			}
		}
	}
	defer func() {
		for _, id := range pending {
			a.consent(cat[id], a.contracts(cat))
		}
	}()
	if err := a.recordDefaults(record); err != nil {
		return err
	}
	ids = slices.DeleteFunc(ids, func(id string) bool {
		if configured(id) {
			return false
		}
		reason := refusal(id)
		if reason != "" {
			a.Box.Warn("%s is left out: %s. Add it later with sudo abox ext add %s", cat[id].Name, reason, id)
		}
		return reason != ""
	})
	if len(ids) == 0 {
		return nil
	}
	var want []string
	var add func(id string)
	add = func(id string) {
		for _, r := range cat[id].Requires {
			add(r)
		}
		if !slices.Contains(want, id) {
			want = append(want, id)
		}
	}
	for _, id := range ids {
		add(id)
	}
	edit := box.EditConfig(doc)
	if !edit.IsObject() {
		return fmt.Errorf("%s is not a JSON object", file)
	}
	if _, ok := edit.Extensions(); !ok {
		return fmt.Errorf("%s: extensions is not an object", file)
	}
	var added []string
	for _, id := range want {
		opts := box.NewObject()
		if err := a.setOptions(cat[id], opts); err != nil {
			return err
		}
		if there, _ := edit.EnsureExtension(id, opts); there {
			added = append(added, id)
		}
	}
	if len(added) == 0 {
		return nil
	}
	if err := a.besideTheDefault(edit, cat, added); err != nil {
		return err
	}
	if err := a.writeAdminFile(file, box.Format(doc)); err != nil {
		return err
	}
	if err := a.recordDefaults(slices.DeleteFunc(slices.Clone(added), func(id string) bool { return !installs.Default(id) && id != a.Harness })); err != nil {
		return err
	}
	a.info("extensions: %s", strings.Join(added, " "))
	for _, id := range added {
		if slices.Contains(defaults, id) {
			a.consent(cat[id], a.contracts(cat))
		}
		if notice := engine.CostNotice(cat[id]); notice != "" {
			a.info("%s", notice)
		}
	}
	return nil
}

// recordDefaults records ids in defaults_added: no later install adds one back once the admin removed it.
func (a *AdminConfig) recordDefaults(ids []string) error {
	for _, id := range ids {
		if DefaultAdded(a.S.FS, a.P, id) {
			continue
		}
		at := stamp(a.S)
		if err := a.Inst.Edit(func(in *box.Instance) error { in.RecordDefault(id, at); return nil }); err != nil {
			return err
		}
	}
	return nil
}

func (a *AdminConfig) contracts(cat ext.Catalog) ext.ContractLookup {
	tree := a.Box.Src
	if tree == "" {
		tree = a.P.Tree
	}
	return ext.KnownContracts(a.S.FS.ReadFile, engine.ContractRegistry(tree))
}

func (a *AdminConfig) converged(id string) bool {
	in, err := box.LoadInstance(a.S.FS, a.P.Instance)
	if err != nil {
		return false
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return false
	}
	inst, ok := state[id]
	return ok && inst.Status != ext.StatusRemoved
}

// consent says a default extension's risk (the harness's too) as `ext add` draws it; the install accepts it.
func (a *AdminConfig) consent(m *ext.Manifest, contracts ext.ContractLookup) {
	r := m.Risk(contracts)
	a.info("adds %s (%s), with this consent:", m.ID, render.Line(m.Name))
	a.info("Risk     %s", render.Line(r.Level))
	for _, reason := range r.Reasons {
		text := render.Line(reason.Text)
		if reason.Level != r.Level {
			text += " (" + render.Line(reason.Level) + ")"
		}
		a.info("         %s", text)
	}
}

func (a *AdminConfig) admin() (int, int, error) {
	e, ok := sys.LookupPasswd(a.ctx(), a.S.Runner, a.Admin)
	if !ok {
		return 0, 0, errors.New("cannot resolve the admin account")
	}
	uid, err1 := strconv.Atoi(e.UID)
	gid, err2 := strconv.Atoi(e.GID)
	if err1 != nil || err2 != nil {
		return 0, 0, fmt.Errorf("the admin account %s has no numeric uid and gid", a.Admin)
	}
	return uid, gid, nil
}

// createSource makes ~/.abox (0700) and config.json (0600) only when absent; an existing one is never rewritten.
func (a *AdminConfig) createSource() error {
	if a.Admin == "" || a.AdminHome == "" {
		return errors.New("cannot resolve the admin account")
	}
	dir, file := filepath.Dir(a.file()), a.file()
	if err := a.S.FS.EnsureDir(dir, 0o700); err != nil {
		return err
	}
	if fileIn(a.S.FS, file) {
		if err := a.S.FS.Chmod(file, 0o600); err != nil {
			return err
		}
		if !a.Test {
			uid, gid, err := a.admin()
			if err != nil {
				return err
			}
			for _, p := range []string{dir, file} {
				if err := a.S.FS.Lchown(p, uid, gid); err != nil {
					return err
				}
			}
		}
		a.info("admin config already exists: %s", file)
		return nil
	}
	data, err := DefaultConfig(a.Admin, testhooks.Getenv(a.S.Getenv, "ABOX_SEED_CONFIG"), a.SeedModel, a.SeedSmall, a.Harness)
	if err == nil {
		data, err = a.seededOptions(data)
	}
	if err != nil {
		return err
	}
	uid, gid := -1, -1
	if !a.Test {
		if uid, gid, err = a.admin(); err != nil {
			return err
		}
		// never through a link
		if err := lchownTree(a.S.FS, dir, uid, gid); err != nil {
			return err
		}
	}
	if err := a.S.FS.WriteFileAs(file, data, 0o600, uid, gid); err != nil {
		return err
	}
	a.info("wrote %s (0600, no secrets)", file)
	return nil
}

func lchownTree(files sys.FS, path string, uid, gid int) error {
	info, err := files.Lstat(path)
	if err != nil {
		return err
	}
	if err := files.Lchown(path, uid, gid); err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	entries, err := files.ReadDir(path)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := lchownTree(files, filepath.Join(path, e.Name()), uid, gid); err != nil {
			return err
		}
	}
	return nil
}

func DefaultConfig(admin, seed, model, small, harness string) ([]byte, error) {
	if seed == "" {
		seed = "{}"
	}
	if doc, err := box.ParseDoc([]byte(seed)); err != nil {
		return nil, errors.New("ABOX_SEED_CONFIG must be a JSON object")
	} else if _, ok := doc.(*box.Object); !ok {
		return nil, errors.New("ABOX_SEED_CONFIG must be a JSON object")
	}
	return box.NewConfigDoc(admin, box.SeededFor(seed, model, small, harness)).Bytes(), nil
}

func (a *AdminConfig) apply(file string) error {
	if _, lines := apply.CheckConfigFile(a.S.FS, file); lines != nil {
		fmt.Fprintln(a.S.Err, strings.Join(lines, "\n"))
		return errors.New("generated admin config is invalid")
	}
	return engine.Apply(a.ctx(), a.Box, file, false)
}

func (a *AdminConfig) repoCount(file string) (int, bool) {
	data, err := a.S.FS.ReadFile(file)
	if err != nil {
		return 0, false
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return 0, false
	}
	if _, isObject := doc.(*box.Object); !isObject && doc != nil {
		return 0, false
	}
	return box.EditConfig(doc).RepoCount()
}

// setRepos checks every slug (any error refuses the list) and takes each base from the repo host's default branch
// (main, said, with no host). An existing entry is never rewritten: a reinstall must not reset what the admin
// configured.
func (a *AdminConfig) setRepos(file, list string) (added bool, err error) {
	var slugs []string
	for _, s := range strings.Split(list, ",") {
		s = strings.Map(func(r rune) rune {
			if r < utf8.RuneSelf && unicode.IsSpace(r) {
				return -1
			}
			return r
		}, s)
		if s == "" {
			continue
		}
		if !box.ValidRepoSlug(s) {
			return false, fmt.Errorf("invalid repository slug: %s", s)
		}
		slugs = append(slugs, s)
	}
	if len(slugs) == 0 {
		return false, nil
	}
	data, err := a.S.FS.ReadFile(file)
	if err != nil {
		return false, err
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return false, fmt.Errorf("%s is not JSON: %w", file, err)
	}
	edit := box.EditConfig(doc)
	var fresh []string
	for _, slug := range slugs {
		if !edit.HasRepo(slug) && !slices.Contains(fresh, slug) {
			fresh = append(fresh, slug)
		}
	}
	bases, err := a.repoBases(fresh)
	if err != nil {
		return false, err
	}
	for _, slug := range fresh {
		if !edit.AppendRepo(repoEntry(slug, bases[slug])) {
			return false, fmt.Errorf("%s: repos is not a list", file)
		}
	}
	if len(fresh) > 0 {
		if err := a.writeAdminFile(file, box.Format(doc)); err != nil {
			return false, err
		}
	}
	a.info("repositories: %s", strings.Join(slugs, " "))
	return len(fresh) > 0, nil
}

// repoBases asks the repo host each slug's default branch; main for each when there is no host to ask.
func (a *AdminConfig) repoBases(slugs []string) (map[string]string, error) {
	bases := map[string]string{}
	if len(slugs) == 0 {
		return bases, nil
	}
	main := func(why string) (map[string]string, error) {
		a.info("the repositories are added with base main, not checked with the repo host (%s). If a repository's base differs, set it in the configuration", why)
		for _, s := range slugs {
			bases[s] = "main"
		}
		return bases, nil
	}
	h, err := apply.RepoHostOf(a.S.FS, a.P)
	if err != nil {
		return main(err.Error())
	}
	for _, slug := range slugs {
		st, err := h.Repo(a.ctx(), slug)
		switch {
		case err != nil && sys.RepoHostAnswered(err):
			return nil, fmt.Errorf("the repo host refused %s (%s). No repository was added", slug, sys.RepoHostWords(err))
		case err != nil:
			return main(err.Error())
		case !st.Exists:
			return nil, fmt.Errorf("the repo host refused %s (the box's credential sees no such repository). No repository was added", slug)
		case !box.IsBranchName(st.DefaultBranch):
			return nil, fmt.Errorf("the repo host named no default branch of %s (%q is not a branch name). No repository was added", slug, st.DefaultBranch)
		}
		bases[slug] = st.DefaultBranch
	}
	return bases, nil
}

func repoEntry(slug, base string) *box.Object {
	e := box.NewObject()
	e.Set("slug", slug)
	e.Set("base", base)
	e.Set("setup", []any{})
	e.Set("test", []any{})
	e.Set("timeout_min", json.Number("60"))
	e.Set("enabled", true)
	return e
}

func (a *AdminConfig) writeAdminFile(file string, data []byte) error {
	uid, gid := -1, -1
	if a.Root && !a.Test {
		if info, err := a.S.FS.Stat(filepath.Dir(file)); err == nil {
			if u, g, ok := sys.FileOwner(info); ok && u != 0 {
				uid, gid = u, g
			}
		}
	}
	return a.S.FS.WriteFileAs(file, data, 0o600, uid, gid)
}

// DefaultAdded: defaults_added records default extension id, so the admin's removal of it sticks.
func DefaultAdded(files sys.FS, p box.Paths, id string) bool {
	in, err := box.LoadInstance(files, p.Instance)
	return err == nil && slices.Contains(in.DefaultsAdded, id)
}
