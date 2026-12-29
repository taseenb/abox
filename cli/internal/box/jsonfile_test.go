package box

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// docs are JSON as jq prints it, with its escapes and what it leaves raw (`/`, `<`, U+2028).
var docs = []string{
	`{"schema":"abox/instance@1","schema_version":1,"install_id":"0f9e","admin":{"name":"tester","home":"/home/tester"},"units":["abox-opencode.service","abox-web.service"],"paths":[],"files":[{"path":"/usr/local/bin/abox","kind":"symlink","target":"/opt/abox/bin/abox"}],"web":{"enabled":true},"empty":{},"upgrades":[{"at":"2026-11-11T00:00:15Z","from":"0.4.0","to":"0.5.0","status":"ok"}]}`,
	`{"s":"quote \" backslash \\ slash / tab \t nl \n cr \r ff \f bs \b nul \u0000 esc \u001b del \u007f c1 \u0085 nbsp   é ☃ 𝄞 ls   ps   <script>&amp;"}`,
	`[1,-2,0,1.5,0.3141,12.5,1000000,-0.25,true,false,null,"",[],{},[[]],[{}]]`,
	`{"a":{"b":{"c":[1,{"d":"e"}]}},"z":null}`,
	`"just a string"`, `42`, `[]`, `{}`,
}

func jq(t *testing.T, args []string, in string) string {
	t.Helper()
	cmd := exec.Command("jq", args...)
	cmd.Stdin = strings.NewReader(in)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("jq %v: %v", args, err)
	}
	return string(out)
}

func TestFormatIsWhatJqPrints(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("no jq here (the Linux gate has it)")
	}
	for _, doc := range docs {
		v, err := ParseDoc([]byte(doc))
		if err != nil {
			t.Fatalf("%s: %v", doc, err)
		}
		if got, want := string(Format(v)), jq(t, []string{"."}, doc); got != want {
			t.Errorf("pretty differs for %s\n--- go ---\n%s--- jq ---\n%s", doc, got, want)
		}
		if got, want := string(FormatCompact(v)), jq(t, []string{"-c", "."}, doc); got != want {
			t.Errorf("compact differs for %s\n go %q\n jq %q", doc, got, want)
		}
	}
}

func TestParseDocKeepsOrderNumbersAndTheLastOfARepeatedKey(t *testing.T) {
	v, err := ParseDoc([]byte(`{"b":1.50,"a":1e3,"b":2}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(FormatCompact(v)); got != `{"b":2,"a":1e3}`+"\n" {
		t.Fatalf("%q", got)
	}
	for _, bad := range []string{`{"a":1} {"b":2}`, `{"a":`, ``, `{1:2}`} {
		if _, err := ParseDoc([]byte(bad)); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestQuoteNeverEscapesWhatJqLeavesRaw(t *testing.T) {
	var b bytes.Buffer
	Quote(&b, "</script> &")
	if b.String() != "\"</script> &\"" {
		t.Fatalf("%q", b.String())
	}
}
