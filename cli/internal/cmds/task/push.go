package task

import (
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
)

// writePush: the change that waits for a person's approval before its push: its security-sensitive files per
// repository, the note when the box's credential cannot push them, and what approves it.
func writePush(w io.Writer, key string, p *ops.TaskPush) {
	if p == nil {
		return
	}
	fmt.Fprintln(w, "\n  Its change touches security-sensitive files. Approve it before abox pushes it.")
	for _, f := range p.Files {
		fmt.Fprintf(w, "  %s\n", render.Line(f.Repo))
		for _, path := range f.Paths {
			fmt.Fprintf(w, "  - %s\n", render.Line(path))
		}
		if f.More > 0 {
			fmt.Fprintf(w, "  - and %d more\n", f.More)
		}
	}
	if p.Note != "" {
		fmt.Fprintf(w, "  %s\n", render.Line(p.Note))
	}
	fmt.Fprintln(w, "  A changed CI file can run as soon as abox pushes it, with the repository's secrets.")
	fmt.Fprintf(w, "  To approve: sudo abox tasks go %s --change %s\n", render.Line(key), render.Line(p.ID))
}
