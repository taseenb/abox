package extsetup

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// handoff asks the step's args in one form (an empty one left out; a secret never, the web's form asks it), then opens
// the box's web UI on the op's form with them filled, through the driver (`abox -b BOX web --detach --open PATH` from a
// client); where the driver does not (the box itself) it names that command. The op runs only when the person
// sends the form in the browser; the flow waits for Enter.
func (f *Flow) handoff(ctx context.Context, c ext.SetupChoice, st ext.SetupStep) error {
	o := f.View.op(st.Handoff)
	if o == nil {
		return fmt.Errorf("the box's extension %s has no operation %s. Run %sext ops %s to see them", f.View.ID, st.Handoff, f.D.Hint(), f.View.ID)
	}
	name := ext.OpName(f.View.ID, st.Handoff)
	args, err := f.askHandoff(ctx, o, st, name)
	if err != nil {
		return err
	}
	path, label := OpFormPath(name, args), render.Line(c.Label)
	opened, err := f.D.Browse(ctx, path)
	switch {
	case err != nil:
		return fmt.Errorf("could not open the box's web UI (%v). Run %sweb --open %s", err, f.D.Hint(), render.ShellWord(path))
	case opened:
		fmt.Fprintf(f.Out, "%s continues in your browser. The form is open in the box's web UI, with your answers filled in. "+
			"Check them and press Continue in the browser there.\n", label)
	default:
		fmt.Fprintf(f.Out, "%s continues in a browser, in the box's web UI. This command prints the ssh tunnel to run on your "+
			"computer and a login link that opens the form, with your answers filled in:\n  %sweb --open %s\n", label, f.D.Hint(), render.ShellWord(path))
	}
	return f.D.Wait(ctx, "Press Enter once it is done in the browser")
}

// askHandoff: the step's fixed args and its asked ones, each checked as the op step checks it; an empty one, a clear
// yes or no and a secret are left out.
func (f *Flow) askHandoff(ctx context.Context, o *Op, st ext.SetupStep, name string) (map[string]string, error) {
	type asked struct {
		name, text string
		yes        bool
	}
	var answers []*asked
	var fields []ui.Field
	for _, n := range st.Ask {
		spec := o.Specs[n]
		if spec.Type == "secret" {
			continue
		}
		a := &asked{name: n}
		answers = append(answers, a)
		fields = append(fields, plainField(n, spec, &a.text, &a.yes, true))
	}
	if len(fields) > 0 {
		if err := f.D.Form(ctx, name, fields...); err != nil {
			return nil, err
		}
	}
	args := map[string]string{}
	for k, v := range st.Args {
		args[k] = fmt.Sprint(v)
	}
	for _, a := range answers {
		spec, text := o.Specs[a.name], strings.TrimSpace(a.text)
		switch {
		case spec.Type == "boolean":
			if a.yes {
				args[a.name] = "true"
			}
		case text != "":
			if err := Check(spec, text); err != nil {
				return nil, fmt.Errorf("%s: %v", a.name, err)
			}
			args[a.name] = text
		}
	}
	return args, nil
}

// OpFormPath: the web's form of op (ID.NAME) with args filled, `abox web --open`'s page:
// /config/extensions?op=ID.NAME&ID.NAME.ARG=VALUE… (the web checks each value as its form does).
func OpFormPath(op string, args map[string]string) string {
	q := "op=" + url.QueryEscape(op)
	for _, k := range slices.Sorted(maps.Keys(args)) {
		q += "&" + url.QueryEscape(op+"."+k) + "=" + url.QueryEscape(args[k])
	}
	return "/config/extensions?" + q
}
