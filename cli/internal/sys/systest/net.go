package systest

import (
	"context"
	"fmt"
)

// FakeNet answers Net from a script: which ports are held, and what each GET says in turn.
type FakeNet struct {
	FreeErr error
	Held    map[int]error
	Answers []FakeAnswer
	Gets    []string
	// Hellos: the first line each host:port says; an address that is not here does not answer.
	Hellos map[string]string
	// Places: where each host is.
	Places map[string]string
	n      int
}

type FakeAnswer struct {
	Status int
	Body   string
	Err    error
}

func (f *FakeNet) PortFree(port int) error {
	if err, ok := f.Held[port]; ok {
		return err
	}
	return f.FreeErr
}

func (f *FakeNet) Get(_ context.Context, rawURL string) (int, []byte, error) {
	f.Gets = append(f.Gets, rawURL)
	if len(f.Answers) == 0 {
		return 0, nil, fmt.Errorf("fake net: nothing scripted for %s", rawURL)
	}
	a := f.Answers[min(f.n, len(f.Answers)-1)]
	f.n++
	return a.Status, []byte(a.Body), a.Err
}

func (f *FakeNet) Hello(_ context.Context, addr string) (string, error) {
	if line, ok := f.Hellos[addr]; ok {
		return line, nil
	}
	return "", fmt.Errorf("fake net: nothing answers on %s", addr)
}

// Where answers Places[host].
func (f *FakeNet) Where(_ context.Context, host string) string {
	return f.Places[host]
}
