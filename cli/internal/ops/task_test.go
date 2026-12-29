package ops

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeControl serves agentd's control API on a unix socket: answer gives each request's status and body.
func fakeControl(t *testing.T, answer func(r *http.Request, body map[string]any) (int, string)) *[]map[string]any {
	t.Helper()
	dir, err := os.MkdirTemp("", "ctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var seen []map[string]any
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body := map[string]any{"method": r.Method, "path": r.URL.EscapedPath()}
		if len(data) > 0 {
			var sent map[string]any
			if err := json.Unmarshal(data, &sent); err != nil {
				t.Errorf("not JSON: %s", data)
			}
			body["body"] = sent
		}
		seen = append(seen, body)
		status, text := answer(r, body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, text)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	old := controlSocket
	controlSocket = socket
	t.Cleanup(func() { controlSocket = old })
	return &seen
}

const taskJSON = `{"key":"github:o/r#5","source":"github","thread":"o/r#5","repo":"o/r","state":"working","phase":"build","run_id":"` + runA + `"}`

func TestTaskStopSendsTheRequestAndReturnsTheAnswer(t *testing.T) {
	seen := fakeControl(t, func(*http.Request, map[string]any) (int, string) {
		return 200, `{"answer":"accepted","why":"The run was stopped.","task":` + taskJSON + `}`
	})
	d, _ := world(t)
	res, err := Do(context.Background(), d, Must("task.stop"), TaskArgs{Run: runA})
	if err != nil {
		t.Fatal(err)
	}
	got := res.(ControlAnswer)
	if got.Answer != "accepted" || got.Why != "The run was stopped." || got.Task.Key != "github:o/r#5" || got.Task.Phase != "build" {
		t.Fatalf("%+v", got)
	}
	sent, _ := json.Marshal((*seen)[0])
	if want := `{"body":{"task":{"run":"` + runA + `"},"verb":"stop","via":"cli"},"method":"POST","path":"/control"}`; string(sent) != want {
		t.Fatalf("sent %s\nwant %s", sent, want)
	}
}

func TestTaskRetryAndSteerNameTheThreadAndCarryTheText(t *testing.T) {
	seen := fakeControl(t, func(*http.Request, map[string]any) (int, string) {
		return 200, `{"answer":"queued","why":"agentd is busy. It acts on this at its next tick, unless it restarts first.","task":` + taskJSON + `}`
	})
	d, _ := world(t)
	d.Actor.Via = ViaWeb
	res, err := Do(context.Background(), d, Must("task.retry"), TaskRetryArgs{Task: "github:o/r#5", Message: "use the cache"})
	if err != nil || res.(ControlAnswer).Answer != "queued" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := Do(context.Background(), d, Must("task.steer"), TaskSteerArgs{Task: "github:o/r#5", Text: "smaller"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Do(context.Background(), d, Must("task.steer"), TaskSteerArgs{Task: "github:o/r#5"}); KindOf(err) != KindBadRequest {
		t.Fatalf("a steer with no text: %v", err)
	}
	if len(*seen) != 2 {
		t.Fatalf("%d requests", len(*seen))
	}
	retry, _ := json.Marshal((*seen)[0]["body"])
	steer, _ := json.Marshal((*seen)[1]["body"])
	if string(retry) != `{"task":{"source":"github","thread":"o/r#5"},"text":"use the cache","verb":"retry","via":"web"}` ||
		string(steer) != `{"task":{"source":"github","thread":"o/r#5"},"text":"smaller","verb":"steer","via":"web"}` {
		t.Fatalf("%s\n%s", retry, steer)
	}
}

func TestARefusalIsTheOpsRefusedErrorWithItsWhy(t *testing.T) {
	fakeControl(t, func(*http.Request, map[string]any) (int, string) {
		return 200, `{"answer":"refused","why":"The box is on standby. Run ` + "`sudo abox standby off`" + ` first.","task":` + taskJSON + `}`
	})
	d, _ := world(t)
	_, err := Do(context.Background(), d, Must("task.retry"), TaskRetryArgs{Run: runA})
	if KindOf(err) != KindRefused || err.Error() != "The box is on standby. Run `sudo abox standby off` first." {
		t.Fatalf("%v", err)
	}
}

func TestNoSocketSaysAgentdIsNotRunning(t *testing.T) {
	d, _ := world(t)
	old := controlSocket
	controlSocket = filepath.Join(t.TempDir(), "none")
	t.Cleanup(func() { controlSocket = old })
	for _, op := range []string{"task.list", "task.stop"} {
		var args any = NoArgs{}
		if op == "task.stop" {
			args = TaskArgs{Run: runA}
		}
		_, err := Do(context.Background(), d, Must(op), args)
		if err == nil || err.Error() != "agentd is not running. Run `sudo abox doctor`." {
			t.Fatalf("%s: %v", op, err)
		}
	}
}

func TestTheReadsAnswerTheTasks(t *testing.T) {
	seen := fakeControl(t, func(r *http.Request, _ map[string]any) (int, string) {
		detail := strings.TrimSuffix(taskJSON, "}") + `,"cost_usd":0.42,"runs":["` + runA + `"],"steers":1,"verbs":["message","stop","status"],"message":"steer"}`
		switch r.URL.EscapedPath() {
		case "/tasks":
			return 200, `{"tasks":[` + detail + `]}`
		case "/tasks/github:o%2Fr%235":
			return 200, detail
		}
		return 404, `{"error":"no such task"}`
	})
	d, _ := world(t)
	res, err := Do(context.Background(), d, Must("task.list"), NoArgs{})
	if list := res.(TaskList); err != nil || len(list.Tasks) != 1 || list.Tasks[0].CostUSD != 0.42 || list.Tasks[0].Steers != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	res, err = Do(context.Background(), d, Must("task.show"), TaskShowArgs{Task: "github:o/r#5"})
	if detail := res.(TaskDetail); err != nil || detail.Runs[0] != runA || detail.State != "working" || strings.Join(detail.Verbs, ",") != "message,stop,status" || detail.Message != "steer" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := Do(context.Background(), d, Must("task.show"), TaskShowArgs{Task: "github:o/r#6"}); KindOf(err) != KindRefused || err.Error() != "no such task" {
		t.Fatalf("%v", err)
	}
	if got := (*seen)[1]["path"]; got != "/tasks/github:o%2Fr%235" {
		t.Fatalf("%v", got)
	}
}
