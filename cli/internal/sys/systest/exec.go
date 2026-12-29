package systest

import "sync"

// FakeExecer records the programs a command would have replaced itself with.
type FakeExecer struct {
	mu    sync.Mutex
	calls [][]string
	envs  [][]string
	Err   error // returned by every Exec when set
}

func (f *FakeExecer) Exec(path string, args []string) error { return f.ExecEnv(path, args, nil) }

func (f *FakeExecer) ExecEnv(path string, args, env []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, append([]string{path}, args...))
	f.envs = append(f.envs, append([]string(nil), env...))
	return f.Err
}

func (f *FakeExecer) Envs() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.envs...)
}

func (f *FakeExecer) Calls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.calls...)
}
