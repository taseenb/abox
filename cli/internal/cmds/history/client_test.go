package history

import (
	"bytes"
	"context"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
)

// From a client, a filter with no run says the box's line, built from the client's own flags; no filter, or runs, is
// the box's answer as it came.
func TestAClientsEmptyFilterSaysTheBoxsLine(t *testing.T) {
	for _, c := range []struct {
		args []string
		runs []box.RunSummary
		want string
	}{
		{[]string{"--project", "shop"}, nil, "no runs of the project shop in ~/.local/state/abox/runs.jsonl\n"},
		{[]string{"-n", "5", "--repo=acme/web"}, nil, "no runs of acme/web in ~/.local/state/abox/runs.jsonl\n"},
		{[]string{"-repo", "acme/web", "--", "--project", "x"}, nil, "no runs of acme/web in ~/.local/state/abox/runs.jsonl\n"},
		{nil, nil, "no runs recorded\n"},
	} {
		send := func([]string) (cli.Result, error) { return History{Runs: c.runs}, nil }
		res, err := clientRun(context.Background(), nil, "lab", c.args, send)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		res.(History).Human(&out, nil)
		if out.String() != c.want {
			t.Errorf("%q: %q, want %q", c.args, out.String(), c.want)
		}
	}
}
