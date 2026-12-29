package exttree

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestTagsListsARepositorysTagsWithoutFetchingIt(t *testing.T) {
	allowFileURLs = true
	defer func() { allowFileURLs = false }()
	repo := writeDir(t, hello())
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "one")
	git(t, repo, "tag", "v1.0.0")
	git(t, repo, "tag", "-a", "-m", "two", "v1.1.0")
	bare := t.TempDir()
	git(t, bare, "clone", "-q", "--bare", repo, bare+"/x.git")
	tags, err := Tags(context.Background(), osSession(), "file://"+bare+"/x.git", t.TempDir())
	slices.Sort(tags)
	if err != nil || !slices.Equal(tags, []string{"v1.0.0", "v1.1.0"}) {
		t.Fatalf("tags %q, %v", tags, err)
	}
	_, err = Tags(context.Background(), osSession(), "file://"+bare+"/none.git", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "could not fetch file://"+bare+"/none.git") {
		t.Fatalf("an unreachable remote: %v", err)
	}
}
