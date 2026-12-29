package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const repoKey = "-----BEGIN PGP PUBLIC KEY BLOCK-----\nthe test key\n-----END PGP PUBLIC KEY BLOCK-----\n"

// repoWorld: ext-test with an apt repository and a conflict, on a Debian 12 box; fetched counts the key's downloads.
func repoWorld(t *testing.T, sha string) (*extWorld, *[]string) {
	t.Helper()
	w := newExtWorld(t)
	if sha == "" {
		sum := sha256.Sum256([]byte(repoKey))
		sha = hex.EncodeToString(sum[:])
	}
	file := filepath.Join(w.catalog, "ext-test", "extension.json")
	data := strings.Replace(w.read(file), `"packages": { "apt": ["ext-test-pkg"] },`, `"packages": {
    "apt": ["ext-test-pkg"],
    "apt_repository": { "url": "https://repo.example/linux/{{os.id}}", "key": "https://repo.example/linux/{{os.id}}/gpg",
      "key_sha256": "`+sha+`", "suite": "{{os.codename}}", "components": ["stable"], "distros": ["debian", "ubuntu"] },
    "conflicts": [{ "package": "ext-test-old", "why": "the old one cannot run beside it" }]
  },`, 1)
	if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	w.env["ABOX_OS_RELEASE"] = filepath.Join(w.root, "os-release")
	writeTestFile(t, w.env["ABOX_OS_RELEASE"], "ID=debian\nVERSION_ID=\"12\"\nVERSION_CODENAME=bookworm\n", 0o644)
	var fetched []string
	w.e.Arch = "arm64"
	w.e.Fetch = func(url, dest string) error {
		fetched = append(fetched, url)
		return os.WriteFile(dest, []byte(repoKey), 0o600)
	}
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	if w.e.Cat["ext-test"].Packages.Repository == nil {
		t.Fatal("the test manifest has no repository")
	}
	return w, &fetched
}

func (w *extWorld) repoFiles() (string, string) {
	return filepath.Join(w.p.AptKeyrings, "ext-test.asc"), filepath.Join(w.p.AptSources, "ext-test.list")
}

// A missing package: the key (sha256-checked) and source line are written and recorded once before apt; the removal
// takes them after the packages.
func TestAnAptRepositoryIsWrittenForAMissingPackageAndRemovedWithIt(t *testing.T) {
	w, fetched := repoWorld(t, "")
	w.mustApply(w.desired(extTestConfig))
	keyring, list := w.repoFiles()
	if got := w.read(keyring); got != repoKey {
		t.Errorf("keyring %q", got)
	}
	if got, want := w.read(list), "deb [arch=arm64 signed-by="+keyring+"] https://repo.example/linux/debian bookworm stable\n"; got != want {
		t.Errorf("source %q, want %q", got, want)
	}
	if info, err := os.Stat(keyring); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("keyring mode: %v %v", info, err)
	}
	if got := w.state()["ext-test"].All().AptSources; !slices.Equal(got, []string{keyring, list}) {
		t.Errorf("recorded %q", got)
	}
	if !slices.Equal(*fetched, []string{"https://repo.example/linux/debian/gpg"}) || len(w.pkgs.ensured) != 1 {
		t.Errorf("fetched %q, ensured %q", *fetched, w.pkgs.ensured)
	}
	w.mustApply(w.desired(extTestConfig))
	if len(*fetched) != 1 {
		t.Errorf("fetched again: %q", *fetched)
	}
	if err := w.e.Remove("ext-test", false); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	calls := w.run.Calls()
	if !slices.Contains(calls, "apt-get remove -y ext-test-pkg") {
		t.Errorf("the package stayed: %q", calls)
	}
	for _, f := range []string{keyring, list} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("still there: %s (%v)", f, err)
		}
	}
}

// Files already present are the box's: adopted, never recorded or removed.
func TestAnAptRepositoryAlreadyThereIsAdoptedAndKept(t *testing.T) {
	w, fetched := repoWorld(t, "")
	keyring, list := w.repoFiles()
	writeTestFile(t, keyring, repoKey, 0o644)
	writeTestFile(t, list, "deb https://repo.example/linux/debian bookworm stable\n", 0o644)
	w.mustApply(w.desired(extTestConfig))
	if w.read(keyring) != repoKey || len(*fetched) != 0 || len(w.state()["ext-test"].All().AptSources) != 0 {
		t.Errorf("fetched %q, recorded %q", *fetched, w.state()["ext-test"].All().AptSources)
	}
	if err := w.e.Remove("ext-test", false); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{keyring, list} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("an adopted file went: %s", f)
		}
	}

	w, fetched = repoWorld(t, "")
	w.pkgs.have["ext-test-pkg"] = true
	w.mustApply(w.desired(extTestConfig))
	keyring, list = w.repoFiles()
	if _, err := os.Stat(list); !os.IsNotExist(err) || len(*fetched) != 0 {
		t.Errorf("a repository for packages already installed: %v %q", err, *fetched)
	}
}

// A key already on the box that is not the pinned one refuses the add, naming the file; nothing is written.
func TestAnAdoptedKeyThatIsNotThePinnedOneRefuses(t *testing.T) {
	w, fetched := repoWorld(t, "")
	keyring, list := w.repoFiles()
	writeTestFile(t, keyring, "the box's key\n", 0o644)
	err := w.e.Apply(w.desired(extTestConfig))
	if err == nil || !strings.Contains(err.Error(), keyring+" is already on the box") || !strings.Contains(err.Error(), "Remove the key or fix the pin") {
		t.Fatalf("apply: %v", err)
	}
	if w.read(keyring) != "the box's key\n" || len(*fetched) != 0 || len(w.pkgs.ensured) != 0 || len(w.state()["ext-test"].All().AptSources) != 0 {
		t.Errorf("fetched %q, ensured %q, recorded %q", *fetched, w.pkgs.ensured, w.state()["ext-test"].All().AptSources)
	}
	if _, err := os.Stat(list); !os.IsNotExist(err) {
		t.Errorf("the source was written: %v", err)
	}
	if _, err := os.Stat(w.p.AptSources); !os.IsNotExist(err) {
		t.Errorf("the sources directory was made: %v", err)
	}
}

// A key served as a binary keyring (.gpg) is written as one: apt reads an .asc keyring as armored.
func TestABinaryKeyIsWrittenAsABinaryKeyring(t *testing.T) {
	w, _ := repoWorld(t, "")
	file := filepath.Join(w.catalog, "ext-test", "extension.json")
	if err := os.WriteFile(file, []byte(strings.Replace(w.read(file), `/gpg"`, `/key.gpg"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	w.mustApply(w.desired(extTestConfig))
	keyring := filepath.Join(w.p.AptKeyrings, "ext-test.gpg")
	if w.read(keyring) != repoKey || !strings.Contains(w.read(filepath.Join(w.p.AptSources, "ext-test.list")), "signed-by="+keyring+"]") {
		t.Errorf("keyring %s, source %q", keyring, w.read(filepath.Join(w.p.AptSources, "ext-test.list")))
	}
}

// A key that is not the pinned one stops the install before apt; so does a box outside the repository's distros.
func TestAnAptRepositoryRefusesAnotherKeyOrDistro(t *testing.T) {
	w, _ := repoWorld(t, strings.Repeat("0", 64))
	err := w.e.Apply(w.desired(extTestConfig))
	keyring, list := w.repoFiles()
	if err == nil || !strings.Contains(err.Error(), "not the pinned "+strings.Repeat("0", 64)) || len(w.pkgs.ensured) != 0 {
		t.Fatalf("apply: %v, ensured %q", err, w.pkgs.ensured)
	}
	for _, f := range []string{keyring, keyring + ".part", list} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("left: %s", f)
		}
	}

	w, _ = repoWorld(t, "")
	writeTestFile(t, w.env["ABOX_OS_RELEASE"], "ID=fedora\nVERSION_ID=\"41\"\n", 0o644)
	err = w.e.Apply(w.desired(extTestConfig))
	if err == nil || !strings.Contains(err.Error(), "has packages for debian and ubuntu, not for this box's \"fedora\"") || len(w.pkgs.ensured) != 0 {
		t.Fatalf("apply: %v, ensured %q", err, w.pkgs.ensured)
	}
}

// A conflicting package on the box stops the install before anything of apt, with the manifest's reason.
func TestAConflictingPackageStopsTheInstall(t *testing.T) {
	w, fetched := repoWorld(t, "")
	w.pkgs.have["ext-test-old"] = true
	err := w.e.Apply(w.desired(extTestConfig))
	if err == nil || reason(err) != "extension ext-test: ext-test-old is on this box: the old one cannot run beside it" ||
		len(w.pkgs.ensured) != 0 || len(*fetched) != 0 {
		t.Fatalf("apply: %v, ensured %q, fetched %q", err, w.pkgs.ensured, *fetched)
	}
}
