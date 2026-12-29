package sys

import "io"

// Detailed is a command's standard output when it shows steps instead of its long lines (cli.Env.Quiet): what is
// written to it goes to out; a long line (an info helper's: apply.Box.Info and the like) goes to DetailsOf it, details.
// A copied Session keeps it; an Out replaced (a discard, a log's tee) drops it, the long lines going with the rest.
func Detailed(out, details io.Writer) io.Writer { return detailed{out: out, details: details} }

type detailed struct{ out, details io.Writer }

func (d detailed) Write(p []byte) (int, error) { return d.out.Write(p) }

// Flush flushes the output (a terminal-safe writer holds a partial line until then).
func (d detailed) Flush() error {
	if f, ok := d.out.(interface{ Flush() error }); ok {
		return f.Flush()
	}
	return nil
}

// DetailsOf is where a long line meant for w goes: w's details when w is Detailed, else w itself.
func DetailsOf(w io.Writer) io.Writer {
	if d, ok := w.(detailed); ok {
		return d.details
	}
	return w
}
