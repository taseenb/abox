package extflow

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// ReadSource records a folder's or zip's base name, never a local path; path is the extension's git subfolder.
func ReadSource(ctx context.Context, s sys.Session, from, path, parent string) (exttree.Tree, ConsentSource, error) {
	if exttree.IsGitURL(from) {
		g, err := exttree.ParseGit(from)
		if err != nil {
			return exttree.Tree{}, ConsentSource{}, err
		}
		if path != "" {
			if err := exttree.CheckPath(path); err != nil {
				return exttree.Tree{}, ConsentSource{}, err
			}
			g.Path = strings.TrimSuffix(path, "/")
		}
		tree, commit, err := exttree.Clone(ctx, s, g, parent)
		return tree, ConsentSource{Kind: "git", Location: g.URL, Ref: g.Ref, Commit: commit, Path: g.Path}, err
	}
	if path != "" {
		return exttree.Tree{}, ConsentSource{}, usagef("--path is a git repository's folder: for a folder or a zip, name the extension's own folder")
	}
	from = filepath.Clean(from)
	info, err := s.FS.Stat(from)
	if err != nil {
		return exttree.Tree{}, ConsentSource{}, fmt.Errorf("%s is not a folder, a zip or a git URL", from)
	}
	src := ConsentSource{Kind: "dir", Location: folderLocation(from)}
	var tree exttree.Tree
	if info.IsDir() {
		tree, err = exttree.FromDir(ctx, s, from)
	} else {
		src.Kind = "zip"
		tree, err = exttree.FromZip(s.FS, from)
	}
	return tree, src, err
}

var (
	hexPattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
)

func checkSent(s *ext.Source) string {
	for _, v := range []string{s.Kind, s.Location, s.Ref, s.Commit, s.Path, s.Digest} {
		if render.Line(v) != v {
			return "a control character is not allowed"
		}
	}
	switch {
	case !slices.Contains(ext.SourceKinds, s.Kind):
		return fmt.Sprintf("kind %q is not dir, zip or git", s.Kind)
	case s.Location == "" || len(s.Location) > 512:
		return "a location of 1 to 512 characters"
	case !strings.HasPrefix(s.Digest, "sha256:") || !hexPattern.MatchString(strings.TrimPrefix(s.Digest, "sha256:")):
		return fmt.Sprintf("digest %q is not sha256:HEX", s.Digest)
	case s.Kind != "git" && (strings.ContainsAny(s.Location, `/\`) || s.Location == "." || s.Location == ".."):
		return fmt.Sprintf("location %q: a folder's or zip's base name, not a path", s.Location)
	case s.Kind != "git" && (s.Ref != "" || s.Commit != "" || s.Path != ""):
		return "a ref, a commit and a path are a git source's"
	case s.Path != "" && exttree.CheckPath(s.Path) != nil:
		return exttree.CheckPath(s.Path).Error()
	case s.Kind == "git":
		g, err := exttree.ParseGit(s.Location)
		switch {
		case err != nil:
			return err.Error()
		case g.Ref != "":
			return "the location is the URL alone: its ref is ref"
		case !commitPattern.MatchString(s.Commit):
			return fmt.Sprintf("commit %q is not a commit id", s.Commit)
		}
		if s.Ref != "" {
			if _, err := exttree.ParseGit(s.Location + "@" + s.Ref); err != nil {
				return err.Error()
			}
		}
	}
	return ""
}

// folderLocation: the recorded name of a folder or zip, its base name ("." is the folder's own name).
func folderLocation(from string) string {
	if abs, err := filepath.Abs(from); err == nil {
		return filepath.Base(abs)
	}
	return filepath.Base(from)
}
