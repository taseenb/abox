package remote

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// FetchRelease must accept the real release tree (`git archive --format=tar HEAD`, gzipped), not only hand-built ones.
func TestTheTreeScriptsReleaseBuildsPassesTheClientsInspection(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := writeTree(t, "1.2.3", map[string]string{"web/dist/index.html": "ui\n"})
	git := func(args ...string) []byte {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.Output()
		if err != nil {
			t.Skipf("git %v: %v", args, err)
		}
		return out
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", "release")
	archive := git("archive", "--format=tar", "HEAD")
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(archive)
	_ = zw.Close()

	files, _, _, err := inspectTree(gz.Bytes(), "1.2.3")
	if err != nil {
		t.Fatalf("the tree release.sh builds is refused: %v", err)
	}
	if files < 5 {
		t.Fatalf("%d files", files)
	}
	f := fakeRelease("1.2.3", gz.Bytes(), sha(gz.Bytes())+"  abox-1.2.3-tree.tar.gz\n")
	if tree, err := FetchRelease(context.Background(), sessionWith(f, nil), "1.2.3", ArchAmd64); err != nil || tree.Version != "1.2.3" {
		t.Fatalf("%v %+v", err, tree)
	}
	if !strings.Contains(string(archive[:512]), "pax_global_header") {
		t.Log("this git writes no pax global header; the test then proves less")
	}
}
