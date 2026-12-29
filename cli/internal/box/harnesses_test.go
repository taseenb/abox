package box

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
)

// box names no harness: the harnesses are the release tree's agent-harness@1 providers, the default install.json's.
func TestTheHarnessSetIsTheReleaseTreesManifests(t *testing.T) {
	tree := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(tree, "extensions", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("stubharness/extension.json", `{"id":"stubharness","provides":{"agent-harness@1":{"service":"agent","skills_link":".stubharness/skills","subscription":{"provider":"stubco"}}}}`)
	write("github/extension.json", `{"id":"github","provides":{"trigger@1":{"service":"github"}}}`)
	write("misnamed/extension.json", `{"id":"other","provides":{"agent-harness@1":{"service":"x"}}}`)
	write("install.json", `{"harness":{"choices":["stubharness"],"default":"stubharness"}}`)
	s := rawHarnessesIn(filepath.Join(tree, "extensions"))
	if !slices.Equal(s.IDs, []string{"stubharness"}) || s.Default != "stubharness" {
		t.Fatalf("the tree's harnesses: %+v", s)
	}
	// box's own loader: this tree's minimal manifests are not valid extensions
	harnessLoader.Lock()
	savedLoad := harnessLoader.load
	harnessLoader.load = rawHarnessesIn
	harnessLoader.Unlock()
	t.Cleanup(func() { SetHarnessLoader(savedLoad) })
	t.Setenv("ABOX_TREE", tree) // the test build's override; a release build reads none, so the tests' own place too
	saved := extraReleaseDirs
	extraReleaseDirs = []string{filepath.Join(tree, "extensions")}
	t.Cleanup(func() { extraReleaseDirs = saved })
	if !IsHarness("stubharness") || IsHarness("github") || DefaultHarness() != "stubharness" {
		t.Errorf("with the tree: %v, default %q", HarnessIDs(), DefaultHarness())
	}
	doc, _ := ParseDoc([]byte(`{"extensions":{"stubharness":{"models":{"default":"x/y"}}}}`))
	c := ConfigFrom(doc)
	if c.Harness != "stubharness" || c.Models.Default != "x/y" {
		t.Errorf("the configuration's harness: %q", c.Harness)
	}
	// the subscription and the skills link are its manifest's; with no key, its subscription runs on its sign-in
	if !c.SignIn("stubco") || c.SignIn("anthropic") || Harnesses().SkillsLinkOf("stubharness") != ".stubharness/skills" {
		t.Errorf("the stub's sign-in or link: %v %v %q", c.SignIn("stubco"), c.SignIn("anthropic"), Harnesses().SkillsLinkOf("stubharness"))
	}
	// a harness on its sign-in runs without a key, so no "no key" warning (no owners asked)
	none := func(string) bool { return false }
	if w := ModelWarning([]byte(`{"extensions":{"stubharness":{"models":{"default":"stubco/m"}}}}`), none); w != "" {
		t.Errorf("the sign-in warned: %q", w)
	}
	// another provider's model still needs its key
	if w := ModelWarning([]byte(`{"extensions":{"stubharness":{"models":{"default":"otherco/m"}}}}`), none); w == "" {
		t.Error("another provider, no key: no warning")
	}
}

// rawHarnessesIn: box's tests' loader (they cannot import ext): the manifests' agent-harness@1 providers, as decoded.
func rawHarnessesIn(dir string) (s HarnessSet) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name(), "extension.json"))
		if err != nil {
			continue
		}
		var m struct {
			ID       string `json:"id"`
			Provides map[string]struct {
				SkillsLink   string   `json:"skills_link"`
				EnvPrefixes  []string `json:"env_prefixes"`
				Subscription *struct {
					Provider string `json:"provider"`
				} `json:"subscription"`
			} `json:"provides"`
		}
		if json.Unmarshal(data, &m) != nil || m.ID != e.Name() {
			continue
		}
		h, ok := m.Provides[harnessContract]
		if !ok {
			continue
		}
		s.IDs = append(s.IDs, m.ID)
		if h.SkillsLink != "" {
			s.SkillsLink = with(s.SkillsLink, m.ID, h.SkillsLink)
		}
		if h.Subscription != nil {
			s.Subscription = with(s.Subscription, m.ID, h.Subscription.Provider)
		}
		if len(h.EnvPrefixes) > 0 {
			s.EnvPrefixes = with(s.EnvPrefixes, m.ID, h.EnvPrefixes)
		}
	}
	sort.Strings(s.IDs)
	var in struct {
		Harness struct {
			Default string `json:"default"`
		} `json:"harness"`
	}
	if data, err := os.ReadFile(filepath.Join(dir, "install.json")); err == nil && json.Unmarshal(data, &in) == nil &&
		slices.Contains(s.IDs, in.Harness.Default) {
		s.Default = in.Harness.Default
	}
	return s
}

func with[V any](m map[string]V, k string, v V) map[string]V {
	if m == nil {
		m = map[string]V{}
	}
	m[k] = v
	return m
}

func init() {
	SetHarnessLoader(rawHarnessesIn)
	extraReleaseDirs = []string{filepath.Join("..", "..", "..", "extensions")}
}
