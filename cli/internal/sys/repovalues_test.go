package sys

import (
	"io"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/secret"
)

func TestParseDotenvReadsWhatDotenvToolsWrite(t *testing.T) {
	file := "\xef\xbb\xbf# the app\n" +
		"STRIPE_SECRET_KEY=sk_test_abc\n" +
		"export PLAIN_ONE = two words # a comment\n" +
		"QUOTED=\"a \\\"b\\\" c\"\n" +
		"SINGLE='lit\\eral # not a comment'\n" +
		"EMPTY=\n" +
		"MULTI=\"one\n" +
		"two\"\n" +
		"AFTER=ok\n" +
		"ESCAPED=\"x\\ny\"\n" +
		"DB=postgres://app:pw@db.example.com/app\n" +
		"GITHUB=gh" + "p_aBcDeFgHiJkLmNoPqRsTuVwXyZ012345\n" +
		"no equals sign\n" +
		"TRAIL=\"x\" y\n" +
		"OPEN='never closed\n" +
		"SWALLOWED=by the open quote\n"
	got := ParseDotenv([]byte(file))
	want := []struct {
		name, value, problem string
		looks                bool
	}{
		{"STRIPE_SECRET_KEY", "sk_test_abc", "", false},
		{"PLAIN_ONE", "two words", "", false},
		{"QUOTED", `a "b" c`, "", false},
		{"SINGLE", `lit\eral # not a comment`, "", false},
		{"EMPTY", "", "", false},
		{"MULTI", "", "its value spans several lines (a repository value is one line)", false},
		{"AFTER", "ok", "", false},
		{"ESCAPED", "", "its value spans several lines (a repository value is one line)", false},
		{"DB", "postgres://app:pw@db.example.com/app", "", true},
		{"GITHUB", "gh" + "p_aBcDeFgHiJkLmNoPqRsTuVwXyZ012345", "", true},
		{"", "", "not a NAME=value line", false},
		{"TRAIL", "", "text follows its closing quote", false},
		{"OPEN", "", "its quote is not closed", false},
	}
	if len(got) != len(want) {
		t.Fatalf("%d entries: %+v", len(got), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Name != w.name || PlainText(g.Value) != w.value || g.Problem != w.problem || g.LooksSecret != w.looks {
			t.Errorf("entry %d: %q %q %q %v, want %+v", i, g.Name, PlainText(g.Value), g.Problem, g.LooksSecret, w)
		}
	}
	if got[1].Line != 3 || got[6].Line != 9 {
		t.Errorf("lines %d %d", got[1].Line, got[6].Line)
	}
}

func TestValueLinesAreReadBackBySecretSource(t *testing.T) {
	lines := ValueLines([]string{"A", "B"}, []secret.Secret{secret.FromString("one"), secret.FromString("two=2")})
	src, err := LoadSecretSource(nil, lines.Reader(), "-")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := src.Lookup("A")
	b, _ := src.Lookup("B")
	if PlainText(a) != "one" || PlainText(b) != "two=2" {
		t.Errorf("%q %q", PlainText(a), PlainText(b))
	}
	raw, _ := io.ReadAll(lines.Reader())
	if !strings.HasSuffix(string(raw), "\n") {
		t.Errorf("%q", raw)
	}
}

func TestAPasswordInAURLLooksSecretWithOrWithoutAUser(t *testing.T) {
	for v, want := range map[string]bool{
		"redis://:pw0123@cache:6379": true, "postgres://app:pw0123@db/x": true, "https://example.com/a": false, "plain": false,
	} {
		if got := looksSecret([]byte(v)); got != want {
			t.Errorf("%q: %v", v, got)
		}
		if e := ParseDotenv([]byte("X=" + v + "\n")); len(e) != 1 || e[0].LooksSecret != want {
			t.Errorf("dotenv %q: %+v", v, e)
		}
	}
}
