package daemon

import (
	"context"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
)

// `abox audit [-n N]`: the admin's audit trail, one line per write operation from the CLI or the web, oldest first.

// InstallAudit makes the CLI's writes write their trail line (flow.Env.Audited).
func InstallAudit(env *cli.Env) { env.AuditWrite = ops.AuditWrite }

type Trail struct {
	ops.AuditList
}

func (t Trail) Human(w io.Writer, _ *render.Renderer) {
	if len(t.Entries) == 0 {
		fmt.Fprintf(w, "the audit trail is empty (%s)\n", t.File)
		return
	}
	tbl := render.Table{}
	tbl.Row("TIME (UTC)", "VIA", "BY", "OPERATION", "OUTCOME", "DETAIL")
	for _, e := range t.Entries {
		when := strings.Replace(e.TS, "T", " ", 1)
		if len(when) > 19 {
			when = when[:19]
		}
		by := e.Actor.User
		if by == "" && e.Actor.Session != "" {
			by = "session " + e.Actor.Session
		}
		tbl.Row(when, e.Via, by, e.Op, e.Outcome, auditDetail(e))
	}
	_ = tbl.Write(w)
}

func auditDetail(e ops.AuditEntry) string {
	keys := make([]string, 0, len(e.Args))
	for k := range e.Args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", k, e.Args[k]))
	}
	if e.Detail != "" {
		parts = append(parts, e.Detail)
	}
	return strings.Join(parts, " ")
}

type auditRequest struct {
	n int
}

func auditCommand() *cli.Command {
	op := ops.Must("audit.list")
	return cli.Define(cli.Spec{
		Path:    []string{"audit"},
		Summary: "show the audit trail of changes",
		Long:    "Prints /var/log/abox/admin.jsonl's last lines, oldest first: when, from where, who, what, how it ended.",
		Examples: []string{
			"sudo abox audit -n 200",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteDecode,
		Decode: cli.DecodeAs[Trail],
	}, func(fs *flag.FlagSet, r *auditRequest) {
		fs.IntVar(&r.n, "n", ops.AuditListDefault, fmt.Sprintf("the last `N` lines (1 to %d)", ops.AuditListMax))
	}, func(ctx context.Context, e *cli.Env, r *auditRequest, _ []string) (cli.Result, error) {
		if r.n < 1 || r.n > ops.AuditListMax {
			return nil, flow.Usagef("-n takes a number of lines from 1 to %d", ops.AuditListMax)
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		res, err := ops.Do(ctx, ops.CLIDeps(ctx, e.Session, p, e.Warnf), op, ops.AuditListArgs{N: r.n})
		if err != nil {
			return nil, err
		}
		return Trail{res.(ops.AuditList)}, nil
	})
}
