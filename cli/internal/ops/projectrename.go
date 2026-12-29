package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// A project's rename: the configuration's name changes, planned as every project edit is; agentd's thread
// records follow through the renames file (box.ProjectRenamesFile), which agentd reads at its reload: a record that
// names a project no longer configured follows the renames to its name now, so a later comment on its thread finds its
// project. Runs and the ledger keep the name they had. Refused while a run of the project is in flight.

func init() {
	register(&Op{Name: "projects.rename", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
		Decode: strict[ProjectRenameArgs], Run: typed(projectsRename), AuditArgs: projectRenameAudit})
}

type ProjectRenameArgs struct {
	Name   string `json:"name"`
	New    string `json:"new"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
}

// renamesKept: the renames the file keeps, the newest.
const renamesKept = 100

func projectsRename(ctx context.Context, d Deps, args ProjectRenameArgs) (any, error) {
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	if run, err := runOfProject(d, args.Name); err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	} else if run != "" {
		return nil, Refused("A run of %s is in flight. Wait for it, or run sudo abox stop %s.", args.Name, run)
	}
	renames, err := box.ReadProjectRenames(d.S.FS.ReadFile, d.P)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	return planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		if err := repoflow.WithProjectRenamed(doc, args.Name, args.New, renames, repoflow.ExtensionWords(d.S.FS.ReadFile, d.P), a.File); err != nil {
			return err
		}
		if args.Step != StepApply {
			return nil
		}
		// before the apply reloads agentd; an apply that fails after leaves a rename of a name still configured,
		// which agentd never follows
		return noteRename(d, args.Name, args.New)
	}))
}

// ProjectRename is one line of the renames file.
type ProjectRename = box.ProjectRename

// noteRename appends from -> to to the renames file (root's, readable by agentd), keeping the newest renamesKept.
func noteRename(d Deps, from, to string) error {
	file := box.ProjectRenamesFile(d.P)
	var doc struct {
		Renames []ProjectRename `json:"renames"`
	}
	data, err := d.S.FS.ReadFile(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("could not read %s: %w", file, err)
	default:
		_ = json.Unmarshal(data, &doc) // a file that does not parse starts again
	}
	doc.Renames = append(doc.Renames, ProjectRename{From: from, To: to, At: d.S.Now().UTC().Format(time.RFC3339)})
	if n := len(doc.Renames); n > renamesKept {
		doc.Renames = doc.Renames[n-renamesKept:]
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := d.S.FS.WriteFile(file, append(out, '\n'), 0o644); err != nil {
		return fmt.Errorf("could not write %s: %w", file, err)
	}
	return nil
}

// runOfProject: a run in flight of the project called name (agentd's status), "" when none.
func runOfProject(d Deps, name string) (string, error) {
	data, err := readAgentdFile(d, "status.json", statusLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("could not read agentd's status: %w", err)
	}
	var doc struct {
		Runs []struct {
			RunID   string `json:"run_id"`
			Project string `json:"project"`
		} `json:"runs"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return "", errors.New("could not read agentd's status because it is not valid JSON")
	}
	for _, r := range doc.Runs {
		if r.Project == name {
			return r.RunID, nil
		}
	}
	return "", nil
}

// movesHeld refuses a move whose repository a run of its project holds (a project's run claims its members).
func movesHeld(d Deps, moves []repoflow.Move) error {
	for _, m := range moves {
		run, err := runOfProject(d, m.From)
		if err != nil {
			return &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
		}
		if run != "" {
			return Refused("A run of %s is working on %s. Wait for it, or run sudo abox stop %s.", m.From, m.Repo, run)
		}
	}
	return nil
}

// projectRenameAudit names the project and its new name, each when it is a plain word.
func projectRenameAudit(args any) map[string]any {
	a, ok := args.(ProjectRenameArgs)
	if !ok {
		return nil
	}
	out := map[string]any{}
	if auditWord.MatchString(a.Name) {
		out["name"] = a.Name
	}
	if auditWord.MatchString(a.New) {
		out["new"] = a.New
	}
	if a.Step == StepPlan || a.Step == StepApply {
		out["step"] = a.Step
	}
	return out
}
