package box

// ProjectReservedWords: the words a project's name may not be, each with the reason Validate gives. abox's command
// words (ext.CoreWords, which box cannot import, and project) and the harness alias verbs (harnesscmd's aliasVerbs), so
// `abox NAME` and `abox WORD NAME` keep one meaning; harnesscmd's test holds both lists in.
var ProjectReservedWords = reservedWords(
	[]string{"add", "admin", "ask", "audit", "auth", "backup", "commands", "config", "default", "disconnect", "docs",
		"doctor", "export", "ext", "gateway", "harness", "help", "history", "install", "journal", "list", "lock", "logs",
		"model", "pause", "people", "probe", "project", "prompts", "provider", "purge", "purge-retained", "push", "remember", "remove", "repos",
		"restart-owed", "restore", "resume", "retry", "run", "secret", "self", "session", "show", "skills", "standby", "status", "steer", "stop",
		"sudo-agent", "tasks", "uninstall", "update", "upgrade", "version", "web"},
	[]string{"login", "logout", "status", "files", "list", "new", "edit", "remove"})

const (
	ProjectCommandWord = "is an abox command word"
	ProjectAliasVerb   = "is a harness alias verb"
)

func reservedWords(commands, verbs []string) map[string]string {
	out := map[string]string{}
	for _, w := range verbs {
		out[w] = ProjectAliasVerb
	}
	for _, w := range commands {
		out[w] = ProjectCommandWord
	}
	return out
}
