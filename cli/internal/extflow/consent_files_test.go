package extflow

import (
	"bytes"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// Every file not shown in full is named: a hook's code is named before it runs as root.
func TestAnAddsConsentNamesTheFilesItDoesNotShow(t *testing.T) {
	m := &ext.Manifest{ID: "hello", Version: "1.0.0", Name: "Hello", Data: &ext.Data{Backup: "hooks/up"},
		Skills: []string{"hello"}}
	elf := append([]byte("\x7fELF\x02\x01\x01"), make([]byte, 2041)...)
	files := map[string][]byte{
		ext.ManifestFile:        []byte(`{"id": "hello"}`),
		"hooks/up":              []byte("#!/bin/sh\nexec \"$ABOX_EXT_DIR/lib/setup\"\n"),
		"lib/setup":             elf,
		"skills/hello/SKILL.md": []byte("# Hello\n"),
		"README.md":             bytes.Repeat([]byte("hello\n"), 300),
	}
	c := ConsentOf(m, files, ConsentSource{Kind: "dir", Location: "hello"}, "sha256:"+strings.Repeat("a", 64), nil, nil)
	want := []ConsentFile{{Path: "README.md", Bytes: 1800, Text: true}, {Path: "lib/setup", Bytes: 2048}, {Path: "skills/hello/SKILL.md", Bytes: 8, Text: true}}
	if len(c.Others) != len(want) {
		t.Fatalf("others: %+v", c.Others)
	}
	for i := range want {
		if c.Others[i] != want[i] {
			t.Errorf("others[%d] = %+v, want %+v", i, c.Others[i], want[i])
		}
	}
	var out bytes.Buffer
	DrawConsent(&out, c)
	drawn := out.String()
	for _, line := range []string{"── the other files ", "\n  README.md (2 KiB)\n", "\n  lib/setup (2 KiB, not text)\n", "\n  skills/hello/SKILL.md (8 bytes)\n"} {
		if !strings.Contains(drawn, line) {
			t.Errorf("drawn without %q:\n%s", line, drawn)
		}
	}
	if strings.Index(drawn, "── the other files") < strings.Index(drawn, "── hooks/up (hook)") {
		t.Errorf("the other files come after the texts:\n%s", drawn)
	}
	c.Diff = &ConsentDiff{Files: []FileChange{{Path: "lib/setup", Change: "changed", OldBytes: 10, NewBytes: 2048}}}
	out.Reset()
	DrawConsent(&out, c)
	if drawn := out.String(); strings.Contains(drawn, "README.md") || !strings.Contains(drawn, "  ~ lib/setup (10 bytes -> 2 KiB)") {
		t.Errorf("an update's consent:\n%s", drawn)
	}
}

// Every key with an effect of root's is on the consent: the agents' subordinate ids, and an npm tarball apart from the
// apt packages.
func TestTheConsentNamesTheSubidsAndTheNpmTarballs(t *testing.T) {
	m := &ext.Manifest{ID: "hello", Version: "1.0.0", Name: "Hello", Agents: &ext.Agents{Subids: true},
		Packages: &ext.Packages{Npm: []ext.NpmPackage{{Name: "left", Version: "1.2.3", To: "/opt/abox/tools/hello"}}}}
	var out bytes.Buffer
	DrawConsent(&out, ConsentOf(m, nil, ConsentSource{}, "", nil, nil))
	drawn := out.String()
	if !strings.Contains(drawn, "/etc/subuid and /etc/subgid (65536 ids for the agents") || !strings.Contains(drawn, "files: left@1.2.3 (npm, pinned by its integrity) in /opt/abox/tools/hello") ||
		strings.Contains(drawn, "(apt)") {
		t.Errorf("drawn:\n%s", drawn)
	}
}

// An update shows what changed in a text file that a person can review; any other file is named with its sizes.
func TestAnUpdateShowsTheChangedLinesOfATextFile(t *testing.T) {
	m := &ext.Manifest{ID: "hello", Version: "1.0.0", Name: "Hello"}
	tree := func(line, binary string, long int) map[string][]byte {
		return map[string][]byte{"main.ts": []byte("start();\n" + line + "\n"), "tool": []byte("\x00" + binary), "long.txt": []byte(strings.Repeat("\n", long))}
	}
	c := ConsentOf(m, nil, ConsentSource{}, "", nil, nil)
	c.Diff = DiffOf(m, tree("one();", "a", 2100), m, tree("two();", "bc", 2200), nil, nil)
	var out bytes.Buffer
	DrawConsent(&out, c)
	drawn := out.String()
	for _, want := range []string{"── main.ts (file, changed) ", "\n-one();\n+two();\n", "  ~ tool (2 bytes -> 3 bytes)", "  ~ long.txt (3 KiB -> 3 KiB, hard to review: too many lines to compare)"} {
		if !strings.Contains(drawn, want) {
			t.Errorf("drawn without %q:\n%s", want, drawn)
		}
	}
}
