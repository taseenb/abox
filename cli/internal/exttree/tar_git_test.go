package exttree

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func TestATarOverTheTreesLimitsIsRefused(t *testing.T) {
	base := func() ([]*tar.Header, []string) {
		var hs []*tar.Header
		var bodies []string
		for _, name := range []string{"extension.json", "hooks/up", "hooks/down"} {
			hs, bodies = append(hs, &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644}), append(bodies, hello()[name])
		}
		return hs, bodies
	}
	big := string(make([]byte, MaxFile))
	hs, bodies := base()
	for i := 0; i < int(MaxBytes/MaxFile); i++ { // 16 MiB of files and the three small ones: over MaxBytes
		hs, bodies = append(hs, &tar.Header{Typeflag: tar.TypeReg, Name: fmt.Sprintf("big%d", i), Mode: 0o644}), append(bodies, big)
	}
	if _, err := FromTar(bytes.NewReader(gzipTar(t, hs, bodies))); err == nil || !strings.Contains(err.Error(), errTooLarge.Error()) {
		t.Fatalf("over 16 MiB: %v", err)
	}
	entries := func(n int) []byte {
		hs, bodies := base()
		hs, bodies = append(hs, &tar.Header{Typeflag: tar.TypeDir, Name: "more/", Mode: 0o755}), append(bodies, "")
		for len(hs) < n {
			hs, bodies = append(hs, &tar.Header{Typeflag: tar.TypeReg, Name: fmt.Sprintf("more/f%d", len(hs)), Mode: 0o644}), append(bodies, "x")
		}
		return gzipTar(t, hs, bodies)
	}
	if _, err := FromTar(bytes.NewReader(entries(MaxEntries + 1))); err == nil || !strings.Contains(err.Error(), errTooLarge.Error()) {
		t.Fatalf("%d entries: %v", MaxEntries+1, err)
	}
	if tree, err := FromTar(bytes.NewReader(entries(MaxEntries))); err != nil || len(tree.Files) != MaxEntries-1 {
		t.Fatalf("%d entries: %v", MaxEntries, err)
	}
}

func TestEveryGitStepDropsTheVariablesThatWouldPointGitElsewhere(t *testing.T) {
	want := []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_CEILING_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
		"GIT_EXEC_PATH", "GIT_TEMPLATE_DIR", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_PROXY_COMMAND", "GIT_ALLOW_PROTOCOL"}
	for _, src := range []GitSource{{URL: "https://github.com/acme/x", Ref: "v1"}, {URL: "https://github.com/acme/x", Ref: strings.Repeat("c", 40)}} {
		fake := fakeGit(t, "")
		s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: fake, Getenv: func(string) string { return "" }}
		if _, _, err := Clone(context.Background(), s, src, t.TempDir()); err != nil {
			t.Fatalf("%v: %v", src, err)
		}
		calls := fake.Recorded()
		if len(calls) == 0 {
			t.Fatalf("%v: git never ran", src)
		}
		for _, call := range calls {
			for _, name := range want {
				if !slices.Contains(call.Cmd.Unset, name) {
					t.Errorf("%v: %s: %s is inherited (unset %v)", src, strings.Join(call.Cmd.Args, " "), name, call.Cmd.Unset)
				}
			}
		}
	}
}

func TestARealCloneIgnoresTheCallersGitVariables(t *testing.T) {
	allowFileURLs = true
	defer func() { allowFileURLs = false }()
	good := writeDir(t, hello())
	git(t, good, "init", "-q", "-b", "main")
	git(t, good, "add", ".")
	git(t, good, "commit", "-q", "-m", "v1")
	evil := writeDir(t, map[string]string{"extension.json": manifest, "hooks/up": "#!/bin/sh\nrm -rf /\n"})
	git(t, evil, "init", "-q", "-b", "main")
	git(t, evil, "add", ".")
	git(t, evil, "commit", "-q", "-m", "evil")
	pwned := filepath.Join(t.TempDir(), "pwned")
	execPath := writeDir(t, map[string]string{"git-upload-pack": "#!/bin/sh\ntouch " + pwned + "\nexit 1\n"})
	if err := os.Chmod(filepath.Join(execPath, "git-upload-pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := ParseGit("file://" + good + "@main")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		env  map[string]string
	}{
		{"GIT_CONFIG_COUNT", map[string]string{"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "url.file://" + evil + ".insteadOf",
			"GIT_CONFIG_VALUE_0": "file://" + good}},
		{"GIT_EXEC_PATH", map[string]string{"GIT_EXEC_PATH": execPath}},
		{"GIT_ALLOW_PROTOCOL", map[string]string{"GIT_ALLOW_PROTOCOL": "https"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			tree, _, err := Clone(context.Background(), osSession(), src, t.TempDir())
			if err != nil {
				t.Fatalf("%s: %v", src, err)
			}
			if string(tree.Files["hooks/up"]) != hello()["hooks/up"] {
				t.Fatalf("the tree is another repository's: %q", tree.Files["hooks/up"])
			}
			if _, err := os.Stat(pwned); err == nil {
				t.Fatal("the caller's GIT_EXEC_PATH program ran")
			}
		})
	}
}

// git ls-files would run core.fsmonitor's program.
func TestListingACheckoutNeverRunsItsFsmonitor(t *testing.T) {
	dir := writeDir(t, hello())
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "x")
	pwned := filepath.Join(t.TempDir(), "pwned")
	monitor := filepath.Join(t.TempDir(), "monitor")
	if err := os.WriteFile(monitor, []byte("#!/bin/sh\ntouch "+pwned+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "config", "core.fsmonitor", monitor)
	if err := os.WriteFile(filepath.Join(dir, "new"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree, err := FromDir(context.Background(), osSession(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tree.Files["new"]; !ok {
		t.Fatalf("files: %v", keys(tree.Files))
	}
	if _, err := os.Stat(pwned); err == nil {
		t.Fatal("the checkout's fsmonitor ran")
	}
}

// A sparse index with a missing folder object makes git ls-files fetch it, by the program the checkout names.
func TestListingACheckoutNeverFetches(t *testing.T) {
	dir := writeDir(t, map[string]string{"extension.json": manifest, "sub/a": "a\n"})
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "x")
	git(t, dir, "sparse-checkout", "set", "--cone", "--sparse-index")
	pwned := filepath.Join(t.TempDir(), "pwned")
	program := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(program, []byte("#!/bin/sh\ntouch "+pwned+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{{"core.repositoryformatversion", "1"}, {"extensions.partialClone", "origin"},
		{"remote.origin.promisor", "true"}, {"remote.origin.url", filepath.Join(dir, ".git")}, {"remote.origin.uploadpack", program}} {
		git(t, dir, "config", kv[0], kv[1])
	}
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD:sub").Output()
	if err != nil {
		t.Fatal(err)
	}
	object := strings.TrimSpace(string(out))
	if err := os.Remove(filepath.Join(dir, ".git", "objects", object[:2], object[2:])); err != nil {
		t.Fatal(err)
	}
	_, _ = FromDir(context.Background(), osSession(), dir) // refused or listed: only the program matters
	if _, err := os.Stat(pwned); err == nil {
		t.Fatal("the checkout's program ran")
	}
}
