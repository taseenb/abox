package repoflow_test

import (
	"context"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// The verbs write through the operations (planned); these tests write the admin's file through the same edits.

func edited[T any](ctx context.Context, e *flow.Env, fn func(doc any, file string) (T, error)) (T, error) {
	var out T
	_, a, err := repoflow.Start(ctx, e, "no admin configuration at FILE. Run the installer first")
	if err != nil {
		return out, err
	}
	_, err = repoflow.EditAdmin(ctx, e, a, func(doc any) (err error) {
		out, err = fn(doc, a.File)
		return err
	})
	return out, err
}

func addProject(ctx context.Context, e *flow.Env, p repoflow.NewProject) (*repoflow.ProjectAdded, error) {
	return edited(ctx, e, func(doc any, file string) (*repoflow.ProjectAdded, error) { return repoflow.WithProject(doc, p, file) })
}

func setProject(ctx context.Context, e *flow.Env, name string, f box.ProjectFields) (*repoflow.ProjectSet, error) {
	return edited(ctx, e, func(doc any, file string) (*repoflow.ProjectSet, error) {
		return repoflow.WithProjectFields(doc, name, f, file)
	})
}

func removeProject(ctx context.Context, e *flow.Env, name string) (bool, error) {
	return edited(ctx, e, func(doc any, file string) (bool, error) { return true, repoflow.WithoutProject(doc, name, file) })
}

func removeRepo(ctx context.Context, e *flow.Env, slug string) (bool, error) {
	return edited(ctx, e, func(doc any, file string) (bool, error) { return true, repoflow.Without(doc, slug, file) })
}
