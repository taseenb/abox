package ext

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// shippedDigest: TreeDigest of dir as the release ships it: the author's tooling (AuthorTooling) left out, as the
// release tree's .gitattributes leaves it out, so a test or a fake beside a first-party extension never moves it. A box
// digests the tree it unpacked (TreeDigest, every file), which is this one.
func shippedDigest(dir string) (string, error) {
	entries, err := osReader().ReadTree(dir, digestLimits)
	if err != nil {
		return "", err
	}
	files := map[string][]byte{}
	for _, e := range entries {
		if e.Mode.IsRegular() && e.Link == "" && !AuthorTooling(e.Name) {
			files[e.Name] = e.Data
		} else if !e.Mode.IsDir() && !AuthorTooling(e.Name) {
			return "", fmt.Errorf("%s: %s is not a regular file", dir, e.Name)
		}
	}
	return DigestFiles(files), nil
}

// The replays mask every digest; this pins each first-party extension's digest as shipped, so a change is one
// reviewed line. ABOX_GOLDEN_UPDATE=1 records them again.
func TestFirstPartyDigests(t *testing.T) {
	const root, golden = "../../../extensions", "../../testdata/ext-digests.json"
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(root, e.Name(), "extension.json")); !e.IsDir() || err != nil {
			continue
		}
		if got[e.Name()], err = shippedDigest(filepath.Join(root, e.Name())); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) == 0 {
		t.Fatal("no first-party extension found")
	}
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		data, _ := json.MarshalIndent(got, "", "  ")
		if err := os.WriteFile(golden, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 records it)", err)
	}
	want := map[string]string{}
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the first-party digests moved (ABOX_GOLDEN_UPDATE=1 records them):\n got %v\nwant %v", got, want)
	}
}

// An edited comment moves the digest, and the replays' normalisation (golden_standing) hides it.
func TestACommentEditLeavesTheReplaysText(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "github")
	if err := os.CopyFS(dir, os.DirFS("../../../extensions/github")); err != nil {
		t.Fatal(err)
	}
	record := func() string {
		t.Helper()
		d, err := TreeDigest(osReader(), dir)
		if err != nil {
			t.Fatal(err)
		}
		return "    \"github\": {\n      \"digest\": \"" + d + "\",\n      \"from_digest\": \"" + d + "\"\n    }\n"
	}
	standing := func(text string) string {
		t.Helper()
		cmd := exec.Command("bash", "-c", `REPO=../../..; source "$REPO/scripts/golden/lib.sh"; golden_standing`)
		cmd.Stdin = strings.NewReader(text)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	before := record()
	file := filepath.Join(dir, "lib", "text.ts")
	data, err := os.ReadFile(file)
	if err != nil || !strings.HasPrefix(string(data), "// ") {
		t.Fatalf("lib/text.ts opens with no comment: %v", err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(data), "// ", "// edited: ", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	after := record()
	if before == after {
		t.Fatal("the comment edit kept the digest")
	}
	if got, want := standing(after), standing(before); got != want || !strings.Contains(got, `"<DIGEST>"`) {
		t.Fatalf("the normalised text moved or kept the digest:\n%s\nwant\n%s", got, want)
	}
}

// The first-party extensions hold their payload in the manifest (files[].content, config.content) and their programs
// in the entry: no files/ folder and no op shims (ops/) under extensions/.
func TestFirstPartyHaveNoFilesOrOpsFolder(t *testing.T) {
	const root = "../../../extensions"
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		for _, sub := range []string{"files", "ops"} {
			if _, err := os.Stat(filepath.Join(root, e.Name(), sub)); err == nil {
				t.Errorf("extensions/%s/%s/ exists", e.Name(), sub)
			}
		}
	}
}

// A test, a fake or a tsconfig.json beside a first-party extension never moves its recorded (shipped) digest.
func TestTheToolingBesideAFirstPartyExtensionKeepsItsDigest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "github")
	if err := os.CopyFS(dir, os.DirFS("../../../extensions/github")); err != nil {
		t.Fatal(err)
	}
	before, err := shippedDigest(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"test/serve.test.ts", "tsconfig.json", "contracts/repo-host@1/fake.ts"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), []byte("tooling\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if after, err := shippedDigest(dir); err != nil || after != before {
		t.Fatalf("the tooling moved the shipped digest: %s -> %s (%v)", before, after, err)
	}
}
