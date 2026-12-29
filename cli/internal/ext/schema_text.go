package ext

// schemaText: the manifest schema's description of each key, by schemaRules' paths (schema.go); the site's
// manifest page and the developer skill's reference are generated from it.
var schemaText = map[string]string{
	"$schema": "The schema this file follows, for editors (\"./extension.schema.json\"). abox ignores it.",
	"id": "The extension's id: lowercase letters, digits and dashes, 2-32 characters, a letter first. It is the " +
		"extension's folder's name, and its namespace: its units are abox-<id> or abox-<id>-NAME, its credentials " +
		"<id>_NAME (dashes as _), its files under /etc/abox/ext/<id>/ and /opt/abox/tools/<id>/. It must not be one of " +
		"abox's own extensions' or cover abox's own names.",
	"version":     "The extension's version, MAJOR.MINOR.PATCH (1.0.0). An update offers a different version.",
	"name":        "The extension's name, as `abox ext list` shows it.",
	"description": "One sentence on what the extension gives a box.",
	"icon": "The extension's icon, which the web UI shows beside its name: the path of a file in the tree, a PNG of " +
		"exactly 256 × 256 pixels (square), at most 64 KiB, transparency allowed (icon.png). It is the one file of the " +
		"tree that is not text, so it holds its image alone: a .png file of the image's chunks only, each of the length " +
		"the PNG spec gives it, whose pixel data is exactly the image (no text, time or colour profile chunk, nothing " +
		"after its end), outside skills/, which no files[] entry installs.",
	"notice": "One line (at most 200 characters) a run's cost line adds while the extension is installed: a cost abox " +
		"cannot count (\"Memory costs are not included; check your provider.\").",
	"requires": "The ids of the extensions this one needs: adding this one adds them first, and none of them is removed " +
		"while this one is there.",
	"options": "The options the extension takes, by name (lowercase letters, digits and _, a letter first, up to 32). " +
		"The admin sets them in the box's config; a file, a variable or a unit uses one as {{options.NAME}} " +
		"({{options.NAME.KEY}} for an object's key).",
	"option": "One option: its type, a description, and a default or a list of values. An object option lists its own " +
		"properties, each an option.",
	"option.type":        "string, boolean, number or object.",
	"option.enum":        "The values the option takes (a scalar option only).",
	"option.default":     "The value when the admin sets none (not for an object: its properties have their own).",
	"option.description": "What the option does, as the box's config shows it.",
	"option.format": "Narrows a scalar: provider-id (lower-case letters, digits, . and -), http-url (an http or https URL " +
		"without a user and password), non-empty (a string), port (an integer 1-65535).",
	"option.properties": "An object option's properties, by name, each an option.",
	"option.required":   "The properties an object option must be given with.",
	"packages": "The Debian packages and pinned npm tarballs the extension installs, before its services start: abox " +
		"installs them and removes the ones no one else needs.",
	"packages.npm": "Pinned npm tarballs, each fetched from the npm registry, its sha512 integrity checked, and its " +
		"package/ folder unpacked (root's, read-only to the rest) into to; again only when the pin changes.",
	"packages.npm[]":         "One tarball.",
	"packages.npm[].name":    "The npm package's name (@scope/name); {target} in it is the box's target (linux-x64, linux-arm64) when the integrity is per target.",
	"packages.npm[].version": "The pinned version (MAJOR.MINOR.PATCH).",
	"packages.npm[].integrity": "The tarball's npm integrity (sha512-BASE64), under any for every box or under each " +
		"target (linux-x64, linux-arm64): the box refuses another file, and a box whose target has none.",
	"packages.npm[].to": "Where its package/ folder goes: /opt/abox/<id>/ or a folder below it.",
	"packages.apt": "The apt packages' names. A package another extension or abox itself installed stays when this " +
		"extension goes.",
	"packages.apt_repository": "The apt repository the packages come from (root-equivalent: its packages' scripts run " +
		"as root, now and at every upgrade). abox writes " +
		"its key (checked against key_sha256) to /etc/apt/keyrings/<id>.gpg (a key URL ending in .gpg: a binary keyring) or <id>.asc (any other: ASCII-armoured) and its source to " +
		"/etc/apt/sources.list.d/<id>.list only when one of the packages is missing; files already there are adopted " +
		"and kept. The removal deletes what abox wrote.",
	"packages.apt_repository.url": "The repository's https URL; {{os.id}} and {{os.codename}} fill it " +
		"(https://download.docker.com/linux/{{os.id}}).",
	"packages.apt_repository.key": "The https URL of the repository's signing key (binary when the URL ends in .gpg, else ASCII-armoured); {{os.id}} and " +
		"{{os.codename}} fill it.",
	"packages.apt_repository.key_sha256": "The key's SHA-256 (64 lowercase hex digits): the box refuses another key.",
	"packages.apt_repository.suite":      "The suite: a name (stable) or {{os.codename}} (the box's VERSION_CODENAME).",
	"packages.apt_repository.components": "The components (stable, main).",
	"packages.apt_repository.distros": "The os-release IDs the repository has packages for (ubuntu, debian); another " +
		"box is refused with the repository named.",
	"packages.conflicts": "Packages that stop the install while they are on the box, each with why (checked before " +
		"anything is installed).",
	"packages.conflicts[]":         "One conflicting package.",
	"packages.conflicts[].package": "The package's name.",
	"packages.conflicts[].why":     "What the admin is told: why it conflicts and what to do.",
	"packages.units": "Units one of the packages ships (docker.service; never abox-*), enabled and started after the " +
		"packages when they are not active (elevated: a packaged unit runs as its package says).",
	"files": "The files the extension places, each from the manifest (content), its folder (source) or a pinned download (url and sha256), " +
		"written as root.",
	"files[]": "One file the extension places.",
	"files[].source": "The file's path in the extension's folder (for a large file). Give one of content, source and url. " +
		"A source with render set has its {{…}} placeholders filled.",
	"files[].content": "The file's text in the manifest: a string as it is, or any other JSON value, written as JSON " +
		"indented by two spaces with a final newline. Give one of content, source and url. With render set, its {{…}} " +
		"placeholders are filled.",
	"files[].url": "A pinned download: one https URL for each architecture (amd64 and arm64). Give it with sha256, " +
		"never with source; a download is not rendered and goes under a root directory, never ~/.",
	"files[].sha256": "The download's SHA-256 for each architecture (64 lowercase hex digits): the box refuses another " +
		"file.",
	"files[].target": "Where the file goes: under /etc/abox/ext/<id>/ or /opt/abox/tools/<id>/ (as root), or in the " +
		"agents' home (~/…, theirs), outside the paths abox writes itself. A download with no target (and no mode) is the " +
		"extension's tool, one at most: placed at /opt/abox/tools/<id>/PINS/<id>, mode 0755, PINS the first 12 hex digits " +
		"of the sha256 of its pins, its folder first on the agents' PATH.",
	"files[].mode": "The file's mode, four octal digits with 0 first (0644, 0755, 0600); no write for others, no setuid. " +
		"Every file but the tool gives it.",
	"files[].render": "Fill the file's placeholders: {{options.NAME}}, {{agents.home}}, {{agents.uid}}.",
	"credentials": "The secrets the extension owns, by name: <id>_NAME (the id's dashes as _), lowercase letters, digits " +
		"and _, sealed in abox's credential store; the agents never see them. A system service (its own account's or " +
		"root's) reads the ones its services.NAME.credentials names.",
	"credentials.NAME": "One credential: generated by abox (generate) or supplied by the admin (supplied), one of the two.",
	"credentials.NAME.generate": "hex32: abox generates 32 random bytes once, as 64 hex characters, when the credential is not " +
		"sealed (sudo abox auth set NAME seals a value of the admin's instead).",
	"credentials.NAME.supplied": "true: abox never generates it; the admin seals its value (sudo abox auth set NAME). A " +
		"service loads it only once it is sealed, and starts without it before (it says what is missing); sealing it " +
		"restarts the service. It survives `ext remove` and goes with `ext purge`.",
	"credentials.NAME.unless_data": "A path at or below one of the extension's root data folders that holds the data " +
		"the credential was made for (a database's folder): while the credential is not sealed and the path holds " +
		"data, abox generates none and the apply fails, naming sudo abox auth set NAME --secret-file FILE.",
	"credentials.NAME.keep_with_data": "The credential survives `ext remove` with the data and goes with `ext purge` " +
		"(the password of a database that is kept).",
	"models": "The models the extension runs on, by name (lowercase letters and _, a letter first, 32 at most), each " +
		"the admin's own choice or else one of the harness's models, on an API the extension speaks (elevated: a provider " +
		"key). An install or update whose model does not resolve, or whose provider's key is not sealed, is refused; " +
		"the doctor warns when an installed extension's model no longer resolves. The data hooks get them as " +
		"ABOX_EXT_MODELS (a JSON object, NAME: {api, provider, model, base_url, reasoning, credential}; never a key).",
	"models.NAME": "One model.",
	"models.NAME.option": "The extension's object option that holds the admin's own choice: its properties provider " +
		"(format provider-id) and model, both required, and base_url and reasoning, optional (strings). Set, it is the " +
		"model, its base_url replacing the provider's endpoint. Not set: the harness's small model, then its model, the " +
		"first whose provider speaks one of apis (a #variant is the harness's: the extension gets the base model).",
	"models.NAME.apis": "The APIs the extension speaks, words the harness's catalog names its providers' APIs by: openai " +
		"is a custom provider's settings.baseURL, or an OpenAI-compatible catalog provider; another word a provider's native API.",
	"services.NAME.models": "The extension's models the service runs on (a system service only): it loads each one's " +
		"provider key at $CREDENTIALS_DIRECTORY/<credential> (provider_<id>), and its run and env take " +
		"{{models.NAME.api}}, {{models.NAME.provider}} (the provider's id), {{models.NAME.model}} (the model's id at " +
		"its provider), {{models.NAME.base_url}} and " +
		"{{models.NAME.reasoning}} (\"\" when it has none) and {{models.NAME.credential}} (the key's name).",
	"services": "The extension's services, by name (lowercase letters, digits and -, a letter first, 24 at most): abox " +
		"writes each one's systemd units from the declaration, a system service with abox's sandbox in its own text. A " +
		"system service's unit is abox-<id>.service when its name is the id, else abox-<id>-NAME.service; an agents' one (as agents) is <id>.service or <id>-NAME.service " +
		"in their user manager.",
	"services.NAME": "One service: its command and how it runs.",
	"services.NAME.run": "The command and its arguments, 1-64 words, no shell (ExecStart=). Without it the service runs " +
		"the entry's export services.NAME (main.ts at the folder's root) through abox's runner, or, for the " +
		"service <id> of an extension with a compose.yaml (capabilities.docker), Compose. The first word is a plain " +
		"absolute path (/usr/bin/NAME, not in abox's tree or state but /opt/abox/tools/<id>/ and /etc/abox/ext/<id>/), " +
		"{{node}} (the box's Node) or {{ext.dir}}/FILE (a file of the extension's folder). A word may hold " +
		"{{options.NAME}}, {{images.NAME}} (an image's pinned reference), {{agents.home}}, {{agents.uid}}, {{ext.dir}}, " +
		"{{node}} and the placeholders of the models it lists ({{models.NAME.FIELD}}); abox quotes " +
		"each for systemd. A docker or Compose run or create that publishes a port (-p, --publish, -P, --publish-all, " +
		"--service-ports) is refused: a port goes in compose.yaml's ports:, bound to 127.0.0.1.",
	"services.NAME.stop": "The command that stops it (ExecStop=), as run's, without the models' placeholders.",
	"services.NAME.type": "simple (the default: it runs until it is stopped), notify (it tells systemd when it is " +
		"ready) or oneshot (it runs to its end and stays active after).",
	"services.NAME.as": "The account it runs as. own (the default): an account of the extension's own, named after its " +
		"id and made by systemd (DynamicUser=), which writes only /run/<id> (0700, its own). root: root in abox's sandbox, which reads " +
		"most of the system and writes only the extension's own folders (elevated). agents: a user unit of the agents' " +
		"account, with their powers and no sandbox.",
	"services.NAME.restart": "on-failure (the default; none for a oneshot), always (not for a oneshot) or no; abox " +
		"bounds the restarts (5 in 5 minutes).",
	"services.NAME.network": "The service may reach the internet, but not the box's loopback, link-local or multicast " +
		"addresses, nor the private ranges (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10, fc00::/7): the " +
		"local network, the box's containers and the box's own address. Nothing from those addresses reaches it but " +
		"through its sockets. The box's name servers stay reachable, on every port. Without it, a network of its own " +
		"(only its own loopback). A system service only (elevated).",
	"services.NAME.delegate": "An agents' service manages its own cgroups (Delegate=yes, after dbus.socket): rootless " +
		"containers.",
	"services.NAME.env": "Variables for the service, by name (capital letters, digits and _); placeholders as in run. " +
		"Names systemd, the loader or abox reads (PATH, HOME, LD_*, CREDENTIALS_DIRECTORY, NOTIFY_SOCKET, LISTEN_*, " +
		"SYSTEMD_*, ABOX_*) are refused.",
	"services.NAME.credentials": "The extension's own credentials the service reads, each at $CREDENTIALS_DIRECTORY/NAME " +
		"(a system service only: its own account's or root's; a supplied one once it is sealed).",
	"services.NAME.timeout": "The most seconds it may take to start (TimeoutStartSec=, 0-3600; 0: systemd's own); " +
		"also how long a converge waits for /health of each contract it provides (0: 60 seconds).",
	"provides": "The contracts the extension serves, by name: NAME@MAJOR, one of abox's registry's (trigger@1, " +
		"repo-host@1, memory@1), each from one of its system services. For trigger@1 and repo-host@1, a long-running " +
		"service, systemd holds the contract's socket, /run/abox-svc/NAME/<id>.sock (NAME the name with @ as -), root's " +
		"and the group abox-NAME's (0660), and hands it to the service (abox-<id>-NAME.socket, FileDescriptorName=NAME; " +
		"contracts/lib/listen.ts takes it; {{provides.NAME@MAJOR}} in its run and env is /run/<id>/contracts/NAME.sock, " +
		"where a service with no socket handed to it listens). memory@1 is served on its url instead, with no socket, " +
		"by a oneshot service that starts what serves it (a Compose project): abox's sandbox keeps a long-running " +
		"service off the box's loopback. A single contract (repo-host@1, memory@1) has one provider on a box. Counted " +
		"in its risk (the contract's provide risk).",
	"provides.NAME": "One contract the extension provides.",
	"provides.NAME.service": "The service that serves it: one of the extension's services, a system one active until " +
		"it is stopped (not as agents; a oneshot stays active, and what it started serves).",
	"provides.NAME.revision": "The contract's revision the provider is built for (its contract.json's revision, 1 to " +
		"999; no key: 1). A contract's revision rises when it gains an operation within its major; a provider built for " +
		"an older one may lack the contract's optional operations. abox ext validate, abox ext add, abox ext update, " +
		"the upgrade's check and the doctor warn of an older revision than this abox's and refuse a newer one, naming " +
		"both.",
	"provides.NAME.url": "memory@1's endpoint (required for it, refused for any other contract): " +
		"`http://127.0.0.1:PORT`, PORT a number or {{options.NAME}}, where what it started serves the contract on the " +
		"box's loopback (abox asks PORT's /health).",
	"consumes": "The core's contracts the extension reads, by name: NAME@MAJOR, a contract of abox's registry that the " +
		"core provides (run-state@1: the box's runs, agentd's), each read by one of its services. That service gets the " +
		"contract's group, abox-NAME (NAME the name with @ as -), the contract's folder, /run/abox-svc/NAME, bound " +
		"read-only into its sandbox, and ABOX_CONSUME_NAME (ABOX_CONSUME_RUN_STATE_1), the core's socket there, " +
		"/run/abox-svc/NAME/core.sock; no other service, hook or op of the extension gets them. An extension's contract " +
		"(trigger@1, repo-host@1, memory@1, agent-harness@1) is the core's to use, never consumed. Counted in its risk " +
		"(the contract's consume risk).",
	"consumes.NAME": "One core contract the extension consumes.",
	"consumes.NAME.service": "The service that reads it: one of the extension's long-running system services, its own " +
		"account's or root's (not as agents, not a oneshot).",
	"capabilities": "What the extension reaches beyond its own namespace, each counted in its risk level and shown on " +
		"the consent.",
	"capabilities.docker": "Docker engine access: the extension's data hooks and services drive the root Docker daemon " +
		"(root-equivalent: a container can mount the host). The extension requires docker. A compose.yaml at the " +
		"extension folder's root (the only name) implies it, requires docker, its data folders and the service <id> " +
		"(as root, type oneshot, run /usr/bin/docker compose up -d --wait --remove-orphans, stop /usr/bin/docker " +
		"compose stop; services.<id> changes any of them, field by field). Its units, data hooks and command checks get " +
		"COMPOSE_PROJECT_NAME=abox-<id>, ABOX_BRIDGE (the bridge of its network) and COMPOSE_FILE (the file); its units DOCKER_CONFIG (in their private /tmp) " +
		"and each image as ABOX_IMAGE_<NAME>. abox reads the file as text at every check. It must hold the block networks: default: driver_opts: " +
		"com.docker.network.bridge.name: ${ABOX_BRIDGE:?abox sets it}, and no other network, so that its containers do not " +
		"reach the box or the local network. include, extends, " +
		"build, provider, models, develop, use_api_socket, privileged, a namespace shared with the host or a container " +
		"outside the file (pid, ipc, uts, userns_mode or cgroup: host or container:NAME; service:NAME names a service " +
		"of the same file), a network_mode other than none or service:NAME, external_links, volumes_from a container " +
		"outside the file, cap_add, devices, device_cgroup_rules, gpus, runtime, a security_opt other than " +
		"no-new-privileges or seccomp:builtin, a top-level volume with external, name, driver_opts or a driver other " +
		"than local, a bind mount, env_file, label_file, or secret or config file outside /var/lib/<id>, " +
		"/var/backups/<id>, the extension's other root data folders and its /run/<id>, or below another bind of the file, " +
		"a logging driver other than json-file, local, journald or none, an image from a registry on the box or its local network, " +
		"credential_spec, and a published port on an address other than 127.0.0.1 or [::1] " +
		"(ports: HOST_IP:HOST:CONTAINER, or host_ip) are refused, and " +
		"so is what abox cannot read with certainty (anchors, aliases, merge keys, tags, tabs in the indentation, a " +
		"second document, a checked value or a flow over more than one line, a flow holding one of those keys). Each bind source in " +
		"/var/lib/<id> or /var/backups/<id> is a data folder. Its project's removal takes it down first (docker " +
		"compose -p abox-<id> down --remove-orphans).",
	"capabilities.docker.images": "The images the extension runs, by name (lowercase letters and _, a letter first, 32 " +
		"at most), each REPO:TAG@sha256:DIGEST (the digest required: a new image is a new version of the extension). " +
		"The consent lists them; a service's run and env take {{images.NAME}}; the data hooks get them as ABOX_EXT_IMAGES " +
		"(a JSON object, NAME: REF). abox pulls each one it does not have before its services start (trying again after 5 s, " +
		"then 15 s); abox ext purge and abox uninstall --purge-data remove them (docker rmi), when present.",
	"checks": "Commands `abox doctor` runs while the extension is installed, one line each: each must exit 0 (an " +
		"export check may warn instead). The doctor also checks, undeclared, that every unit abox wrote for the " +
		"extension and every packages.units entry is active, and asks GET /health of every contract it provides.",
	"checks[]":         "One check: a command, or the entry's export checks.NAME.",
	"checks[].timeout": "The most seconds the check runs (0-30; 0: 10 seconds).",
	"checks[].name": "The entry's export the check runs when it has no command (checks.NAME of main.ts, through abox's " +
		"runner, as a command check runs): it returns true to pass, a string, the failure, or {warn: TEXT}, a warning. A " +
		"harness's check gets ABOX_SEALED_KEYS (its sealed provider keys' names, comma-separated; empty on a sign-in). Lowercase letters, digits and _, a letter first, 32 at most; each check's own.",
	"checks[].reads": "Files of the agents' home (4 at most) the check reads, which its sandbox hides: root copies each " +
		"(a regular file of 1 MiB at most, no link followed) in at its own path, read-only; a missing one stays missing, " +
		"a link or a larger file fails the check. None in another harness's reserved_home or another extension's ~/.ID.",
	"checks[].command": "A command that must exit 0, 1-64 words, its first word as a service's run: it runs as the " +
		"extension's data hooks run (in its sandbox, with its network and its Docker access), its output cut to 2 KiB and " +
		"shown on a failure. It needs root: an unprivileged doctor skips it.",
	"resources": "What the extension takes of the box beyond abox's own, each a whole number of GiB (0-64).",
	"resources.disk_gib": "Disk: the installer's preflight warns when the free disk is under 12 GiB plus every wanted " +
		"extension's disk_gib.",
	"resources.mem_gib": "Memory: kept from the agents' parallel runs while the extension is in the box's config, and the bound of each of its system services (MemoryMax=, this plus a quarter; 2G when absent).",
	"data": "The directories `ext remove` keeps and `ext purge` deletes, and the hooks that back them up and restore " +
		"them. A hook runs in the extension's sandbox, as root, or as the agents when its data folders are in their home. " +
		"It writes only its data folders and reaches no network; it " +
		"gets ABOX_EXT_ID, ABOX_EXT_DIR, ABOX_EXT_OPTIONS (the options as JSON), ABOX_HOOK (backup, restore), " +
		"ABOX_AGENTS_USER, ABOX_AGENTS_UID, ABOX_AGENTS_HOME, ABOX_ARCH (amd64, arm64), " +
		"when capabilities.docker.images names some, ABOX_EXT_IMAGES " +
		"(a JSON object, NAME: REF), and, when it has models, ABOX_EXT_MODELS (a JSON object, NAME: {api, provider, " +
		"model, base_url, reasoning, credential}); exit 0 is success.",
	"data.dirs": "Data directories: /var/lib/<id>… or /var/backups/<id>… (abox's own extensions: below /var/lib/ or " +
		"/var/backups/), or in the agents' home (~/…), but not both with a backup and a restore; never abox's own, nor /var/lib/private (systemd's). /var/lib/<id> " +
		"is also the state folder of the extension's services on its own account (StateDirectory=).",
	"data.owners": "Data directories a program that does not run as root owns (a container's account), each to its " +
		"uid, 1-65533 (the gid the same): /var/lib/<id>/… or /var/backups/<id>/…, never those folders themselves, nor " +
		"in an own service's state folder. Each is a data directory too (no need to list it in dirs), made and set to " +
		"UID:UID 0700 at every apply, the folder only, never what is below it; the levels above stay root's 0700, so a " +
		"host account that shares the uid cannot reach it.",
	"data.backup": "true: the entry's export backup(ctx) (main.ts, through abox's runner; ctx.args[0] the directory, " +
		"ctx.env the hook's variables), or a hook in the extension's folder (hooks/backup.ts), that writes the data into " +
		"the empty directory it is given as its argument, within 30 minutes; it leaves the directory empty when there is " +
		"nothing to back up (its service is stopped). Every backup (abox backup, abox ext backup, an upgrade's, a " +
		"removal's) runs it. backup and restore go together.",
	"data.restore": "true: the entry's export restore(ctx), or a hook in the extension's folder (hooks/restore.ts), that " +
		"restores the data from the directory it is given, within 30 minutes; never called with an empty one.",
	"data.scheduled": "true: the nightly backup (abox-backup.timer) runs the backup hook too; without it, only the " +
		"backups asked for, an upgrade's and a removal's do.",
	"agents": "What the agents' units get: directories first on their PATH, variables, and directories made theirs.",
	"agents.path": "Directories put first on the agents' PATH: under /opt/abox/tools/<id>/ (abox's own extensions: " +
		"also /etc/abox/ext/<id>/), or in the agents' home (~/…).",
	"agents.env": "Variables for the agents, by name (capital letters, digits and _); placeholders allowed. Names that " +
		"change how programs are found or run (PATH, HOME, the proxies, LD_*, ABOX_*, GIT_*, …) are abox's.",
	"agents.subids": "The agents get subordinate user and group ids (65536 after the last range in /etc/subuid and " +
		"/etc/subgid) when they have none, for their rootless containers; they are never removed.",
	"agents.dirs": "Directories in the agents' home (relative: .config/NAME), made theirs, outside the paths abox writes " +
		"itself.",
	"repo":         "The commands a repository's workspace runs after the checkout.",
	"repo.prepare": "Command lines the workspace helper runs in a repository's tree after the checkout, as the agents.",
	"web": "What the extension's page may ask of the box. The page needs no key: web/index.html in the extension's " +
		"folder (with the files beside it under web/: .html .js .ts .css .svg .json .txt, text, 64 files and 1 MiB at " +
		"most) is one, and so is page.ts (or page.js) alone at the folder's root, whose index.html abox writes; titled " +
		"with the extension's name. abox strips a .ts file's types when it places the page (no build). abox places it at /etc/abox/pages/<id>/ and shows it in Settings, " +
		"sandboxed: no cookie, no fetch; it asks the box only through the web UI, for the operations listed here.",
	"web.ops": "The admin helper's operations the page may ask (auth.status), each through the web UI's own session and " +
		"its fresh-login rule. Never an ext.* write, config.replace, config.restore, secret.import, a stream or a " +
		"callback. A page that may ask a write is elevated; `abox ext validate` names an operation this abox does not have.",
}
