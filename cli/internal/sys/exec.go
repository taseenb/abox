package sys

// Execer replaces the running process with another program, as `exec` does, so signals and exit codes need no relay.
type Execer interface {
	Exec(program string, args []string) error
	// ExecEnv is Exec with KEY=VALUE pairs added to the environment, never through os.Setenv.
	ExecEnv(program string, args, env []string) error
}
