package sys

import (
	"io"
	"time"
)

// Session is the process's world as a command sees it (streams, environment, machine interfaces); a test builds one.
type Session struct {
	In  io.Reader
	Out io.Writer // human output: the framework replaces it with a terminal-safe writer
	Err io.Writer
	// TermOut and TermErr are the real streams, for handing the terminal to a child; nothing may be printed through them.
	TermOut, TermErr io.Writer

	Getenv func(string) string
	Now    func() time.Time

	FS       FS
	Runner   Runner
	Prompt   Prompter
	Net      Net
	HTTP     HTTP
	Releases Releases
	Exec     Execer
	PeerUnit func(in io.Reader) (string, error)
}
