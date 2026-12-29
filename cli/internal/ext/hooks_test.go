package ext

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A hook is NAME.ts, NAME.mjs or NAME.js, run by the box's Node, or a script with a #! line.

func TestAHookRunsWithTheBoxsNodeOrItself(t *testing.T) {
	for _, c := range []struct {
		rel  string
		want []string
	}{
		{"hooks/up.ts", []string{"/opt/abox/node/current/bin/node", "/x/hooks/up.ts", "/dump"}},
		{"hooks/up.mjs", []string{"/opt/abox/node/current/bin/node", "/x/hooks/up.mjs", "/dump"}},
		{"hooks/up.js", []string{"/opt/abox/node/current/bin/node", "/x/hooks/up.js", "/dump"}},
		{"hooks/up", []string{"/x/hooks/up", "/dump"}},
		{"hooks/up.sh", []string{"/x/hooks/up.sh", "/dump"}},
		{"hooks/up.mts", []string{"/x/hooks/up.mts", "/dump"}},
	} {
		if got := HookArgv("/opt/abox", "/x", c.rel, "/dump"); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.rel, got, c.want)
		}
	}
	env := HookEnv{ID: "hello", Dir: "/x", Options: "{}", Role: "up", AgentsUser: "abox-agent", AgentsUID: "1002",
		Home: "/home/abox-agent", Arch: "arm64"}
	if want := []string{"ABOX_EXT_ID=hello", "ABOX_EXT_DIR=/x", "ABOX_EXT_OPTIONS={}", "ABOX_HOOK=up",
		"ABOX_AGENTS_USER=abox-agent", "ABOX_AGENTS_UID=1002", "ABOX_AGENTS_HOME=/home/abox-agent", "ABOX_ARCH=arm64"}; !slices.Equal(env.List(), want) {
		t.Errorf("environment %q", env.List())
	}
	m := &Manifest{Capabilities: &Capabilities{Docker: &DockerAccess{Images: map[string]string{"db": dbImage, "app": "x:1@sha256:" + digest}}}}
	env.Images = ImagesEnv(m)
	if got := env.List(); got[len(got)-1] != `ABOX_EXT_IMAGES={"app":"x:1@sha256:`+digest+`","db":"`+dbImage+`"}` {
		t.Errorf("with images %q", got)
	}
	if got := (HookEnv{ID: "hello", Compose: "abox-hello"}).List(); !slices.Equal(got[len(got)-2:], []string{"COMPOSE_PROJECT_NAME=abox-hello", "ABOX_BRIDGE=" + Bridge("hello")}) {
		t.Errorf("with Compose files %q", got)
	}
	if slices.ContainsFunc(env.List(), func(v string) bool {
		return strings.HasPrefix(v, "COMPOSE_PROJECT_NAME=") || strings.HasPrefix(v, "ABOX_BRIDGE=")
	}) {
		t.Errorf("without Compose files %q", env.List())
	}
	if ImagesEnv(&Manifest{Capabilities: &Capabilities{Docker: &DockerAccess{}}}) != "" || ImagesEnv(&Manifest{}) != "" {
		t.Error("ABOX_EXT_IMAGES without images")
	}
	// a harness's sealed key names, sorted; none sealed is said too (a sign-in); not a harness: not said
	if got := (HookEnv{Harness: true, SealedKeys: []string{"provider_openai", "provider_anthropic"}}).List(); !slices.Contains(got, "ABOX_SEALED_KEYS=provider_anthropic,provider_openai") {
		t.Errorf("a harness's sealed keys %q", got)
	}
	if got := (HookEnv{Harness: true}).List(); !slices.Contains(got, "ABOX_SEALED_KEYS=") {
		t.Errorf("a harness with no key sealed %q", got)
	}
	if slices.ContainsFunc(env.List(), func(v string) bool { return strings.HasPrefix(v, "ABOX_SEALED_KEYS=") }) {
		t.Errorf("not a harness %q", env.List())
	}
}

func TestAHookIsNodeCodeOrAScriptThatDoesNotNameNode(t *testing.T) {
	type hook struct{ name, text string }
	tree := func(up, down hook) map[string][]byte {
		files := outsideHello()
		files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"backup": "data/backup", "restore": "data/restore"`,
			`"backup": "`+up.name+`", "restore": "`+down.name+`"`, 1))
		delete(files, "data/backup")
		delete(files, "data/restore")
		files[up.name], files[down.name] = []byte(up.text), []byte(down.text)
		return files
	}
	for _, c := range []struct {
		name     string
		up, down hook
		want     []string
	}{
		{"typescript and javascript, no #! line", hook{"hooks/up.ts", "import fs from 'node:fs';\n"}, hook{"hooks/down.mjs", "export {};\n"}, nil},
		{"javascript with a #! line Node skips", hook{"hooks/up.js", "#!/usr/bin/env node\nconsole.log(1);\n"}, hook{"hooks/down.ts", "\n"}, nil},
		{"scripts", hook{"hooks/up", "#!/bin/sh\necho up\n"}, hook{"hooks/down.sh", "#!/usr/bin/env bash\n"}, nil},
		{"a script without #!", hook{"hooks/up", "echo up\n"}, hook{"hooks/down", "#!/bin/sh\n"},
			[]string{"hooks/up: a hook is NAME.ts, NAME.mjs or NAME.js (run by the box's Node) or a script with a #! line"}},
		{"scripts naming node", hook{"hooks/up", "#!/usr/bin/env node\n"}, hook{"hooks/down", "#!/usr/bin/nodejs\n"}, []string{
			"hooks/up: its #! line names node, which is not on the box's PATH. Rename the file to hooks/up.ts or hooks/up.js",
			"hooks/down: its #! line names node"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, problems := loadOutside(t, tree(c.up, c.down))
			if len(problems) != len(c.want) {
				t.Fatalf("problems:\n%s", strings.Join(problems, "\n"))
			}
			for i, w := range c.want {
				if !strings.Contains(problems[i], w) {
					t.Errorf("problem %q, want %q in it", problems[i], w)
				}
			}
		})
	}
}

// abox's own hooks keep their release mode: a script must be executable, a Node hook need not be. Outside modes are
// abox's.
func TestAboxsOwnScriptHookMustBeExecutable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ext-test")
	copyTree(t, "testdata/ext-test", dir)
	if err := os.Chmod(filepath.Join(dir, "hooks/restore"), 0o644); err != nil {
		t.Fatal(err)
	}
	v := Validate(osReader(), dir)
	if v.OK || !slices.Equal(v.Problems, []string{"extension ext-test: hooks/restore is not executable"}) {
		t.Errorf("%+v", v)
	}

	editManifest(t, dir, func(m map[string]any) { section(m, "data")["restore"] = "hooks/restore.ts" })
	write(t, filepath.Join(dir, "hooks/restore.ts"), "export {};\n")
	if v := Validate(osReader(), dir); !v.OK {
		t.Errorf("a Node hook of mode 0644: %+v", v)
	}
}

// One real run: Node (22.18+ strips types) runs a TypeScript backup hook with no build, reading its environment and
// writing its directory. Non-erasable syntax (an enum) fails at run time.
func TestATypeScriptHookRunsOnARealNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on PATH")
	}
	version, err := exec.Command(node, "-p", "process.versions.node").Output()
	if err != nil {
		t.Fatal(err)
	}
	var major, minor int
	if _, err := fmt.Sscanf(string(version), "%d.%d", &major, &minor); err != nil || major < 22 || major == 22 && minor < 18 {
		t.Skipf("node %s strips no types by default", strings.TrimSpace(string(version)))
	}
	tree, dir, dump := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Dir(NodeBin(tree)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(node, NodeBin(tree)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "hooks/backup.ts"), `import { writeFileSync } from "node:fs";
import { join } from "node:path";

type Options = { greeting?: string };
const options: Options = JSON.parse(process.env.ABOX_EXT_OPTIONS ?? "{}");
const into: string = process.argv[2];
writeFileSync(join(into, "dump.txt"), `+"`${process.env.ABOX_HOOK} ${process.env.ABOX_EXT_ID} ${options.greeting} ${process.env.ABOX_AGENTS_UID}\\n`"+`);
`)
	write(t, filepath.Join(dir, "hooks/restore.ts"), "enum Kind { A }\nconsole.log(Kind.A);\n")
	env := HookEnv{ID: "hello", Dir: dir, Options: `{"greeting":"hi"}`, Role: "backup", AgentsUser: "abox-agent",
		AgentsUID: "1002", Home: "/home/abox-agent", Arch: "amd64"}
	run := func(rel string) ([]byte, error) {
		argv := HookArgv(tree, dir, rel, dump)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = append([]string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}, env.List()...)
		return cmd.CombinedOutput()
	}
	if out, err := run("hooks/backup.ts"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, err := os.ReadFile(filepath.Join(dump, "dump.txt")); err != nil || string(got) != "backup hello hi 1002\n" {
		t.Errorf("the hook wrote %q (%v)", got, err)
	}
	if out, err := run("hooks/restore.ts"); err == nil {
		t.Errorf("an enum ran: %s", out)
	}
}
