package ops

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestTaskGoSendsTheVerbTheBudgetAndTheGates(t *testing.T) {
	seen := fakeControl(t, func(*http.Request, map[string]any) (int, string) {
		return 200, `{"answer":"accepted","why":"abox approved the plan and started phase 1.","task":` + taskJSON + `}`
	})
	d, _ := world(t)
	res, err := Do(context.Background(), d, Must("task.go"), TaskGoArgs{Task: "github:o/r#5", Budget: 3, Gates: "phase"})
	if err != nil || res.(ControlAnswer).Why != "abox approved the plan and started phase 1." {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := Do(context.Background(), d, Must("task.go"), TaskGoArgs{Task: "github:o/r#5"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []TaskGoArgs{{Task: "github:o/r#5", Budget: -1}, {Task: "github:o/r#5", Budget: 501}, {Task: "github:o/r#5", Gates: "all"}} {
		if _, err := Do(context.Background(), d, Must("task.go"), bad); KindOf(err) != KindBadRequest {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	want := []string{
		`{"options":{"budget":3,"gates":"phase"},"task":{"source":"github","thread":"o/r#5"},"verb":"go","via":"cli"}`,
		`{"task":{"source":"github","thread":"o/r#5"},"verb":"go","via":"cli"}`,
	}
	if len(*seen) != len(want) {
		t.Fatalf("%d requests: %v", len(*seen), *seen)
	}
	for i, w := range want {
		if got, _ := json.Marshal((*seen)[i]["body"]); string(got) != w {
			t.Errorf("request %d: %s\nwant %s", i, got, w)
		}
	}
	if o := Must("task.go"); !o.Root || o.Plan || !o.Write {
		t.Errorf("task.go: root %v plan %v write %v", o.Root, o.Plan, o.Write)
	}
}

func TestTaskGoRefusedByAgentdIsRefused(t *testing.T) {
	fakeControl(t, func(*http.Request, map[string]any) (int, string) {
		return 200, `{"answer":"refused","why":"Nothing here waits for approval.","task":` + taskJSON + `}`
	})
	d, _ := world(t)
	_, err := Do(context.Background(), d, Must("task.go"), TaskGoArgs{Task: "github:o/r#5"})
	if KindOf(err) != KindRefused || err.Error() != "Nothing here waits for approval." {
		t.Fatalf("%v", err)
	}
}
