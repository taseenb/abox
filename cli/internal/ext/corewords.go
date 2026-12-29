package ext

import (
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// CoreWords: a copy of the registry's top-level words, the fallback where the command table is not linked, so an alias
// is never unchecked (TestTheCoreWordsAreTheRegistrys holds it equal).
var CoreWords = []string{"add", "admin", "ask", "audit", "auth", "backup", "commands", "config", "default", "disconnect", "docs",
	"doctor", "export", "ext", "gateway", "harness", "help", "history", "install", "journal", "list", "lock", "logs", "model",
	"pause", "people", "probe", "project", "prompts", "provider", "purge", "purge-retained", "push", "remember", "remove", "repos", "restart-owed",
	"restore", "resume", "retry", "run", "secret", "self", "session", "show", "skills", "standby", "status", "steer", "stop", "sudo-agent", "tasks", "uninstall", "update", "upgrade",
	"version", "web"}

// CoreReads: each core read a word's default or a setup's then may show, to the words of the command that prints it
// (projects.list: project list). Any other core read has no command and is refused (TestTheCoreReadsAreCommands holds
// each row to the registry).
var CoreReads = map[string][]string{
	"audit.list":       {"audit"},
	"auth.status":      {"auth", "status"},
	"catalog.models":   {"model", "list"},
	"config.read":      {"config", "show"},
	"doctor.report":    {"doctor"},
	"ext.list":         {"ext", "list"},
	"model.show":       {"model", "show"},
	"people.list":      {"people", "list"},
	"projects.list":    {"project", "list"},
	"prompts.list":     {"prompts", "list"},
	"provider.list":    {"provider", "list"},
	"repos.candidates": {"repos", "candidates"},
	"repos.host":       {"repos", "host"},
	"repos.list":       {"repos", "list"},
	"secret.list":      {"secret", "list"},
	"skills.state":     {"skills", "state"},
}

// coreEnvOverlap: the first core reserved prefix or name prefix e overlaps, "" for none: a harness prefix holding ABOX_
// would make agentd scrub its own configuration.
func coreEnvOverlap(e string) string {
	prefixes, names := box.CoreReservedEnv()
	for _, r := range append(prefixes, envReservedPrefixes...) {
		if strings.HasPrefix(e, r) || strings.HasPrefix(r, e) {
			return r
		}
	}
	for _, n := range names {
		if strings.HasPrefix(n, e) {
			return n
		}
	}
	return ""
}
