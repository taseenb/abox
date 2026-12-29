package apply

import (
	"strconv"
	"strings"
	"testing"
)

// A capped unified diff; non-JSON compares by lines.
func TestCompareSaysHowTheAdminsConfigurationDiffersFromTheDeployedOne(t *testing.T) {
	const deployed = `{"schema_version": 4, "repos": [], "limits": {"max_runs": 2}}` + "\n"
	for _, c := range []struct {
		what, old, src string
		present        bool
		state          string
		diff           string
	}{
		{"never applied", "", deployed, false, PlanNew, ""},
		{"the same bytes", deployed, deployed, true, PlanIdentical, ""},
		{"another layout", deployed, "{\n  \"limits\": {\"max_runs\": 2},\n  \"repos\": [], \"schema_version\": 4\n}\n", true, PlanLayoutOnly, ""},
		{"a change", deployed, `{"schema_version": 4, "repos": [], "limits": {"max_runs": 3}}`, true, PlanChanged,
			"--- /etc/abox/config.json\n+++ /home/a/config.json\n@@ -1,6 +1,6 @@\n {\n   \"limits\": {\n-    \"max_runs\": 2\n" +
				"+    \"max_runs\": 3\n   },\n   \"repos\": [],\n   \"schema_version\": 4"},
		{"not JSON", deployed, "{\"schema_version\": 4,\n", true, PlanChanged,
			"--- /etc/abox/config.json\n+++ /home/a/config.json\n@@ -1,7 +1,2 @@\n-{\n-  \"limits\": {\n-    \"max_runs\": 2\n-  },\n" +
				"-  \"repos\": [],\n-  \"schema_version\": 4\n-}\n+{\"schema_version\": 4,\n+"},
	} {
		state, diff := Compare("/etc/abox/config.json", "/home/a/config.json", []byte(c.old), []byte(c.src), c.present)
		if state != c.state || strings.Join(diff, "\n") != c.diff {
			t.Errorf("%s: %s\n%s", c.what, state, strings.Join(diff, "\n"))
		}
	}
	var src strings.Builder
	src.WriteString(`{"repos": [`)
	for i := range 100 {
		if i > 0 {
			src.WriteString(",")
		}
		src.WriteString(`{"slug": "o/r` + strconv.Itoa(i) + `"}`)
	}
	src.WriteString("]}\n")
	if state, diff := Compare("d", "s", []byte(deployed), []byte(src.String()), true); state != PlanChanged || len(diff) != planDiffMax {
		t.Errorf("a long change: %s, %d lines", state, len(diff))
	}
}
