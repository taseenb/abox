package ops

import (
	"os"
	"strings"
	"testing"
)

// A deployed file over the editor's limit is refused with the command that prints it.
func TestTheDeployedConfigurationIsReadBesideTheAdminsOwn(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	deployed := func() (*ConfigDeployed, string) {
		t.Helper()
		a, line := w.ask("config.deployed", `null`)
		if !a.OK {
			t.Fatalf("%s", line)
		}
		return a.Result.(*ConfigDeployed), line
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Remove(w.d.P.ConfigDeployed); err != nil {
		t.Fatal(err)
	}
	r, line := deployed()
	if r.State != "new" || r.Text != "" || r.Digest != "" || r.Mtime != "" || len(r.Diff) != 0 || r.File != w.d.P.ConfigDeployed {
		t.Errorf("never applied: %s", line)
	}
	write(w.d.P.ConfigDeployed, adminBefore)
	if r, line := deployed(); r.State != "identical" || r.Text != adminBefore || r.Digest != digestOf([]byte(adminBefore)) ||
		r.Mtime == "" || len(r.Diff) != 0 {
		t.Errorf("the same file: %s", line)
	}
	write(w.d.P.ConfigDeployed, strings.ReplaceAll(adminBefore, "\n  ", " "))
	if r, line := deployed(); r.State != "layout-only" || len(r.Diff) != 0 {
		t.Errorf("another layout: %s", line)
	}
	write(w.d.P.ConfigDeployed, adminAfter)
	r, line = deployed()
	if diff := strings.Join(r.Diff, "\n"); r.State != "changed" || r.Text != adminAfter ||
		!strings.HasPrefix(diff, "--- "+w.d.P.ConfigDeployed+"\n+++ "+w.adminFile()+"\n") ||
		!strings.Contains(diff, "\n-        \"default\": \"groq/allam-2-7b\"\n+        \"default\": \"deepseek/deepseek-flash\"\n") {
		t.Errorf("a change not applied yet: %s", line)
	}
	write(w.adminFile(), `{"schema_version": 4,`)
	if r, line := deployed(); r.State != "changed" || !strings.Contains(strings.Join(r.Diff, "\n"), "\n+{\"schema_version\": 4,") {
		t.Errorf("an admin's file that is not JSON: %s", line)
	}
	write(w.d.P.ConfigDeployed, `{"repos": [], "pad": "`+strings.Repeat("x", maxConfigBytes)+`"}`)
	if a, line := w.ask("config.deployed", `null`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != w.d.P.ConfigDeployed+" is longer than 524288 bytes. Run sudo abox config show --deployed to print it" {
		t.Errorf("a deployed file over the limit: %s", line)
	}
	write(w.d.P.ConfigDeployed, adminBefore)
	write(w.adminFile(), `{"repos": [], "pad": "`+strings.Repeat("x", maxConfigBytes)+`"}`)
	if a, line := w.ask("config.deployed", `null`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != w.adminFile()+" is longer than 524288 bytes. Run sudo abox config sync --dry-run to compare it" {
		t.Errorf("an admin's file over the limit: %.300s", line)
	}
	// the longest answer: both files at the limit, one line each, of a character JSON writes twice as long
	long := func(c string) string { return `{"pad": "` + strings.Repeat(c, (maxConfigBytes-12)/2) + `"}` }
	write(w.d.P.ConfigDeployed, long(`\"`))
	write(w.adminFile(), long(`\\`))
	if a, line := w.ask("config.deployed", `null`); !a.OK || len(line) > Must("config.deployed").AnswerMax {
		t.Errorf("the longest answer: ok %v, %d bytes, the web reads %d", a.OK, len(line), Must("config.deployed").AnswerMax)
	}
	if a, line := w.ask("config.deployed", `{"x":1}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("an argument: %s", line)
	}
}
