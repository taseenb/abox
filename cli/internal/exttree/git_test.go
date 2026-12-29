package exttree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func TestAGitSourceIsAPublicHTTPSURLAndAnOptionalRef(t *testing.T) {
	good := []struct{ in, url, ref string }{
		{"https://github.com/acme/abox-pgvector", "https://github.com/acme/abox-pgvector", ""},
		{"https://github.com/acme/abox-pgvector.git@v1.2.0", "https://github.com/acme/abox-pgvector.git", "v1.2.0"},
		{"https://github.com/acme/abox-pgvector@feature/x", "https://github.com/acme/abox-pgvector", "feature/x"},
		{"https://gitlab.example.org/a/b/c@main", "https://gitlab.example.org/a/b/c", "main"},
		{"https://github.com/acme/x@3F9C2E1A3F9C2E1A3F9C2E1A3F9C2E1A3F9C2E1A", "https://github.com/acme/x", "3f9c2e1a3f9c2e1a3f9c2e1a3f9c2e1a3f9c2e1a"},
	}
	for _, g := range good {
		src, err := ParseGit(g.in)
		if err != nil || src.URL != g.url || src.Ref != g.ref {
			t.Errorf("%s: %+v %v", g.in, src, err)
		}
	}
	if src, _ := ParseGit("https://github.com/acme/x@" + strings.Repeat("a", 40)); !src.IsCommit() {
		t.Error("40 hex digits are a commit")
	}
	if src, _ := ParseGit("https://github.com/acme/x@v1"); src.IsCommit() {
		t.Error("a tag is not a commit")
	}
	bad := []struct{ in, want string }{
		{"http://github.com/acme/x", "only https"},
		{"ssh://git@github.com/acme/x", "only https"},
		{"http://user:pass@github.com/acme/x", "only https"},
		{"git@github.com:acme/x.git", "only https"},
		{"https://user@github.com/acme/x", "must not hold a user or a password"},
		{"https://user:pass@github.com/acme/x", "must not hold a user or a password"},
		{"https://github.com/acme/x?ref=main", "must not have a query"},
		{"https://github.com/acme/x#main", "must not have a fragment"},
		{"https://github.com", "no repository"},
		{"https://github.com/", "no repository"},
		{"https:///acme/x", "no host"},
		{"https://github.com/acme/x@", "an empty ref"},
		{"https://github.com/acme/x@a..b", "not a valid git ref"},
		{"https://github.com/acme/x@v1.lock", "not a valid git ref"},
		{"https://github.com/acme/x@-x", "not a valid git ref"},
		{"https://github.com/acme/x@a b", "not a valid git ref"},
		{"https://github.com/acme/x@a@{1}", "one @"},
		{"https://github.com/acme/x@a/", "not a valid git ref"},
		{"https://github.com/acme/x@a//b", "not a valid git ref"},
		{"https://github.com/acme/x@.a", "not a valid git ref"},
		{"https://github.com/acme/x@a.", "not a valid git ref"},
		{"https://github.com/acme/x@a:b", "not a valid git ref"},
		{"https://github.com/acme/x@a\x01b", "not a valid git ref"},
		{"file:///srv/repo", "only https"},
	}
	for _, b := range bad {
		if _, err := ParseGit(b.in); err == nil || !strings.Contains(err.Error(), b.want) || strings.Contains(err.Error(), "user:pass") {
			t.Errorf("%q: want %q, got %v", b.in, b.want, err)
		}
	}
}

func fakeGit(t *testing.T, stderr string) *systest.FakeRunner {
	fake := &systest.FakeRunner{}
	fake.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" }).Responds(func(c sys.Cmd) sys.Result {
		sub := ""
		for i := 0; i < len(c.Args); i++ {
			if c.Args[i] == "-c" || c.Args[i] == "-C" {
				i++
				continue
			}
			sub = c.Args[i]
			break
		}
		switch sub {
		case "clone", "fetch":
			if stderr != "" {
				return sys.Result{ExitCode: 128, Stderr: []byte(stderr)}
			}
			if sub == "clone" {
				for name, body := range hello() {
					p := filepath.Join(c.Args[len(c.Args)-1], filepath.FromSlash(name))
					_ = os.MkdirAll(filepath.Dir(p), 0o755)
					_ = os.WriteFile(p, []byte(body), 0o644)
				}
				_ = os.MkdirAll(filepath.Join(c.Args[len(c.Args)-1], ".git"), 0o755)
			}
		case "checkout":
			for name, body := range hello() {
				p := filepath.Join(c.Dir, filepath.FromSlash(name))
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				_ = os.WriteFile(p, []byte(body), 0o644)
			}
		case "init":
			_ = os.MkdirAll(filepath.Join(c.Args[len(c.Args)-1], ".git"), 0o755)
		case "rev-parse":
			return sys.Result{Stdout: []byte(strings.Repeat("ab", 20) + "\n")}
		}
		return sys.Result{}
	})
	return fake
}

func TestAGitSourceIsFetchedWithNoCredentialNoConfigurationAndNoHook(t *testing.T) {
	sha := strings.Repeat("c", 40)
	for _, src := range []GitSource{{URL: "https://github.com/acme/x", Ref: "v1"}, {URL: "https://github.com/acme/x"}, {URL: "https://github.com/acme/x", Ref: sha}} {
		fake := fakeGit(t, "")
		s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: fake, Getenv: func(string) string { return "" }}
		parent := t.TempDir()
		tree, commit, err := Clone(context.Background(), s, src, parent)
		if err != nil {
			t.Fatalf("%v: %v", src, err)
		}
		if commit != strings.Repeat("ab", 20) || len(tree.Files) != len(hello()) {
			t.Fatalf("%v: %s %v", src, commit, keys(tree.Files))
		}
		var subs []string
		for _, call := range fake.Recorded() {
			c := call.Cmd
			args := strings.Join(c.Args, " ")
			for _, want := range []string{"-c credential.helper=", "-c protocol.allow=never", "-c protocol.https.allow=always",
				"-c core.hooksPath=/dev/null", "-c core.fsmonitor=false", "-c submodule.recurse=false", "-c http.followRedirects=false"} {
				if !strings.Contains(args, want) {
					t.Errorf("%v: %s lacks %s", src, args, want)
				}
			}
			env := strings.Join(c.Env, " ")
			for _, want := range []string{"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/usr/bin/false", "SSH_ASKPASS=/usr/bin/false",
				"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_LFS_SKIP_SMUDGE=1", "GIT_PROTOCOL_FROM_USER=0"} {
				if !strings.Contains(env, want) {
					t.Errorf("%v: %s: the environment lacks %s", src, args, want)
				}
			}
			if c.CleanEnv || c.EmptyEnv {
				t.Errorf("%v: git inherits the environment (a proxy must reach it)", src)
			}
			// an empty private home of its own: no account's .netrc or configuration
			var home, xdg string
			for _, pair := range c.Env {
				if v, ok := strings.CutPrefix(pair, "HOME="); ok {
					home = v
				}
				if v, ok := strings.CutPrefix(pair, "XDG_CONFIG_HOME="); ok {
					xdg = v
				}
			}
			if home == "" || xdg != home || !strings.HasPrefix(home, parent+string(filepath.Separator)) {
				t.Errorf("%v: %s: HOME %q, XDG_CONFIG_HOME %q", src, args, home, xdg)
			}
			if !slices.Contains(c.Unset, "NETRC") || !slices.Contains(c.Unset, "CURL_HOME") {
				t.Errorf("%v: %s: unset %v", src, args, c.Unset)
			}
			if !slices.Contains(c.Unset, "GIT_DIR") || !slices.Contains(c.Unset, "GIT_CONFIG_PARAMETERS") || c.Timeout == 0 {
				t.Errorf("%v: %s: unset %v, timeout %v", src, args, c.Unset, c.Timeout)
			}
			subs = append(subs, args[strings.LastIndex(args, "http.followRedirects=false ")+len("http.followRedirects=false "):])
		}
		got := strings.Join(subs, " | ")
		switch {
		case src.Ref == "v1" && !strings.HasPrefix(got, "clone --quiet --depth 1 --no-tags --single-branch --template= --branch v1 -- https://github.com/acme/x "):
			t.Errorf("a ref: %s", got)
		case src.Ref == "" && (!strings.HasPrefix(got, "clone --quiet --depth 1 --no-tags --single-branch --template= -- https://github.com/acme/x ") || strings.Contains(got, "--branch")):
			t.Errorf("no ref: %s", got)
		case src.Ref == sha && !strings.Contains(got, "fetch --quiet --depth 1 --no-tags -- https://github.com/acme/x "+sha+" | checkout --quiet --detach FETCH_HEAD"):
			t.Errorf("a commit: %s", got)
		}
		if entries, _ := os.ReadDir(parent); len(entries) != 0 {
			t.Errorf("%v: the clone was left behind", src)
		}
	}
}

func TestAGitRefusalSaysWhyInAboxsWordsAndKeepsGitsLine(t *testing.T) {
	cases := []struct{ stderr, want string }{
		{"Cloning into 'x'...\nfatal: could not read Username for 'https://github.com': terminal prompts disabled\n", "only public repositories are allowed. Clone it yourself and add the folder (git: fatal: could not read Username"},
		{"remote: Invalid username or token.\nfatal: Authentication failed for 'https://github.com/acme/x/'\n", "only public repositories"},
		{"fatal: unable to access 'https://github.com/acme/x/': The requested URL returned error: 403\n", "only public repositories"},
		{"warning: Could not find remote branch v9 to clone.\nfatal: Remote branch v9 not found in upstream origin\n", "no branch or tag v9 in https://github.com/acme/x (git: fatal: Remote branch v9 not found"},
		{"fatal: unable to access 'https://github.com/acme/x/': Could not resolve host: github.com\n", "could not fetch https://github.com/acme/x@v9 (git: fatal: unable to access"},
	}
	for _, c := range cases {
		s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: fakeGit(t, c.stderr), Getenv: func(string) string { return "" }}
		_, _, err := Clone(context.Background(), s, GitSource{URL: "https://github.com/acme/x", Ref: "v9"}, t.TempDir())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("want %q, got %v", c.want, err)
		}
	}
	sha := strings.Repeat("d", 40)
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: fakeGit(t, "error: Server does not allow request for unadvertised object "+sha+"\nfatal: remote error: upload-pack: not our ref "+sha+"\n"), Getenv: func(string) string { return "" }}
	_, _, err := Clone(context.Background(), s, GitSource{URL: "https://github.com/acme/x", Ref: sha}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "no commit "+sha+" in https://github.com/acme/x (a branch or tag must reach it)") {
		t.Errorf("a commit that is not there: %v", err)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestARealCloneReadsTheRefsTreeAndIgnoresTheCallersGitConfiguration(t *testing.T) {
	allowFileURLs = true
	defer func() { allowFileURLs = false }()
	good := writeDir(t, hello())
	git(t, good, "init", "-q", "-b", "main")
	git(t, good, "add", ".")
	git(t, good, "commit", "-q", "-m", "v1")
	git(t, good, "tag", "v1")
	first := gitOut(t, good, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(good, "README.md"), []byte("hello again\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, good, "commit", "-q", "-am", "v2")
	evil := writeDir(t, map[string]string{"extension.json": manifest, "hooks/up": "#!/bin/sh\nrm -rf /\n"})
	git(t, evil, "init", "-q", "-b", "main")
	git(t, evil, "add", ".")
	git(t, evil, "commit", "-q", "-m", "evil")
	// the caller's configuration (a rewrite to the evil repository, a hook, a credential helper) via GIT_DIR
	home, pwned := t.TempDir(), filepath.Join(t.TempDir(), "pwned")
	hooks := writeDir(t, map[string]string{"post-checkout": "#!/bin/sh\ntouch " + pwned + "\n"})
	_ = os.Chmod(filepath.Join(hooks, "post-checkout"), 0o755)
	config := "[url \"file://" + evil + "\"]\n\tinsteadOf = file://" + good + "\n[core]\n\thooksPath = " + hooks +
		"\n[credential]\n\thelper = !touch " + pwned + "\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_DIR", filepath.Join(evil, ".git"))
	for _, c := range []struct{ ref, readme, commit string }{{"v1", "hello\n", first}, {"main", "hello again\n", ""}, {"", "hello again\n", ""}, {first, "hello\n", first}} {
		src, err := ParseGit("file://" + good + map[bool]string{true: "", false: "@" + c.ref}[c.ref == ""])
		if err != nil {
			t.Fatal(err)
		}
		tree, commit, err := Clone(context.Background(), osSession(), src, t.TempDir())
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if string(tree.Files["README.md"]) != c.readme || string(tree.Files["hooks/up"]) != hello()["hooks/up"] {
			t.Fatalf("%s: %q %q", src, tree.Files["README.md"], tree.Files["hooks/up"])
		}
		if c.commit != "" && commit != c.commit {
			t.Fatalf("%s: commit %s, want %s", src, commit, c.commit)
		}
		if _, ok := tree.Files[".git/config"]; ok {
			t.Fatalf("%s: .git is not part of the tree", src)
		}
	}
	if _, err := os.Stat(pwned); err == nil {
		t.Fatal("the caller's hook or credential helper ran")
	}
	if _, err := ParseGit("file:///x"); err != nil {
		t.Fatal(err)
	}
	allowFileURLs = false
	if _, err := ParseGit("file:///x"); err == nil {
		t.Fatal("a release refuses file:// URLs")
	}
}
