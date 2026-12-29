package ops

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestTaskPauseAndResumeSendTheVerbTheTextAndTheBudget(t *testing.T) {
	seen := fakeControl(t, func(*http.Request, map[string]any) (int, string) {
		return 200, `{"answer":"accepted","why":"The task resumes.","task":` + taskJSON + `}`
	})
	d, _ := world(t)
	if _, err := Do(context.Background(), d, Must("task.pause"), TaskArgs{Task: "github:o/r#5"}); err != nil {
		t.Fatal(err)
	}
	res, err := Do(context.Background(), d, Must("task.resume"), TaskResumeArgs{Task: "github:o/r#5", Text: "add a test", Budget: 10})
	if err != nil || res.(ControlAnswer).Why != "The task resumes." {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := Do(context.Background(), d, Must("task.resume"), TaskResumeArgs{Run: runA}); err != nil {
		t.Fatal(err)
	}
	for _, budget := range []int{-1, 101} {
		if _, err := Do(context.Background(), d, Must("task.resume"), TaskResumeArgs{Task: "github:o/r#5", Budget: budget}); KindOf(err) != KindBadRequest {
			t.Errorf("budget %d: %v", budget, err)
		}
	}
	want := []string{
		`{"task":{"source":"github","thread":"o/r#5"},"verb":"pause","via":"cli"}`,
		`{"options":{"budget":10},"task":{"source":"github","thread":"o/r#5"},"text":"add a test","verb":"resume","via":"cli"}`,
		`{"task":{"run":"` + runA + `"},"verb":"resume","via":"cli"}`,
	}
	if len(*seen) != len(want) {
		t.Fatalf("%d requests: %v", len(*seen), *seen)
	}
	for i, w := range want {
		if got, _ := json.Marshal((*seen)[i]["body"]); string(got) != w {
			t.Errorf("request %d: %s\nwant %s", i, got, w)
		}
	}
	for _, op := range []string{"task.pause", "task.resume", "task.handoff"} {
		if o := Must(op); !o.Root || o.Plan {
			t.Errorf("%s: root %v plan %v", op, o.Root, o.Plan)
		}
	}
	if !Must("task.pause").Write || !Must("task.resume").Write || Must("task.handoff").Write {
		t.Error("pause and resume write; handoff reads")
	}
}

func TestTaskHandoffReadsTheListOrOne(t *testing.T) {
	seen := fakeControl(t, func(r *http.Request, _ map[string]any) (int, string) {
		switch r.URL.EscapedPath() {
		case "/tasks/github:o%2Fr%235/handoffs":
			return 200, `{"handoffs":[{"n":3,"at":"2026-12-18T10:00:00.000Z","reason":"point","run":"` + runA + `","goal":"the goal"}]}`
		case "/tasks/github:o%2Fr%235/handoffs/3":
			return 200, `{"handoff":{"n":3,"session":3,"at":"2026-12-18T10:00:00.000Z","run":"` + runA + `","reason":"point","fields":{"goal":"g","done":["d"],"next":["n"],"checks":["go test"]}}}`
		case "/tasks/github:o%2Fr%235/handoffs/4":
			return 404, `{"error":"The task has no handoff 4."}`
		}
		return 404, `{"error":"no such task"}`
	})
	d, _ := world(t)
	res, err := Do(context.Background(), d, Must("task.handoff"), TaskHandoffArgs{Task: "github:o/r#5"})
	if list := res.(TaskHandoffs); err != nil || len(list.Handoffs) != 1 || list.Handoffs[0].Goal != "the goal" || list.Handoff != nil {
		t.Fatalf("%+v %v", res, err)
	}
	res, err = Do(context.Background(), d, Must("task.handoff"), TaskHandoffArgs{Task: "github:o/r#5", N: 3})
	if one := res.(TaskHandoffs).Handoff; err != nil || one == nil || one.Session != 3 || one.Fields.Checks[0] != "go test" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := Do(context.Background(), d, Must("task.handoff"), TaskHandoffArgs{Task: "github:o/r#5", N: 4}); KindOf(err) != KindRefused || err.Error() != "The task has no handoff 4." {
		t.Fatalf("a missing number: %v", err)
	}
	if _, err := Do(context.Background(), d, Must("task.handoff"), TaskHandoffArgs{Task: "github:o/r#6"}); KindOf(err) != KindRefused || err.Error() != "no such task" {
		t.Fatalf("a missing task: %v", err)
	}
	if _, err := Do(context.Background(), d, Must("task.handoff"), TaskHandoffArgs{Task: "nope"}); KindOf(err) != KindBadRequest {
		t.Fatalf("a bad task: %v", err)
	}
	if len(*seen) != 4 {
		t.Fatalf("%d requests", len(*seen))
	}
}

func TestTaskDecisionsReadsTheLog(t *testing.T) {
	seen := fakeControl(t, func(r *http.Request, _ map[string]any) (int, string) {
		switch r.URL.EscapedPath() {
		case "/tasks/github:o%2Fr%235/decisions":
			return 200, `{"decisions":[{"n":1,"round":1,"by":"triage","topic":"Database","question":"Which?","recommended":"Postgres","answer":"Postgres","how":"yes","person":"alice","at":"2026-12-18T10:00:00.000Z"},{"n":2,"round":2,"by":"lead","topic":"Cache","question":"Which?","recommended":"none"}],"round":{"n":2,"open":[2],"by":"lead"},"confirm":[{"n":1,"now":"SQLite"}]}`
		case "/tasks/github:o%2Fr%236/decisions":
			return 404, `{"error":"The task has no decisions."}`
		}
		return 404, `{"error":"no such task"}`
	})
	d, _ := world(t)
	res, err := Do(context.Background(), d, Must("task.decisions"), TaskShowArgs{Task: "github:o/r#5"})
	log := res.(TaskDecisions)
	if err != nil || len(log.Decisions) != 2 || *log.Decisions[0].Answer != "Postgres" || log.Decisions[1].Answer != nil || log.Round.Open[0] != 2 || log.Confirm[0].Now != "SQLite" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := Do(context.Background(), d, Must("task.decisions"), TaskShowArgs{Task: "github:o/r#6"}); KindOf(err) != KindRefused || err.Error() != "The task has no decisions." {
		t.Fatalf("no log: %v", err)
	}
	if _, err := Do(context.Background(), d, Must("task.decisions"), TaskShowArgs{Task: "nope"}); KindOf(err) != KindBadRequest {
		t.Fatalf("a bad task: %v", err)
	}
	if o := Must("task.decisions"); !o.Root || o.Plan || o.Write {
		t.Errorf("task.decisions: root %v plan %v write %v", o.Root, o.Plan, o.Write)
	}
	if len(*seen) != 2 {
		t.Fatalf("%d requests", len(*seen))
	}
}
