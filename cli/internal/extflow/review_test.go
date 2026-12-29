package extflow

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func TestTheConsentFlagsWhatAPersonCannotReview(t *testing.T) {
	m := &ext.Manifest{ID: "hello", Version: "1.0.0", Name: "Hello", Data: &ext.Data{Backup: "hooks/up.js"}}
	minified := append(bytes.Repeat([]byte("x"), 48211), "\n"+strings.Repeat("y\n", 200<<10)...)
	files := map[string][]byte{
		ext.ManifestFile: []byte(`{"id": "hello"}`),
		"hooks/up.js":    []byte(strings.Repeat("a;", 600) + "\n"),
		"dist/app.js":    minified,
		"README.md":      []byte("hello\n"),
	}
	c := ConsentOf(m, files, ConsentSource{Kind: "dir", Location: "hello"}, "sha256:"+strings.Repeat("a", 64), nil, nil)
	if len(c.Texts) != 1 || c.Texts[0].Review != "a line of 1,200 characters" {
		t.Errorf("texts: %+v", c.Texts)
	}
	if len(c.Others) != 2 || c.Others[0].Path != "README.md" || c.Others[0].Review != "" ||
		c.Others[1].Review != "over 256 KiB, a line of 48,211 characters" {
		t.Errorf("others: %+v", c.Others)
	}
	var out bytes.Buffer
	DrawConsent(&out, c)
	drawn := out.String()
	for _, line := range []string{"── hooks/up.js (data hook, hard to review: a line of 1,200 characters) ",
		"\n  dist/app.js (448 KiB, hard to review: over 256 KiB, a line of 48,211 characters)\n", "\n  README.md (6 bytes)\n"} {
		if !strings.Contains(drawn, line) {
			t.Errorf("drawn without %q:\n%s", line, drawn)
		}
	}

	old := map[string][]byte{ext.ManifestFile: files[ext.ManifestFile], "hooks/up.js": []byte("a;\n"), "README.md": files["README.md"]}
	c.Diff = DiffOf(m, old, m, files, nil, nil)
	out.Reset()
	DrawConsent(&out, c)
	drawn = out.String()
	for _, line := range []string{"── hooks/up.js (data hook, changed, hard to review: a line of 1,200 characters) ",
		"\n  + dist/app.js (448 KiB, hard to review: over 256 KiB, a line of 48,211 characters)\n"} {
		if !strings.Contains(drawn, line) {
			t.Errorf("an update drawn without %q:\n%s", line, drawn)
		}
	}
}

// A networked service on a box whose resolver is on its loopback is warned of: its sandbox resolves no name.
func TestTheConsentWarnsOfALoopbackResolver(t *testing.T) {
	root := t.TempDir()
	p := box.Paths{Root: root}
	fsys := sys.OSFS{NoSync: true}
	m := &ext.Manifest{ID: "hello", Version: "1.0.0", Name: "Hello", Data: &ext.Data{Backup: "hooks/up", Restore: "hooks/down"}}
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc", "resolv.conf"), []byte("nameserver 127.0.0.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := HostWarnings(fsys, p, m); w != nil {
		t.Errorf("no network, yet: %q", w)
	}
	m.Services = map[string]ext.Service{"hello": {Run: []string{"/bin/hello"}, Network: true}}
	w := HostWarnings(fsys, p, m)
	if len(w) != 1 || !strings.HasPrefix(w[0], "this box resolves names through 127.0.0.1, on its loopback, which the sandbox closes") {
		t.Fatalf("%q", w)
	}
	c := ConsentOf(m, map[string][]byte{"hooks/up": []byte("#!/bin/sh\n")}, ConsentSource{Kind: "dir", Location: "hello"}, "", nil, nil)
	c.Warnings = w
	var out bytes.Buffer
	DrawConsent(&out, c)
	if !strings.Contains(out.String(), "\nWarning  this box resolves names through 127.0.0.1") {
		t.Errorf("drawn:\n%s", out.String())
	}
	if err := os.WriteFile(filepath.Join(root, "etc", "resolv.conf"), []byte("nameserver 127.0.0.53\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := HostWarnings(fsys, p, m); w != nil {
		t.Errorf("systemd-resolved's stub: %q", w)
	}
}

// The level comes after the tree, a line per reason; an update whose level changed draws both.
func TestTheConsentDrawsTheRiskLevel(t *testing.T) {
	files := map[string][]byte{ext.ManifestFile: []byte(`{"id": "hello"}`)}
	draw := func(old, m *ext.Manifest) string {
		c := ConsentOf(m, files, ConsentSource{Kind: "dir", Location: "hello"}, "sha256:"+strings.Repeat("a", 64), nil, nil)
		if old != nil {
			c.Diff = DiffOf(old, files, m, files, nil, nil)
		}
		var out bytes.Buffer
		DrawConsent(&out, c)
		_, rest, _ := strings.Cut(out.String(), "\nTree     ")
		_, rest, _ = strings.Cut(rest, "\n")
		risk, _, _ := strings.Cut(rest, "\nAs root  ")
		return risk
	}
	low := &ext.Manifest{ID: "hello", Version: "1.0.0", Name: "Hello"}
	networked := map[string]ext.Service{"hello": {Run: []string{"/bin/hello"}, Network: true}}
	elevated := &ext.Manifest{ID: "hello", Version: "1.1.0", Name: "Hello", Services: networked}
	root := &ext.Manifest{ID: "hello", Version: "2.0.0", Name: "Hello", Requires: []string{"docker"},
		Services: networked, Capabilities: &ext.Capabilities{Docker: &ext.DockerAccess{}}}
	for _, c := range []struct {
		name     string
		old, m   *ext.Manifest
		want     string
		rootGate bool
	}{
		{"low", nil, low, "Risk     low", false},
		{"elevated", nil, elevated, "Risk     elevated\n         the network for its service hello", false},
		{"root-equivalent", nil, root, "Risk     root-equivalent\n         Docker engine access: its hooks and services drive the root " +
			"Docker daemon, whose containers can mount the host\n         the network for its service hello (elevated)", true},
		{"an update that raises it", elevated, root, "Risk     elevated -> root-equivalent\n", true},
		{"an update that keeps it", root, root, "Risk     root-equivalent\n", true},
	} {
		if got := draw(c.old, c.m); got != c.want && (c.old == nil || !strings.HasPrefix(got, c.want)) {
			t.Errorf("%s: drawn\n%s\nwant\n%s", c.name, got, c.want)
		}
		if got := ConsentOf(c.m, files, ConsentSource{}, "", nil, nil).RootEquivalent(); got != c.rootGate {
			t.Errorf("%s: the gate %v", c.name, got)
		}
	}
}

// A new extension's consent names each contract it provides, with the contract's risk text, a low one included.
func TestTheConsentNamesWhatItProvides(t *testing.T) {
	m := &ext.Manifest{ID: "src", Version: "1.0.0", Name: "Source",
		Services: map[string]ext.Service{"s": {Run: []string{"/bin/s"}}},
		Provides: map[string]ext.Provide{"repo-host@1": {Service: "s"}, "trigger@1": {Service: "s"}, "memory@1": {Service: "s"}}}
	files := map[string][]byte{ext.ManifestFile: []byte(`{"id": "src"}`)}
	c := ConsentOf(m, files, ConsentSource{Kind: "dir", Location: "src"}, "sha256:"+strings.Repeat("a", 64), nil, ext.BinaryContracts())
	var out bytes.Buffer
	DrawConsent(&out, c)
	if want := "Provides memory@1: serves memory@1, the agents' long-term memory\n" +
		"         repo-host@1: holds code-host credentials\n" +
		"         trigger@1: can start agent runs\n"; !strings.Contains(out.String(), want) {
		t.Errorf("drawn\n%s\nwant\n%s", out.String(), want)
	}
}

// The consent names each core contract it consumes, with the contract's consume risk, a low one included.
func TestTheConsentNamesWhatItConsumes(t *testing.T) {
	m := &ext.Manifest{ID: "reads", Version: "1.0.0", Name: "Reads",
		Services: map[string]ext.Service{"s": {Run: []string{"/bin/s"}}},
		Consumes: map[string]ext.Consume{"run-state@1": {Service: "s"}}}
	files := map[string][]byte{ext.ManifestFile: []byte(`{"id": "reads"}`)}
	c := ConsentOf(m, files, ConsentSource{Kind: "dir", Location: "reads"}, "sha256:"+strings.Repeat("a", 64), nil, ext.BinaryContracts())
	var out bytes.Buffer
	DrawConsent(&out, c)
	if want := "Consumes run-state@1: reads the box's runs: their repositories, threads, phases and times\n"; !strings.Contains(out.String(), want) {
		t.Errorf("drawn\n%s\nwant\n%s", out.String(), want)
	}
	if c.Risk.Level != ext.RiskLow || c.Provides != nil {
		t.Errorf("risk %s, provides %q", c.Risk.Level, c.Provides)
	}
}

// Images are listed pinned by digest; a guarded credential is never generated over its data.
func TestTheConsentListsTheImagesAndAGuardedCredential(t *testing.T) {
	const ref = "docker.io/o/db:18@sha256:c29f30688a9ad961691bdf0ec1650717cc132a5814619d80f80463d6e4c42e47"
	m := &ext.Manifest{ID: "hello", Version: "1.0.0", Name: "Hello", Requires: []string{"docker"},
		Capabilities: &ext.Capabilities{Docker: &ext.DockerAccess{Images: map[string]string{"db": ref}}},
		Credentials:  map[string]ext.Credential{"hello_db": {Generate: "hex32", UnlessData: "/var/lib/hello/db"}, "hello_key": {Generate: "hex32"}}}
	files := map[string][]byte{ext.ManifestFile: []byte(`{"id": "hello"}`)}
	c := ConsentOf(m, files, ConsentSource{Kind: "dir", Location: "hello"}, "sha256:"+strings.Repeat("a", 64), nil, nil)
	var out bytes.Buffer
	DrawConsent(&out, c)
	for _, line := range []string{"credentials: hello_db (generated, never over the data in /var/lib/hello/db), hello_key (generated)\n",
		"images (Docker, pinned by their digests, removed by purge): db " + ref + "\n"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("drawn without %q:\n%s", line, out.String())
		}
	}
	if c := ConsentOf(&ext.Manifest{ID: "hello"}, files, ConsentSource{}, "", nil, nil); c.AsRoot.Images != nil {
		t.Errorf("images without any: %q", c.AsRoot.Images)
	}
}
