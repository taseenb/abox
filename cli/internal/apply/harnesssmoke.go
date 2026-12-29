package apply

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The harness's smoke: an optional export checking a candidate render before the core swaps it in. Its problems refuse
// the candidate, leaving the live folder as it was. The core knows nothing of what it checks.

// harnessSmokeRequest: the candidate's files by path, their target folder, the runtime tree, and whether the harness may
// run its binary on them (never in tests).
type harnessSmokeRequest struct {
	Files     map[string]string `json:"files"`
	ConfigDir string            `json:"config_dir"`
	Tree      string            `json:"tree"`
	Load      bool              `json:"load"`
}

// harnessFileMax: the most the smoke reads of one live file, and of one rendered file.
const harnessFileMax = 8 << 20

type harnessSmokeAnswer struct {
	Problems []string `json:"problems"`
	Notes    []string `json:"notes"`
}

// harnessSmoke asks harness id's smoke about a candidate for dir: its problems and notes; no smoke export passes. load:
// the harness may run its binary.
func (b *Harness) harnessSmoke(id, dir string, files map[string]string, load bool) (harnessSmokeAnswer, error) {
	var out harnessSmokeAnswer
	if smokes, err := b.harnessExports(id, "smoke"); err != nil || !smokes {
		return out, err
	}
	req, err := json.Marshal(harnessSmokeRequest{Files: files, ConfigDir: dir, Tree: b.runtimeTree(),
		Load: load && !testhooks.Test(b.S.Getenv)})
	if err != nil {
		return out, err
	}
	raw, err := b.CallExport(b.ctx(), id, "smoke", req, 0)
	if err != nil {
		return out, fmt.Errorf("the %s harness's smoke test failed: %w", id, err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("the %s harness's smoke test gave an answer abox cannot read: %w", id, err)
	}
	return out, nil
}

// runtimeTree: the tree with the runner modules and harness binary: the release tree when it has them, else the
// installed tree (a staged release tree has neither).
func (b *Box) runtimeTree() string {
	if b.Src == b.P.Tree || b.P.Tree == "" {
		return b.Src
	}
	if info, err := b.S.FS.Stat(filepath.Join(b.Src, "runner", "node_modules")); err == nil && info.IsDir() {
		return b.Src
	}
	return b.P.Tree
}

// smokeCandidate checks the candidate before its swap: notes said, problems said and refused (ErrSaid).
func (b *Harness) smokeCandidate(id, dir string, r HarnessRender) error {
	s, err := b.harnessSmoke(id, dir, r.Files, true)
	if err != nil {
		b.Warn("%v", err)
		return ErrSaid
	}
	for _, n := range s.Notes {
		b.Info("%s: %s", id, n)
	}
	if len(s.Problems) == 0 {
		return nil
	}
	for _, p := range s.Problems {
		fmt.Fprintln(b.S.Err, p)
	}
	b.Warn("%s's configuration was not changed because the rendered configuration fails its checks. Fix the configuration or ~/.abox/%s, then run sudo abox config sync again", id, id)
	return ErrSaid
}

// SmokeFolder runs the smoke on the live config folder (the doctor's check): its problems, none when it passes or has no
// smoke. Only regular files are read; links are never followed.
func (b *Harness) SmokeFolder(id string) ([]string, error) {
	dir := HarnessConfigDir(b.P, id)
	files := map[string]string{}
	err := b.S.FS.Walk(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := b.S.FS.ReadFileLimit(path, harnessFileMax)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s, err := b.harnessSmoke(id, dir, files, false)
	return s.Problems, err
}
