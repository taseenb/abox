package life

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The engine's world for the lifecycle's tests: copies of the engine's test helpers, on its exported API only.

func helloTree() map[string][]byte {
	return map[string][]byte{
		"extension.json": []byte(`{"id": "hello", "version": "1.0.0", "name": "Hello", "description": "d",
  "options": {"port": {"type": "number", "format": "port", "default": 8080, "description": "Its port."},
              "flag": {"type": "string", "default": "x", "description": "A word."}},
  "data": {"dirs": ["/var/lib/hello"], "backup": "data/backup", "restore": "data/restore"},
  "services": {"hello": {"run": ["/bin/hello", "--port", "{{options.port}}", "--flag", "{{options.flag}}"]},
    "tick": {"run": ["/bin/hello", "--tick"], "type": "oneshot"}}}`),
		"data/backup":  []byte("#!/bin/sh\n"),
		"data/restore": []byte("#!/bin/sh\n"),
	}
}

// withIcon gives files the icon every extension needs, when its manifest names none.
func withIcon(files map[string][]byte) {
	if m := string(files[ext.ManifestFile]); !strings.Contains(m, `"icon"`) {
		files[ext.ManifestFile] = []byte(strings.Replace(m, "{", `{"icon": "icon.png", `, 1))
		files["icon.png"] = ext.PlaceholderIcon()
	}
}

func writeOutside(t *testing.T, p box.Paths, id string, files map[string][]byte) string {
	t.Helper()
	withIcon(files)
	dir := filepath.Join(box.OutsideCatalog(p), id)
	tree := filepath.Join(dir, ext.OutsideTree)
	for rel, data := range files {
		mode := os.FileMode(0o644)
		if strings.HasPrefix(rel, "hooks/") || strings.HasPrefix(rel, "data/") {
			mode = 0o755
		}
		writeTestFile(t, filepath.Join(tree, rel), string(data), mode)
	}
	writeTestFile(t, filepath.Join(dir, ext.SourceFile), fmt.Sprintf(`{"v": 1, "kind": "dir", "location": "/src/%s",
  "digest": %q, "files": %d, "bytes": 1, "added_at": "2026-11-19T00:00:00Z", "added_by": "admin", "via": "cli"}`,
		id, ext.DigestFiles(files), len(files)), 0o600)
	return tree
}

// fillDump writes a file into the folder a backup hook is given.
func fillDump(c sys.Cmd) {
	dir, backup := "", slices.ContainsFunc(c.Args, func(a string) bool { return strings.Contains(a, "abox-hook-") && strings.Contains(a, "_backup-") })
	for _, a := range c.Args {
		if i := strings.Index(a, ":"+ext.SandboxDump); i >= 0 && backup {
			f := strings.Fields(a[:i])
			dir = f[len(f)-1]
		}
	}
	if dir == "" && c.Name != "systemd-run" && strings.HasSuffix(c.Name, "backup") && len(c.Args) > 0 {
		dir = c.Args[len(c.Args)-1]
	}
	if dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "dump"), []byte("rows"), 0o600)
	}
}

func transient(t *testing.T, args []string) (unit string, props, env, exec []string) {
	t.Helper()
	if !slices.Equal(args[:4], []string{"--wait", "--pipe", "--collect", "--quiet"}) {
		t.Fatalf("not a waited transient unit: %q", args)
	}
	for i, a := range args[4:] {
		switch {
		case strings.HasPrefix(a, "--unit="):
			unit = strings.TrimPrefix(a, "--unit=")
		case strings.HasPrefix(a, "--uid="), strings.HasPrefix(a, "--gid="):
			t.Errorf("an outside hook runs as root, systemd-run's default: %q", a)
		case strings.HasPrefix(a, "--property="):
			props = append(props, strings.TrimPrefix(a, "--property="))
		case strings.HasPrefix(a, "--setenv="):
			env = append(env, strings.TrimPrefix(a, "--setenv="))
		default:
			return unit, props, env, args[4+i:]
		}
	}
	return unit, props, env, nil
}

// unwrapHooks answers the sandboxed hooks under dir by running the program the transient unit names, so a test's rules
// for the hook itself answer it.
func unwrapHooks(run *systest.FakeRunner, dir string) {
	inner := func(c sys.Cmd) (sys.Cmd, bool) {
		if c.Name != "systemd-run" || len(c.Args) < 4 {
			return sys.Cmd{}, false
		}
		out := sys.Cmd{Stdout: c.Stdout, Stderr: c.Stderr}
		var bound string
		for i, a := range c.Args[4:] {
			switch {
			case strings.HasPrefix(a, "--unit="), strings.HasPrefix(a, "--uid="), strings.HasPrefix(a, "--gid="):
			case strings.HasPrefix(a, "--property="):
				p := strings.TrimPrefix(a, "--property=")
				if v, ok := strings.CutPrefix(p, "RuntimeMaxSec="); ok {
					n, _ := strconv.Atoi(v)
					out.Timeout = time.Duration(n) * time.Second
				}
				if j := strings.Index(p, ":"+ext.SandboxDump); j >= 0 {
					f := strings.Fields(p[:j])
					bound = f[len(f)-1]
				}
			case strings.HasPrefix(a, "--setenv="):
				out.Env = append(out.Env, strings.TrimPrefix(a, "--setenv="))
			default:
				exec := slices.Clone(c.Args[4+i:])
				if !slices.ContainsFunc(exec, func(w string) bool { return strings.HasPrefix(w, dir+"/") }) {
					return sys.Cmd{}, false
				}
				if n := len(exec) - 1; bound != "" && exec[n] == ext.SandboxDump {
					exec[n] = bound
				}
				out.Name, out.Args = exec[0], exec[1:]
				return out, true
			}
		}
		return sys.Cmd{}, false
	}
	run.OnCmd(func(c sys.Cmd) bool { _, ok := inner(c); return ok }).Responds(func(c sys.Cmd) sys.Result {
		cmd, _ := inner(c)
		res, err := run.Run(context.Background(), cmd)
		if err != nil {
			return sys.Result{ExitCode: 127}
		}
		return res
	})
}

func there(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	return err == nil
}

func entry(kind, key string) ext.Entry { return ext.Entry{Kind: kind, Key: key} }

func entryWith(kind, key string, data ext.EntryData) ext.Entry {
	return ext.Entry{Kind: kind, Key: key, Data: data}
}
