package box

// DefaultRepo is the entry `repos add` and the installer write: slug, base, setup and the defaults, in this key order.
func DefaultRepo(slug, base string, setup []string) *Object {
	commands := make([]any, 0, len(setup))
	for _, c := range setup {
		commands = append(commands, c)
	}
	r := NewObject()
	r.Set("slug", slug)
	r.Set("base", base)
	r.Set("setup", commands)
	r.Set("test", []any{})
	r.Set("timeout_min", 60)
	r.Set("enabled", true)
	return r
}

func SetRepoTest(r *Object, test []string) {
	commands := make([]any, 0, len(test))
	for _, c := range test {
		commands = append(commands, c)
	}
	r.Set("test", commands)
}
