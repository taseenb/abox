package ops

import (
	"encoding/json"
	"strings"
	"testing"
)

// A secret field decodes as a JSON string (escapes, \u surrogate pairs); a non-string is refused without its content.
func TestASecretFieldDecodesAsAJSONString(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		`"plain"`:                              "plain",
		`"a\"b\\c\/d"`:                         `a"b\c/d`,
		`"\b\f\n\r\t"`:                         "\b\f\n\r\t",
		`"\u0041\u00e9\u4e2d"`:                 "Aé中",
		`"\ud83d\ude00"`:                       "😀",
		`"\ud83dx"`:                            "\ufffdx", // a lone high surrogate
		`"\ude00"`:                             "\ufffd",  // a lone low surrogate
		`"\ud83d\u0041"`:                       "\ufffdA", // a high surrogate and no low one
		`"é"`:                                  "é",
		`""`:                                   "",
		`"sk-` + strings.Repeat("x", 40) + `"`: "sk-" + strings.Repeat("x", 40),
	} {
		var s Secret
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		var ref string
		if err := json.Unmarshal([]byte(raw), &ref); err != nil || ref != want {
			t.Errorf("%s: the reference reads %q (%v), the test wants %q", raw, ref, err, want)
		}
		if !s.Given() || string(s.Reveal()) != want {
			t.Errorf("%s: %q, want %q", raw, s.Reveal(), want)
		}
	}
	for _, raw := range []string{`1`, `true`, `{}`, `[]`, `"\x"`, `"\u12"`, `"\u12g4"`, "\"a\x01b\"", "\"a\nb\""} {
		var s Secret
		err := json.Unmarshal([]byte(raw), &s)
		if err == nil {
			t.Errorf("%q was decoded: %q", raw, s.Reveal())
		} else if strings.Contains(err.Error(), "a\x01b") {
			t.Errorf("%q: the refusal repeats the value: %v", raw, err)
		}
	}
	var s Secret
	if err := json.Unmarshal([]byte(`null`), &s); err != nil || s.Given() {
		t.Errorf("null: %v %v", err, s.Given())
	}
	if data, err := json.Marshal(struct{ K Secret }{s}); err == nil {
		t.Errorf("a secret was encoded: %s", data)
	}
}

func TestOneLine(t *testing.T) {
	t.Parallel()
	for raw, ok := range map[string]bool{
		`"ghp_abc"`:  true,
		`"a b"`:      true,
		`"a\nb"`:     false,
		`"a\rb"`:     false,
		`"a\u0000b"`: false,
		`"a\u007fb"`: false,
		`""`:         false,
		`"\t"`:       false,
	} {
		var s Secret
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			t.Fatal(err)
		}
		err := oneLine("token", s)
		if (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
		if err != nil && (KindOf(err) != KindBadRequest || !strings.HasPrefix(err.Error(), "token ")) {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if err := oneLine("token", Secret{}); err == nil || err.Error() != "token is required" {
		t.Errorf("absent: %v", err)
	}
}
