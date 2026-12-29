package hostcall

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// stubCatalog: the opencode catalog over tests/stubs/opencode, as the test build asks it.
func stubCatalog(t *testing.T, key string, env map[string]string) (*Catalog, string) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "opencode.log")
	vars := map[string]string{"ABOX_TEST": "1", "OPENCODE_STUB_LOG": log, "OPENCODE_BIN_PATH": filepath.Join(root, "tests", "stubs", "opencode")}
	for k, v := range env {
		vars[k] = v
	}
	for k, v := range vars {
		if strings.HasPrefix(k, "OPENCODE_") {
			t.Setenv(k, v)
		}
	}
	getenv := func(k string) string {
		if v, ok := vars[k]; ok {
			return v
		}
		return os.Getenv(k)
	}
	c := &Catalog{Host: &Host{Runner: sys.OSRunner{}, FS: sys.OSFS{}, Getenv: getenv, Tree: root, CacheKey: key}}
	c.Harness = func(string) (string, string, []string) { return "opencode", "", []string{"OPENCODE_"} }
	return c, vars["OPENCODE_STUB_LOG"]
}

func asked(t *testing.T, log, op string) int {
	t.Helper()
	data, _ := os.ReadFile(log)
	return strings.Count(string(data), "opencode api "+op+" ")
}

func TestTheCatalogIsAskedOncePerQuestion(t *testing.T) {
	tmp := t.TempDir()
	c, log := stubCatalog(t, "", map[string]string{"TMPDIR": tmp})
	for i := 0; i < 3; i++ {
		got, ok := c.Ask(box.CatalogQuery{Provider: "deepseek"})
		if !ok || len(got.Providers) != 1 || len(got.Models) == 0 {
			t.Fatalf("no answer: %+v", got)
		}
	}
	if asked(t, log, "integration.list") != 1 || asked(t, log, "model.list") != 1 {
		data, _ := os.ReadFile(log)
		t.Fatalf("repeated questions must be answered from memory: %s", data)
	}
	if _, err := os.Stat(filepath.Join(tmp, "abox-hostcall.")); err == nil {
		t.Error("no shared directory without a cache key")
	}
}

func TestTheSharedCacheIsTrustedOnlyWhenOurs(t *testing.T) {
	tmp := t.TempDir()
	first, log := stubCatalog(t, "4242", map[string]string{"TMPDIR": tmp})
	if _, ok := first.Ask(box.CatalogQuery{}); !ok {
		t.Fatal("no answer")
	}
	second, _ := stubCatalog(t, "4242", map[string]string{"TMPDIR": tmp, "OPENCODE_STUB_LOG": log})
	if _, ok := second.Ask(box.CatalogQuery{}); !ok || asked(t, log, "integration.list") != 1 {
		t.Fatalf("a second process of the command asked again: %d", asked(t, log, "integration.list"))
	}
	if info, err := os.Lstat(filepath.Join(tmp, "abox-hostcall.4242")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the shared directory: %v", err)
	}
	other := filepath.Join(tmp, "abox-hostcall.77")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(other, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		c, _ := stubCatalog(t, "77", map[string]string{"TMPDIR": tmp, "OPENCODE_STUB_LOG": log})
		c.Ask(box.CatalogQuery{Provider: "groq"})
	}
	if asked(t, log, "provider.list") != 3 {
		t.Errorf("a cache directory with the wrong mode was trusted: %d", asked(t, log, "provider.list"))
	}
}

// The binary sees placeholders only: a real key in the caller's environment never reaches it.
func TestTheCallersKeysStayOut(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "a-real-looking-key")
	c, log := stubCatalog(t, "", map[string]string{"TMPDIR": t.TempDir()})
	if _, ok := c.Ask(box.CatalogQuery{Provider: "deepseek"}); !ok {
		t.Fatal("no answer")
	}
	data, _ := os.ReadFile(log)
	if !strings.Contains(string(data), "opencode api model.list set=") || strings.Contains(string(data), "foreign=G") {
		t.Errorf("the binary saw a real key: %s", data)
	}
}

func TestNoHarnessOrAMissingBinaryIsNoCatalog(t *testing.T) {
	c, _ := stubCatalog(t, "", map[string]string{"TMPDIR": t.TempDir(), "OPENCODE_BIN_PATH": filepath.Join(t.TempDir(), "opencode")})
	if _, ok := c.Ask(box.CatalogQuery{}); ok {
		t.Error("a missing binary answered")
	}
	c.Harness = func(string) (string, string, []string) { return "", "", nil }
	if _, ok := c.Ask(box.CatalogQuery{}); ok {
		t.Error("no harness answered")
	}
}

func TestTheOnlineCatalog(t *testing.T) {
	fx := t.TempDir()
	src, _ := filepath.Abs(filepath.Join("..", "..", "..", "..", "tests", "fixtures", "opencode"))
	for _, name := range []string{"integration-list.json", "provider-list.json", "model-list.json"} {
		data, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(fx, name), data, 0o644)
	}
	_ = os.WriteFile(filepath.Join(fx, "model-list-online.json"), []byte(`{"fail":true}`), 0o644)
	c, _ := stubCatalog(t, "", map[string]string{"TMPDIR": t.TempDir(), "OPENCODE_STUB_FIXTURES": fx})
	if _, ok := c.Ask(box.CatalogQuery{Provider: "groq"}); !ok {
		t.Error("the offline catalog answers")
	}
	if _, ok := c.Ask(box.CatalogQuery{Provider: "groq", Online: true}); ok {
		t.Error("an unreachable catalog host answered")
	}
}

// OpenCode lists nothing until a location's plugins settle: the catalog waits, and a stopped server answers nothing at
// once.
func TestTheCatalogWaitsForThePlugins(t *testing.T) {
	c, log := stubCatalog(t, "", map[string]string{"TMPDIR": t.TempDir(), "OPENCODE_STUB_SETTLE": "3"})
	got, ok := c.Ask(box.CatalogQuery{})
	if !ok || len(got.Providers) == 0 {
		t.Fatal("an unsettled listing was taken")
	}
	if n := asked(t, log, "plugin.list"); n < 3 {
		t.Errorf("the plugins were asked %d times", n)
	}
	bin := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	failing, _ := stubCatalog(t, "", map[string]string{"TMPDIR": t.TempDir(), "OPENCODE_BIN_PATH": bin})
	start := time.Now()
	if _, ok := failing.Ask(box.CatalogQuery{}); ok {
		t.Error("a server that stopped answered")
	}
	if time.Since(start) > 10*time.Second {
		t.Error("a server that stopped was waited for")
	}
}

// An empty integration list is no answer: OpenCode gave it before its plugins settled.
func TestAnEmptyIntegrationListIsNoCatalog(t *testing.T) {
	fx := t.TempDir()
	if err := os.WriteFile(filepath.Join(fx, "integration-list.json"), []byte(`{"location":{"directory":"/"},"data":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c, _ := stubCatalog(t, "", map[string]string{"TMPDIR": t.TempDir(), "OPENCODE_STUB_FIXTURES": fx})
	if _, ok := c.Ask(box.CatalogQuery{}); ok {
		t.Error("an empty integration list was taken")
	}
}

// The online question alone has the network and its own bound; test settings ride along in the test build only.
func TestOnlyTheOnlineQuestionAsksWithTheNetwork(t *testing.T) {
	var got []Call
	exec := execFunc(func(c Call) { got = append(got, c) })
	c := &Catalog{Host: &Host{FS: sys.OSFS{}, Getenv: func(string) string { return "" }, Exec: exec, Tree: t.TempDir()}}
	c.Harness = func(string) (string, string, []string) { return "h", "", []string{"H_"} }
	c.Ask(box.CatalogQuery{})
	c.Ask(box.CatalogQuery{Online: true})
	if len(got) != 2 || got[0].Network || !got[1].Network || got[0].Timeout != OfflineLimit || got[1].Timeout != OnlineLimit ||
		got[0].Ext != "h" || got[0].Export != "catalog" || got[0].Keep == nil || got[1].Keep != nil {
		t.Errorf("calls %+v", got)
	}
	t.Setenv("H_STUB", "x")
	c.Ask(box.CatalogQuery{Provider: "p"})
	if len(got) != 3 || len(got[2].Env) != 0 {
		t.Errorf("a box's call carries no test settings: %+v", got[2].Env)
	}
}

type execFunc func(Call)

func (f execFunc) Exec(_ context.Context, c Call, _ sys.Cmd) (sys.Result, error) {
	f(c)
	return sys.Result{Stdout: []byte(`{"result":{"providers":[{"id":"p","name":"P","key":{"env":[],"sealed":false},"custom":false}],"models":[],"next":null}}`)}, nil
}

// For root the offline answers are kept across commands; the online one never is.
func TestTheOfflineCatalogIsKeptForRootAcrossCommands(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(t.TempDir(), "hostcall-exports")
	_, log := stubCatalog(t, "", map[string]string{"TMPDIR": tmp})
	vars := map[string]string{"TMPDIR": tmp, "OPENCODE_STUB_LOG": log}
	command := func() *Catalog {
		c, _ := stubCatalog(t, "", vars)
		c.FS, c.Exec, c.ExportsDir, c.Euid = ownerFS{uid: 0}, Direct{Runner: sys.OSRunner{}}, dir, func() int { return 0 }
		return c
	}
	for i := 0; i < 2; i++ {
		c := command()
		if _, ok := c.Ask(box.CatalogQuery{}); !ok {
			t.Fatal("no catalog")
		}
		if _, ok := c.Ask(box.CatalogQuery{Online: true}); !ok {
			t.Fatal("no online catalog")
		}
	}
	if asked(t, log, "integration.list") != 3 || asked(t, log, "model.list") != 3 {
		data, _ := os.ReadFile(log)
		t.Fatalf("the second command asked again (or kept the online list):\n%s", data)
	}
}

// On the box a catalog question runs one at a time (the admin helper answers each web request in a process of its own,
// and a search asks per question): a second process's question waits for the first's run, then runs; an answer already
// kept waits for nothing.
func TestCatalogQuestionsRunOneAtATimeOnTheBox(t *testing.T) {
	dir, tree := filepath.Join(t.TempDir(), "hostcall-exports"), t.TempDir()
	var running, runs atomic.Int32
	var overlapped atomic.Bool
	enter := func() {
		runs.Add(1)
		if running.Add(1) > 1 {
			overlapped.Store(true)
		}
	}
	process := func(run func(Call)) *Catalog {
		c := &Catalog{Host: &Host{FS: ownerFS{uid: 0}, Getenv: func(string) string { return "" }, Exec: execFunc(run), Tree: tree,
			ExportsDir: dir, Euid: func() int { return 0 }}}
		c.Harness = func(string) (string, string, []string) { return "h", "", nil }
		return c
	}
	ask := func(c *Catalog, q string) <-chan bool {
		done := make(chan bool, 1)
		go func() { _, ok := c.Ask(box.CatalogQuery{Query: q}); done <- ok }()
		return done
	}
	firstIn, secondIn := make(chan struct{}), make(chan struct{})
	first := ask(process(func(Call) {
		enter()
		close(firstIn)
		select {
		case <-secondIn:
		case <-time.After(300 * time.Millisecond):
		}
		running.Add(-1)
	}), "a")
	<-firstIn
	second := ask(process(func(Call) { enter(); close(secondIn); running.Add(-1) }), "b")
	if !<-first || !<-second || overlapped.Load() || runs.Load() != 2 {
		t.Fatalf("two processes' questions ran together (overlapped %v, runs %d)", overlapped.Load(), runs.Load())
	}

	release, longIn := make(chan struct{}), make(chan struct{})
	long := ask(process(func(Call) { close(longIn); <-release }), "c")
	<-longIn
	select {
	case ok := <-ask(process(func(Call) { runs.Add(1) }), "a"):
		if !ok || runs.Load() != 2 {
			t.Errorf("the kept answer was asked again (ok %v, runs %d)", ok, runs.Load())
		}
	case <-time.After(5 * time.Second):
		t.Error("a question with a kept answer waited for another question's run")
	}
	close(release)
	<-long
}
