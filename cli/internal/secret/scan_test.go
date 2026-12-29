package secret

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// vector is one case of cli/testdata/secret-vectors.json, shared with runner/test/secret-vectors.test.ts.
type vector struct {
	What   string   `json:"what"`
	Rule   string   `json:"rule"`
	Parts  []string `json:"parts"`
	Secret bool     `json:"secret"`
	Line   int      `json:"line"`
}

func vectorFile(t *testing.T) (vectors, ruleVectors []vector) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "secret-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Vectors     []vector `json:"vectors"`
		RuleVectors []vector `json:"rule_vectors"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Vectors) < 20 || len(file.RuleVectors) < 400 {
		t.Fatalf("only %d vectors and %d rule vectors", len(file.Vectors), len(file.RuleVectors))
	}
	return file.Vectors, file.RuleVectors
}

func TestTheScanAnswersTheSharedVectors(t *testing.T) {
	vectors, _ := vectorFile(t)
	for _, v := range vectors {
		text := strings.Join(v.Parts, "")
		if got := HasSecret(text); got != v.Secret {
			t.Errorf("%s: HasSecret = %v, want %v", v.What, got, v.Secret)
		}
		if v.Line > 0 && SecretLine(text) != v.Line {
			t.Errorf("%s: line %d, want %d", v.What, SecretLine(text), v.Line)
		}
		if !v.Secret && SecretLine(text) != 0 {
			t.Errorf("%s: a line for no secret", v.What)
		}
	}
}

func (s *ruleSet) finds(id, text string) (bool, error) {
	for _, r := range s.rules {
		if r.ID == id {
			return s.first(r, text, s.occurrences(text), -1) >= 0, nil
		}
	}
	return false, fmt.Errorf("no rule %s", id)
}

func TestEachRuleAnswersItsExamples(t *testing.T) {
	_, ruleVectors := vectorFile(t)
	s := rules()
	covered := map[string]bool{}
	for _, v := range ruleVectors {
		got, err := s.finds(v.Rule, strings.Join(v.Parts, ""))
		if err != nil {
			t.Fatal(err)
		}
		if got != v.Secret {
			t.Errorf("%s: finds = %v, want %v (%q)", v.Rule, got, v.Secret, strings.Join(v.Parts, ""))
		}
		if v.Secret {
			covered[v.Rule] = true
		}
	}
	for _, r := range s.rules {
		if !r.Shape && !covered[r.ID] {
			t.Errorf("%s has no example", r.ID)
		}
	}
	if len(s.rules) < 300 {
		t.Errorf("only %d rules", len(s.rules))
	}
}

func TestFindSecretIsTheFirst(t *testing.T) {
	text := "ok\nAKIA" + "Q3EGVJ5ROCUR4WNO\nthen s" + "k-abcdefghij0123456789\n"
	if i, ok := FindSecret(text); !ok || i != 3 {
		t.Errorf("%d %v", i, ok)
	}
	if SecretLine("s"+"k-abcdefghij0123456789") != 1 {
		t.Error("a key on the first line")
	}
	if SecretLine("ok\nAKIA"+"IOSFODNN7EXAMPLE\nthen s"+"k-abcdefghij0123456789\n") != 3 {
		t.Error("AWS's documented example is not a credential: the next line's key is the first")
	}
}

func TestTheRunnerHasTheSameRules(t *testing.T) {
	for _, pair := range [][2]string{{"rules.json", "secret-rules.json"}, {"rules.LICENSE", "secret-rules.LICENSE"},
		{"rules.NOTICE", "secret-rules.NOTICE"}} {
		ours, err := os.ReadFile(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		theirs, err := os.ReadFile(filepath.Join("..", "..", "..", "runner", "src", pair[1]))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(ours, theirs) || len(ours) == 0 {
			t.Errorf("runner/src/%s is not cli/internal/secret/%s: run scripts/secret-rules.sh", pair[1], pair[0])
		}
	}
	if !bytes.Contains(mustRead(t, "rules.NOTICE"), []byte("NoseyParker")) {
		t.Error("the notice does not name Nosey Parker")
	}
}

func TestTheRulesFilesHoldNoSecret(t *testing.T) {
	for _, p := range []string{"rules.json", filepath.Join("..", "..", "testdata", "secret-vectors.json")} {
		if line := SecretLine(string(mustRead(t, p))); line > 0 {
			t.Errorf("%s holds a secret on line %d", p, line)
		}
	}
}

func secretLines(text string) []int {
	var out []int
	for from := 0; from < len(text); {
		i, ok := FindSecret(text[from:])
		if !ok {
			break
		}
		at := from + i
		out = append(out, strings.Count(text[:at], "\n")+1)
		next := strings.IndexByte(text[at:], '\n')
		if next < 0 {
			break
		}
		from = at + next + 1
	}
	return out
}

// First-party skills are not scanned at each apply, so this gate scans them with the same rules.
func TestFirstPartySkillsHoldNoSecret(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	dirs, _ := filepath.Glob(filepath.Join(root, "extensions", "*", "skills"))
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, line := range secretLines(string(b)) {
				t.Errorf("%s:%d looks like a credential", p, line)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
