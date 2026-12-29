package ops

import (
	"context"
	"net/http"
	"net/url"
)

// task.decisions reads a task's decision log (the socket's GET /tasks/KEY/decisions): the questions its
// rounds asked and the answers, masked as agentd stored them, the open round and the changes waiting for a yes or no.

func init() {
	register(&Op{Name: "task.decisions", Root: true, Timeout: taskTimeout, Decode: strict[TaskShowArgs], Run: typed(taskDecisions)})
}

// Decision is one entry of a task's log: Answer is empty while it is open; Was is a revised answer's earlier one.
type Decision struct {
	N           int      `json:"n"`
	Round       int      `json:"round"`
	By          string   `json:"by"`
	Topic       string   `json:"topic"`
	Question    string   `json:"question"`
	Recommended string   `json:"recommended"`
	Options     []string `json:"options,omitempty"`
	Answer      *string  `json:"answer,omitempty"`
	How         string   `json:"how,omitempty"`
	Person      string   `json:"person,omitempty"`
	At          string   `json:"at,omitempty"`
	Was         string   `json:"was,omitempty"`
}

// DecisionRound is the open round: its number, its open questions and who asked.
type DecisionRound struct {
	N    int    `json:"n"`
	Open []int  `json:"open"`
	By   string `json:"by,omitempty"`
}

// DecisionChange is a change to an answer that waits for a person's yes or no.
type DecisionChange struct {
	N   int    `json:"n"`
	Now string `json:"now"`
}

// TaskDecisions is task.decisions' answer: the log, oldest first.
type TaskDecisions struct {
	Decisions []Decision       `json:"decisions"`
	Round     *DecisionRound   `json:"round,omitempty"`
	Confirm   []DecisionChange `json:"confirm,omitempty"`
}

func taskDecisions(ctx context.Context, _ Deps, a TaskShowArgs) (TaskDecisions, error) {
	if !taskKey.MatchString(a.Task) {
		return TaskDecisions{}, BadRequest("TASK is SOURCE:THREAD: the source's id, a colon and the thread")
	}
	var out TaskDecisions
	if err := controlCall(ctx, http.MethodGet, "/tasks/"+url.PathEscape(a.Task)+"/decisions", nil, &out); err != nil {
		return TaskDecisions{}, err
	}
	if out.Decisions == nil {
		out.Decisions = []Decision{}
	}
	return out, nil
}
