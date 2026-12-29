package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The task.* ops call agentd's control API on its socket (abox-control.socket, root's alone, 0600):
// agentd answers accepted, queued or refused, and why. The writes are handed to agentd's loop, which acts between
// its ticks; agentd answers queued when it is busy past 10 s, and still acts on the request.

func init() {
	register(
		&Op{Name: "task.list", Root: true, Timeout: taskTimeout, Decode: strict[NoArgs], Run: typed(taskList)},
		&Op{Name: "task.show", Root: true, Timeout: taskTimeout, Decode: strict[TaskShowArgs], Run: typed(taskShow)},
		&Op{Name: "task.stop", Write: true, Root: true, Timeout: taskTimeout, Decode: strict[TaskArgs], Run: typed(taskStop), AuditArgs: taskAudit},
		&Op{Name: "task.retry", Write: true, Root: true, Timeout: taskTimeout, Decode: strict[TaskRetryArgs], Run: typed(taskRetry), AuditArgs: taskAudit},
		&Op{Name: "task.steer", Write: true, Root: true, Timeout: taskTimeout, Decode: strict[TaskSteerArgs], Run: typed(taskSteer), AuditArgs: taskAudit},
	)
}

const (
	taskTimeout = 15 * time.Second
	// taskAnswerMax: a task's detail is small; the list of every task stays well under it.
	taskAnswerMax = 1 << 20
	// taskTextMax: agentd takes a request of 16 KiB at most; the text leaves room for the rest.
	taskTextMax = 8 << 10
)

// controlSocket is agentd's control socket (a test serves its own).
var controlSocket = box.ControlSocket

// errAgentdDown: no socket, or nothing listening on it.
var errAgentdDown = errors.New("agentd is not running. Run `sudo abox doctor`.")

// TaskArgs names a task, `SOURCE:THREAD`, or a run (its task).
type TaskArgs struct {
	Task string `json:"task,omitempty"`
	Run  string `json:"run,omitempty"`
}

type TaskShowArgs struct {
	Task string `json:"task"`
}

type TaskRetryArgs struct {
	Task    string `json:"task,omitempty"`
	Run     string `json:"run,omitempty"`
	Message string `json:"message,omitempty"`
}

type TaskSteerArgs struct {
	Task string `json:"task,omitempty"`
	Run  string `json:"run,omitempty"`
	Text string `json:"text"`
}

// TaskView is a task as agentd's control API shows it.
type TaskView struct {
	Key      string `json:"key"`
	Source   string `json:"source"`
	Thread   string `json:"thread"`
	Repo     string `json:"repo"`
	Project  string `json:"project,omitempty"`
	State    string `json:"state"`
	On       string `json:"on,omitempty"`
	Phase    string `json:"phase,omitempty"`
	RunID    string `json:"run_id,omitempty"`
	Position int    `json:"position,omitempty"`
	// The lead's session, the budget, the pause and the handoffs kept.
	Session  *TaskSession `json:"session,omitempty"`
	Budget   *TaskBudget  `json:"budget,omitempty"`
	Paused   *TaskPaused  `json:"paused,omitempty"`
	Handoffs int          `json:"handoffs,omitempty"`
	// Push: the change that waits for a person's approval before its push, when On is push.
	Push *TaskPush `json:"push,omitempty"`
}

// TaskPush is a change that waits for approval: its id (the approval names it), since when, its security-sensitive files per repository, and a note when
// the box's credential cannot push them. agentd masks the texts.
type TaskPush struct {
	ID    string          `json:"id"`
	At    string          `json:"at"`
	Files []TaskPushFiles `json:"files"`
	Note  string          `json:"note,omitempty"`
}

// TaskPushFiles are a repository's: at most 20 paths, More counts the rest.
type TaskPushFiles struct {
	Repo  string   `json:"repo"`
	Paths []string `json:"paths"`
	More  int      `json:"more,omitempty"`
}

// TaskSession is a task's lead session: its number in the task, its context's tokens, its handoff point.
type TaskSession struct {
	N      int `json:"n"`
	Tokens int `json:"tokens"`
	Point  int `json:"point"`
}

// TaskBudget is a task's budget and what it spent, in USD.
type TaskBudget struct {
	LimitUSD float64 `json:"limit_usd"`
	SpentUSD float64 `json:"spent_usd"`
}

// TaskPaused says who paused a task, when, and why.
type TaskPaused struct {
	By     string `json:"by"`
	At     string `json:"at"`
	Reason string `json:"reason"`
}

// KeptWork is a stopped run's work kept on its branch, for a retry.
type KeptWork struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
}

// TaskDetail is a task with its cost, its last runs, its queued steers, its kept work, and the verbs its state allows
// (Message: what a plain message does there).
type TaskDetail struct {
	TaskView
	Since   string     `json:"since,omitempty"`
	Verbs   []string   `json:"verbs"`
	Message string     `json:"message,omitempty"`
	CostUSD float64    `json:"cost_usd"`
	Runs    []string   `json:"runs"`
	Steers  int        `json:"steers"`
	Kept    []KeptWork `json:"kept,omitempty"`
	// The decision log's entries and open round, the explorer's question, the chatter read (no text), and a
	// done task still followed until its thread closes.
	Decisions int            `json:"decisions,omitempty"`
	Round     *DecisionRound `json:"round,omitempty"`
	Explore   *TaskExplore   `json:"explore,omitempty"`
	Chatter   []TaskChatter  `json:"chatter,omitempty"`
	Followed  bool           `json:"followed,omitempty"`
	// A planned task's plan.
	Plan *TaskPlan `json:"plan,omitempty"`
}

// TaskExplore is the explorer's question on a task's thread: queued or running, since when; Capped: the day's budget
// holds it.
type TaskExplore struct {
	State  string `json:"state"`
	At     string `json:"at"`
	Capped bool   `json:"capped,omitempty"`
}

// TaskChatter is a message read as talk between people: who, when.
type TaskChatter struct {
	By string `json:"by"`
	At string `json:"at"`
}

type TaskList struct {
	Tasks []TaskDetail `json:"tasks"`
}

// RunIDs: every task's run in flight and its ended runs, for ResolveRun.
func (l TaskList) RunIDs() []string {
	var ids []string
	for _, t := range l.Tasks {
		if t.RunID != "" {
			ids = append(ids, t.RunID)
		}
		ids = append(ids, t.Runs...)
	}
	return ids
}

// ControlAnswer is agentd's answer to a write: accepted or queued (a refusal is the op's Refused error).
type ControlAnswer struct {
	Answer   string   `json:"answer"`
	Why      string   `json:"why"`
	Task     TaskView `json:"task"`
	Position int      `json:"position,omitempty"`
	Applied  string   `json:"applied,omitempty"`
	Change   string   `json:"change,omitempty"`
}

func taskAudit(args any) map[string]any {
	var task, run string
	switch a := args.(type) {
	case TaskArgs:
		task, run = a.Task, a.Run
	case TaskRetryArgs:
		task, run = a.Task, a.Run
	case TaskSteerArgs:
		task, run = a.Task, a.Run
	case TaskResumeArgs:
		task, run = a.Task, a.Run
	}
	out := map[string]any{}
	if taskKey.MatchString(task) {
		out["task"] = task
	}
	if runIDPattern.MatchString(run) {
		out["run"] = run
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func taskList(ctx context.Context, _ Deps, _ NoArgs) (TaskList, error) {
	var out TaskList
	if err := controlCall(ctx, http.MethodGet, "/tasks", nil, &out); err != nil {
		return TaskList{}, err
	}
	if out.Tasks == nil {
		out.Tasks = []TaskDetail{}
	}
	return out, nil
}

func taskShow(ctx context.Context, _ Deps, a TaskShowArgs) (TaskDetail, error) {
	if !taskKey.MatchString(a.Task) {
		return TaskDetail{}, BadRequest("TASK is SOURCE:THREAD: the source's id, a colon and the thread")
	}
	var out TaskDetail
	err := controlCall(ctx, http.MethodGet, "/tasks/"+url.PathEscape(a.Task), nil, &out)
	return out, err
}

func taskStop(ctx context.Context, d Deps, a TaskArgs) (ControlAnswer, error) {
	return control(ctx, d, "stop", a.Task, a.Run, "", nil)
}

func taskRetry(ctx context.Context, d Deps, a TaskRetryArgs) (ControlAnswer, error) {
	return control(ctx, d, "retry", a.Task, a.Run, a.Message, nil)
}

func taskSteer(ctx context.Context, d Deps, a TaskSteerArgs) (ControlAnswer, error) {
	if strings.TrimSpace(a.Text) == "" {
		return ControlAnswer{}, BadRequest("a steer needs a text")
	}
	return control(ctx, d, "steer", a.Task, a.Run, a.Text, nil)
}

func control(ctx context.Context, d Deps, verb, task, run, text string, options map[string]any) (ControlAnswer, error) {
	target, err := taskTarget(task, run)
	if err != nil {
		return ControlAnswer{}, err
	}
	if len(text) > taskTextMax {
		return ControlAnswer{}, BadRequest("the text is longer than %d bytes", taskTextMax)
	}
	via := ViaCLI
	if d.Actor.Via == ViaWeb {
		via = ViaWeb
	}
	body := map[string]any{"verb": verb, "task": target, "via": via}
	if text != "" {
		body["text"] = text
	}
	if options != nil {
		body["options"] = options
	}
	var out ControlAnswer
	if err := controlCall(ctx, http.MethodPost, "/control", body, &out); err != nil {
		return ControlAnswer{}, err
	}
	switch out.Answer {
	case "accepted", "queued":
		return out, nil
	case "refused":
		return ControlAnswer{}, Refused("%s", out.Why)
	}
	return ControlAnswer{}, fmt.Errorf("agentd answered %q, not accepted, queued or refused", out.Answer)
}

// taskKey: SOURCE:THREAD, the source a plain id.
var taskKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}:[^\s]{1,512}$`)

func taskTarget(task, run string) (map[string]string, error) {
	switch {
	case task != "" && run != "":
		return nil, BadRequest("name a task or a run, not both")
	case run != "":
		if err := checkRunID(run); err != nil {
			return nil, err
		}
		return map[string]string{"run": run}, nil
	case taskKey.MatchString(task):
		source, thread, _ := strings.Cut(task, ":")
		return map[string]string{"source": source, "thread": thread}, nil
	case task != "":
		return nil, BadRequest("TASK is SOURCE:THREAD: the source's id, a colon and the thread")
	}
	return nil, BadRequest("name a task (SOURCE:THREAD) or a run")
}

// controlCall asks agentd's control socket; a non-2xx answer is its error's words.
func controlCall(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://agentd"+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	socket := controlSocket
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}}
	defer transport.CloseIdleConnections()
	res, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) {
			return errAgentdDown
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("agentd did not answer on %s in time", socket)
		}
		if cause := errors.Unwrap(err); cause != nil {
			err = cause
		}
		return fmt.Errorf("could not reach agentd on %s: %v", socket, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, taskAnswerMax+1))
	if err != nil {
		return fmt.Errorf("could not read agentd's answer: %w", err)
	}
	if len(data) > taskAnswerMax {
		return fmt.Errorf("agentd's answer is larger than %d bytes", taskAnswerMax)
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = res.Status
		}
		if res.StatusCode == http.StatusNotFound {
			return Refused("%s", e.Error)
		}
		if res.StatusCode == http.StatusBadRequest {
			return BadRequest("%s", e.Error)
		}
		return fmt.Errorf("agentd answered %s", e.Error)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errors.New("agentd's answer is not valid JSON")
	}
	return nil
}

// ReadStatus is agentd's status.json, read as root on the box (nil: none, or not readable).
func ReadStatus(p box.Paths) *box.StatusDoc {
	h, err := sys.OpenHome(p.Home, -1, -1)
	if err != nil {
		return nil
	}
	defer func() { _ = h.Close() }()
	data, err := h.ReadRegularLimit(box.AgentdStateFile(p, "status.json"), 1<<20)
	if err != nil {
		return nil
	}
	doc, err := box.ReadStatusDoc(data)
	if err != nil {
		return nil
	}
	return doc
}
