package box

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The client reads what a box says as data from outside: a field that has not its form is left out, and so is any field
// the page does not know.
func TestAGlanceKeepsNamesStatesAndCountsOnly(t *testing.T) {
	g, err := ReadGlance([]byte(`{
		"standby": true, "title": "a prompt", "html": "<script>",
		"units": [{"name":"shop","project":true,"repos":["acme/api","acme/web","../../etc","<img>"]},{"name":"acme/docs","repos":["acme/docs"]},{"name":"<b>x</b>","project":true},{"name":"acme/web","project":true}],
		"runs": [
			{"id":"20261226-1-abc","repo":"acme/api","project":"shop","type":"feature","phase":"building","step":"starting building","change":true,"started_at":"2026-12-26T10:00:00.123Z","title":"secret words","agents":[{"role":"builder","state":"active","model":"x"},{"role":"b<r>","state":"active"},{"role":"lead","state":"dancing"}]},
			{"id":"a b","repo":"acme/api","phase":"building"}, {"id":"x","repo":"acme/api","phase":"<b>"}, {"id":"x","phase":"building"}, {"id":"x","repo":"a/b/c","phase":"building"}, {"id":"x","repo":"acme/api","project":"<b>","phase":"building"},
			{"id":"y","repo":"acme/api","phase":"waiting","waiting":true,"type":"A TYPE","step":"\u202e","started_at":"soon"}],
		"sessions": [{"harness":"OpenCode","project":"shop","started_at":"2026-12-26T10:00:00Z","folder":"/home/x"},{"harness":"Claude","started_at":"2026-12-26T10:00:00Z"},{"harness":"\u001b[31m","repo":"acme/api","started_at":"2026-12-26T10:00:00Z"},{"harness":"Claude","repo":"acme/api"}],
		"queue": [{"repo":"acme/api","thread":"acme/api#7"},{"project":"shop"}],
		"today_usd": 1.5}`))
	if err != nil {
		t.Fatal(err)
	}
	spent := 1.5
	want := Glance{Standby: true, TodayUSD: &spent,
		Units: []GlanceUnit{{Name: "shop", Project: true, Repos: []string{"acme/api", "acme/web"}}, {Name: "acme/docs", Repos: []string{"acme/docs"}}},
		Runs: []GlanceRun{
			{ID: "20261226-1-abc", GlanceUnitRef: GlanceUnitRef{"acme/api", "shop"}, Type: "feature", Phase: "building", Step: "starting building",
				Started: "2026-12-26T10:00:00Z", Agents: []GlanceAgent{{"builder", "active"}}},
			{ID: "y", GlanceUnitRef: GlanceUnitRef{Repo: "acme/api"}, Phase: "waiting", Waiting: true, Agents: []GlanceAgent{}}},
		Sessions: []GlanceSession{{"OpenCode", GlanceUnitRef{Project: "shop"}, "2026-12-26T10:00:00Z"}},
		Queue:    []GlanceUnitRef{{Repo: "acme/api"}}}
	if !reflect.DeepEqual(g, want) {
		got, _ := json.MarshalIndent(g, "", " ")
		t.Fatalf("%s", got)
	}
}

func TestAGlanceHasLimitsAndIsRefusedWhenItIsNotOne(t *testing.T) {
	for name, text := range map[string]string{"nothing": "", "a list": "[]", "a wrong type": `{"runs":"x"}`, "cut": `{"runs":[`, "too long": `{"x":"` + strings.Repeat("x", GlanceMax) + `"}`} {
		if g, err := ReadGlance([]byte(text)); err == nil {
			t.Errorf("%s: %+v", name, g)
		} else if strings.Contains(err.Error(), "xx") {
			t.Errorf("%s: its words are in the error: %v", name, err)
		}
	}
	run := `{"id":"x","repo":"acme/api","phase":"building"},`
	many, err := ReadGlance([]byte(`{"today_usd":-1,"runs":[` + strings.TrimSuffix(strings.Repeat(run, 100), ",") + `]}`))
	if err != nil || len(many.Runs) != glanceRuns || many.TodayUSD != nil {
		t.Fatalf("%v %d %v", err, len(many.Runs), many.TodayUSD)
	}
	if empty, err := ReadGlance([]byte(`{}`)); err != nil || empty.Units == nil || empty.Runs == nil || empty.Sessions == nil || empty.Queue == nil {
		t.Fatalf("a list is never null: %+v %v", empty, err)
	}
}
