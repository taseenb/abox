package ext

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The digest covers dot-files and dot-folders' files too: one planted in an installed extension's folder changes it.
func TestTreeDigestCoversDotPaths(t *testing.T) {
	dir := t.TempDir()
	for rel, data := range map[string]string{"a": "1", ".hidden": "2", ".d/x": "3"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	want := "sha256:" + sum(".d/x\x00"+sum("3")+"\n"+".hidden\x00"+sum("2")+"\n"+"a\x00"+sum("1")+"\n")
	got, err := TreeDigest(osReader(), dir)
	if err != nil || got != want {
		t.Fatalf("%q %v, want %q", got, err, want)
	}
	if want != DigestFiles(map[string][]byte{"a": []byte("1"), ".hidden": []byte("2"), ".d/x": []byte("3")}) {
		t.Fatal("TreeDigest is not DigestFiles of the same files")
	}
}

func TestAServicesSandboxNeverBindsADump(t *testing.T) {
	m, s := helloSandbox(t, "")
	without := strings.Join(s.lines(m, "abox-hello.service", false, false, false), "\n")
	s.Dump = "/var/backups/abox/hello/final-20261119T000000Z"
	if got := strings.Join(s.lines(m, "abox-hello.service", false, false, false), "\n"); got != without || strings.Contains(got, SandboxDump) || strings.Contains(got, s.Dump) {
		t.Fatalf("a service's sandbox with a dump:\n%s", got)
	}
	if hook := strings.Join(SandboxProfile(m, s), "\n"); !strings.Contains(hook, s.Dump+":"+SandboxDump) {
		t.Fatalf("the hook's profile lacks the dump:\n%s", hook)
	}
}

// A credential whose manifest is unknown is kept by a remove and by an update's drop.
func TestACredentialWithNoManifestToSaySoIsKept(t *testing.T) {
	if !KeepsWithData(nil, "hello_key") {
		t.Fatal("KeepsWithData(nil) is false")
	}
	inst := Installed{V: RecordVersion, Origin: OriginOutside, Version: "1.0.0", Journal: journalOf(nil, Resources{Credentials: []string{"hello_key"}})}
	for _, l := range RemoveLines(inst, nil, nil, false) {
		if strings.Contains(l, "credential hello_key") {
			t.Fatalf("a remove with no manifest: %q", l)
		}
	}
	if purged := RemoveLines(inst, nil, nil, true); !slices.Contains(purged, "- credential hello_key") {
		t.Fatalf("a purge: %v", purged)
	}
	m := &Manifest{ID: "hello", Version: "2.0.0"}
	lines := DropLines(inst, m, nil)
	if !slices.Contains(lines, "= kept: credential hello_key, no longer declared. It stays with the data") {
		t.Fatalf("an update's drop with no recorded manifest: %v", lines)
	}
}

func TestKeptPackagesAreTheStayingExtensionsRecordedAndManifestPackages(t *testing.T) {
	state := State{
		"engine": {Journal: journalOf(nil, Resources{Packages: []Package{{Name: "declared", Provenance: "created"}}},
			Resources{Packages: []Package{{Name: "recorded", Provenance: "created"}}})},
		"gone": {Journal: journalOf(nil, Resources{Packages: []Package{{Name: "gone-only", Provenance: "created"}}})},
	}
	cat := Catalog{"engine": {ID: "engine", Packages: &Packages{Apt: []string{"asked"}}}, "new": {ID: "new", Packages: &Packages{Apt: []string{"new-asked"}}}}
	keep := KeptPackages(cat, state, []string{"engine", "new"})
	for _, p := range []string{"declared", "recorded", "asked", "new-asked"} {
		if !keep[p] {
			t.Errorf("%s is not kept: %v", p, keep)
		}
	}
	if keep["gone-only"] {
		t.Errorf("the removed extension's own package is kept: %v", keep)
	}
}
