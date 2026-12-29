package exttree

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Tags lists the tags of the repository at url (`git ls-remote --tags`, nothing fetched), with the clone's transport
// rules, environment and timeout; parent holds the empty private home git reads.
func Tags(ctx context.Context, s sys.Session, url, parent string) ([]string, error) {
	src := GitSource{URL: url}
	tmp, err := s.FS.MkdirTemp(parent, "abox-ext-tags.*")
	if err != nil {
		return nil, fmt.Errorf("cannot make a folder to read the tags of %s: %w", url, err)
	}
	defer func() { _ = s.FS.RemoveAll(tmp) }()
	home := filepath.Join(tmp, "home")
	if err := s.FS.EnsureDir(home, 0o700); err != nil {
		return nil, fmt.Errorf("cannot make a folder to read the tags of %s: %w", url, err)
	}
	g := gitRun{s: s, src: src, env: homeEnv(home)}
	out, err := g.run(ctx, tmp, gitTimeout, "ls-remote", "--tags", "--", url)
	if err != nil {
		return nil, err
	}
	var tags []string
	for _, l := range strings.Split(out, "\n") {
		_, ref, ok := strings.Cut(strings.TrimSpace(l), "\t")
		tag, isTag := strings.CutPrefix(ref, "refs/tags/")
		if !ok || !isTag {
			continue
		}
		if tag = strings.TrimSuffix(tag, "^{}"); !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	return tags, nil
}
