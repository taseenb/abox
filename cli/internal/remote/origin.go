package remote

import "github.com/taseenb/abox/cli/internal/sys"

// Origin is a command on this machine that runs a verb on a box (cli.Env.ToBox): the options it puts before the verb's
// words (-v, --client-term, --client-box, each once) and s as the box's answer is shown in (the box's steps drawn on
// this terminal); done ends that drawing.
type Origin interface {
	ToBox(s sys.Session, verb []string, box string, tty bool) (global []string, shown sys.Session, done func())
}

// fromOrigin is req with its origin's options before the verb, and s as its origin shows the answer.
func (req Request) fromOrigin(s sys.Session) (Request, sys.Session, func()) {
	if req.From == nil || req.Program != nil {
		return req, s, func() {}
	}
	tty := req.Mode == ModeInteractive && !req.NoTerminal
	global, shown, done := req.From.ToBox(s, req.Verb, req.Box.Name, tty)
	req.Global = append(global, req.Global...)
	return req, shown, done
}
