package ext

import (
	"maps"

	"github.com/taseenb/abox/cli/internal/box"
)

// The harness key's schema rules and text, merged into schemaRules and schemaText.

func init() {
	maps.Copy(schemaRules, map[string]schemaRule{
		"harness":                                     {keys: idPattern},
		"provides.NAME.reserved_home[]":               {pattern: harnessHomePattern},
		"provides.NAME.env_prefixes[]":                {pattern: harnessEnvPrefixPattern},
		"provides.NAME.alias":                         {pattern: aliasPattern},
		"provides.NAME.subscription.provider":         {pattern: providerIDPattern},
		"provides.NAME.subscription.signin.ends_at":   {pattern: signinField},
		"provides.NAME.admin.dir":                     {pattern: idPattern},
		"provides.NAME.admin.kinds":                   {keys: adminKindPattern},
		"provides.NAME.session.tui.env[]":             {pattern: sessionEnvPattern},
		"provides.NAME.session.server.env[]":          {pattern: sessionEnvPattern},
		"provides.NAME.session.bind":                  {pattern: sessionBindPattern},
		"provides.NAME.session.key":                   {pattern: providerIDPattern},
		"provides.NAME.session.prefs[].max":           {bounds: &[2]int{1, SessionPrefMax}},
		"provides.NAME.session.cost.server.path":      {pattern: costPathPattern},
		"provides.NAME.session.cost.server.user":      {pattern: idPattern},
		"provides.NAME.session.cost.server.at[]":      {pattern: costWordPattern},
		"provides.NAME.session.cost.home_json.at[]":   {pattern: costWordPattern},
		"harness.NAME.plugins[].name":                 {pattern: box.PieceName},
		"harness.NAME.plugins[].url":                  {pattern: downloadPattern},
		"harness.NAME.plugins[].sha256":               {pattern: sha256Pattern},
		"harness.NAME.plugins[].dir":                  {pattern: namespacePattern},
		"harness.NAME.plugins[].entry":                {pattern: pluginEntryPattern},
		"harness.NAME.plugins[].config.trees":         {pattern: jsonKeyPattern},
		"harness.NAME.plugins[].config.folders.key":   {pattern: jsonKeyPattern},
		"harness.NAME.plugins[].config.folders.name":  {pattern: folderNamePattern},
		"harness.NAME.plugins[].config.source":        {pattern: pluginSourcePat},
		"harness.NAME.plugins[].config.target":        {pattern: namespacePattern},
		"harness.NAME.plugins[].hooks":                {keys: hookEventPattern},
		"harness.NAME.plugins[].hooks.NAME[].run":     {pattern: pluginEntryPattern},
		"harness.NAME.plugins[].hooks.NAME[].timeout": {bounds: &[2]int{1, PluginHookTimeoutMax}},
		"harness.NAME.plugins[].mcp_servers":          {keys: mcpNamePattern},
		"harness.NAME.plugins[].mcp_servers.NAME.run": {pattern: pluginEntryPattern},
		"harness.NAME.plugins[].mcp_servers.NAME.env": {keys: envPattern},
	})
	maps.Copy(schemaText, map[string]string{
		"harness": "What the extension gives each harness, by the harness's id: an id that is not one of the " +
			"release's harnesses is refused. The extension's skills for the box's agents need no key: each " +
			"skills/NAME/SKILL.md in the extension's folder (with its folder) is one. NAME is the skill's name in its front " +
			"matter (words of lowercase letters and digits joined by single dashes, 64 at most), never one of abox's own; its " +
			"description says when to use it (1024 characters at most). An outside extension's skills hold nothing that looks " +
			"like a credential.",
		"harness.NAME": "One harness's block.",
		"provides.NAME.reserved_home": "A harness's (agent-harness@1, a trusted extension's): paths in the agents' home " +
			"it keeps (~/REL): no extension declares anything in them.",
		"provides.NAME.env_prefixes": "A harness's: variable prefixes it reads (MYHARNESS_): no other extension's " +
			"agents.env name, no provider's variable and no repository value starts with one, but a key variable (a " +
			"provider's own ID_API_KEY, a repository's PREFIX_API_KEY). A repo host's (repo-host@1): its credential's " +
			"variable prefixes (MYHOST_): no provider's variable and no repository value starts with one, with no " +
			"exception, and agentd's runs never carry one. Neither overlaps the core's reserved names.",
		"provides.NAME.skills_link": "A harness's: where abox links the box's skills store in the agents' home for it " +
			"(REL, e.g. .myharness/skills).",
		"provides.NAME.subscription": "A harness's: it can run on its provider's own subscription sign-in. Its key and " +
			"a sign-in are one at a time (abox harness login is refused while the key is sealed).",
		"provides.NAME.subscription.provider": "The provider whose sign-in it is (a provider id).",
		"provides.NAME.subscription.signin": "Where the harness keeps its sign-in's end, when it keeps one in a file: " +
			"abox harness status says the date, and the doctor warns when it has passed or the file is missing. abox " +
			"reads the file as root through the agents' home, follows no link, reads only that field and never shows it.",
		"provides.NAME.subscription.signin.file": "The sign-in's JSON file, a path in the agents' home (REL) inside " +
			"one of the harness's reserved_home paths.",
		"provides.NAME.subscription.signin.ends_at": "The dotted path of keys in that file to the sign-in's end, a " +
			"number of milliseconds since the epoch (such as account.ends_at).",
		"provides.NAME.auth": "A harness's sign-in: abox harness login|logout and abox WORD status (the sign-in's status) " +
			"run these argvs as the agents, on the user's terminal, with a clean environment; status's output is always masked.",
		"provides.NAME.auth.login":  "The sign-in's argv; its first word a file in the extension's folder (REL).",
		"provides.NAME.auth.logout": "The sign-out's argv; its first word a file in the extension's folder (REL).",
		"provides.NAME.auth.status": "The status's argv; its first word a file in the extension's folder (REL).",
		"provides.NAME.alias": "A harness's command word (myharness): abox WORD login|logout is abox harness " +
			"login|logout ID, abox WORD status shows its sign-in, and abox WORD files is abox harness files --harness ID, while " +
			"the box holds the harness. A trusted extension's only, never one of abox's commands.",
		"provides.NAME.admin": "A harness's admin tree: the admin's own files for it, kept in ~/.abox/DIR, deployed by " +
			"sudo abox config sync to /etc/abox/DIR-admin, edited with abox harness files list|new|edit|remove. A piece is the file " +
			"KINDs/NAME<ext> (agents/NAME.md), or a kind is one file at the tree's root (config.json); abox harness files " +
			"new starts a piece from the extension's skeletons/KIND<ext> ({{name}} filled), edit starts a single file's from " +
			"skeletons/FILE. The harness's render checks the tree (its problems refuse it) and, asked with the tree, answers " +
			"its own pieces for the listing, its reserved names and its hints.",
		"provides.NAME.admin.dir": "The tree's folder name (myharness): ~/.abox/DIR and /etc/abox/DIR-admin.",
		"provides.NAME.admin.kinds": "Each kind of piece and its value: its file extensions with their dots (\"agent\": " +
			"\".md\"; \"plugin\": \".js .ts\", either, the first the skeleton's; remove deletes each), or a single file's name " +
			"(\"config\": \"config.json\").",
		"provides.NAME.session": "A harness's part of the person's session (abox WORD [REPO|PROJECT]). The " +
			"core keeps the rest: the picker, the prepare, the sandbox, systemd-run --pty as the person, the server's life " +
			"and its port check, the audit and the two cost readers. A trusted extension's only.",
		"provides.NAME.session.tui": "The terminal program, run as the person in the session's folder (systemd-run " +
			"--pty), with the person's arguments after it.",
		"provides.NAME.session.tui.run": "A file in the extension's folder (REL) or its packages' (/opt/abox/ID/REL).",
		"provides.NAME.session.tui.name": "The program as the person knows it, which the session verb's help and its " +
			"exit name; the manifest's name when absent.",
		"provides.NAME.session.tui.folder_arg": "The folder is also its last argument, after the person's.",
		"provides.NAME.session.tui.env": "Its variables (NAME=VALUE, in order, after the core's): each NAME under the " +
			"harness's env_prefixes; a VALUE may hold {{config_dir}} (the harness's config folder, /etc/abox/ID) and {{home}} (the " +
			"person's home).",
		"provides.NAME.session.server": "The person's own server, which the TUI attaches to: abox runs it as " +
			"abox-dev-ID.service on its own port, checks the port's owner, and writes its password in /run/abox/dev-ID " +
			"(loaded by the server and the TUI). It is restarted when a file it reads is newer than its start, unless " +
			"another session is attached.",
		"provides.NAME.session.server.run": "A file in the extension's folder (REL) or its packages' (/opt/abox/ID/REL).",
		"provides.NAME.session.server.binary": "The harness's program, a file in its packages' (/opt/abox/ID/REL): a " +
			"newer one restarts the server.",
		"provides.NAME.session.server.reads": "Files of the harness's session folder (/etc/abox/ID/session) the " +
			"server reads at start (REL): a newer one restarts it.",
		"provides.NAME.session.server.keys": "It loads the deployed configuration's sealed provider keys.",
		"provides.NAME.session.server.env":  "Its variables (NAME=VALUE, in order, after the core's), as tui.env's.",
		"provides.NAME.session.bind": "/etc/NAME, one folder outside abox's own: the harness's session folder " +
			"(/etc/abox/ID/session) is bound there read-only for the TUI; uninstall removes it when it is empty.",
		"provides.NAME.session.key": "The subscription's provider: the TUI loads its sealed key when the box holds " +
			"it; otherwise the session runs on the harness's own sign-in.",
		"provides.NAME.session.prefs": "The person's files the client carries to the box before the session (from " +
			"its own home, when they differ from what was sent last).",
		"provides.NAME.session.prefs[]":      "One file.",
		"provides.NAME.session.prefs[].path": "Its path in the person's home (REL).",
		"provides.NAME.session.prefs[].max":  "Its size limit in bytes (64 KiB at most): a larger file stays behind, with a warning.",
		"provides.NAME.session.prefs[].json": "It must be valid JSON.",
		"provides.NAME.session.cost":         "Where the session's cost is read: give server or home_json.",
		"provides.NAME.session.cost.server": "The server's stats, asked for the session's time (from and to, in " +
			"milliseconds) with the server's password.",
		"provides.NAME.session.cost.server.path": "The stats' path on the server (/PATH, a fixed query allowed).",
		"provides.NAME.session.cost.server.user": "The basic auth user the server takes with its password.",
		"provides.NAME.session.cost.server.at":   "The cost's place in the answer, key by key.",
		"provides.NAME.session.cost.home_json": "A JSON file in the person's home that the harness writes: the cost is " +
			"known when the object holding it changed during the session.",
		"provides.NAME.session.cost.home_json.file": "Its path in the person's home (REL).",
		"provides.NAME.session.cost.home_json.at": "The cost's place in it, key by key; {folder} is the session's " +
			"folder.",
		"harness.NAME.plugins": "The harness's plugins, each a pinned npm tarball with no dependencies " +
			"(elevated: the harness runs it as the agents, with what it holds, the model providers' keys included). Once its files are in place abox fetches it (kept in " +
			"the extension's cache), checks its sha256, unpacks its package/ as the agents (no link, absolute path or .. " +
			"taken), imports its entry with the box's Node as the agents, then swaps it into dir, which the harness's render then lists (its configuration " +
			"loads the folder); again only when the pin changes or the entry is gone. A removal deletes the folder and the configuration file.",
		"harness.NAME.plugins[]": "One plugin.",
		"harness.NAME.plugins[].name": "The plugin's name: the id, or <id>-NAME (lowercase letters, " +
			"digits and dashes, 64 at most); never one of abox's own.",
		"harness.NAME.plugins[].url":    "The tarball's https URL (an npm registry's .tgz).",
		"harness.NAME.plugins[].sha256": "The tarball's SHA-256 (64 lowercase hex digits): the box refuses another file.",
		"harness.NAME.plugins[].dir": "Where its package goes: a folder in the extension's own folder of the agents' home, " +
			"~/.<id>/NAME (~/.<id> is the extension's, 0700, the agents'). abox replaces it whole: nothing else the " +
			"extension declares is in it.",
		"harness.NAME.plugins[].entry":  "The package's file abox imports as the agents to check it (index.js, the one the harness loads), a .js or .mjs file, relative to dir.",
		"harness.NAME.plugins[].config": "The plugin's configuration file, abox's: written at every apply (0600, the agents').",
		"harness.NAME.plugins[].config.source": "A JSON object in the extension's folder (NAME.json); each string's " +
			"{{options.NAME}} is filled. Give content or source.",
		"harness.NAME.plugins[].config.content": "The configuration in the manifest, a JSON object; each string's " +
			"{{options.NAME}} is filled. Give content or source.",
		"harness.NAME.plugins[].config.target": "Where the file goes: in ~/.<id>/, beside the plugin's folder.",
		"harness.NAME.plugins[].config.trees": "A key set to the trees of the box's enabled repositories (a list of paths), " +
			"replacing the source's.",
		"harness.NAME.plugins[].config.folders": "The project folders and their names, for a plugin that maps a folder " +
			"to a name: each project slot's root and each member's folder in it. Without a project the key is left out.",
		"harness.NAME.plugins[].config.folders.key": "The key set to a map from each project folder (an absolute " +
			"path) to a name.",
		"harness.NAME.plugins[].config.folders.name": "The name's form. {name} is project.NAME for a slot's root and " +
			"the folder name of the member's clone for a member's folder, so a member keeps its repository's name.",
		"harness.NAME.plugins[].hooks": "Its hooks, for a harness that runs a plugin as commands: by event " +
			"(SessionStart, UserPromptSubmit, Stop), the commands the harness runs as the agents. Its render places them " +
			"in the configuration it owns, never a repository's.",
		"harness.NAME.plugins[].hooks.NAME[]":         "One command: the box's Node runs the package's script.",
		"harness.NAME.plugins[].hooks.NAME[].run":     "The script, a .js or .mjs file relative to dir.",
		"harness.NAME.plugins[].hooks.NAME[].timeout": "Its timeout in seconds (the harness's default when left out).",
		"harness.NAME.plugins[].mcp_servers": "Its MCP servers (stdio), by name, for a harness that runs a plugin as " +
			"commands: the box's Node runs each script as the agents; the harness allows the server's tools.",
		"harness.NAME.plugins[].mcp_servers.NAME":     "One MCP server.",
		"harness.NAME.plugins[].mcp_servers.NAME.run": "The script, a .js or .mjs file relative to dir.",
		"harness.NAME.plugins[].mcp_servers.NAME.env": "Its environment: plain values by variable name.",
	})
}
