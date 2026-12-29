// Package extcmd holds `abox ext ...`, among them the hidden `ext stage` (stages an outside extension for consent).
package extcmd

import (
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
)

func Register(reg *cli.Registry, client *remote.Client) {
	reg.Add(listCommand(), statusCommand(), addCommand(client), updateCommand(client), setCommand(client), stageCommand(), removeCommand(), purgeCommand(), backupCommand(), restoreCommand(), validateCommand(),
		schemaCommand(), typesCommand(), initCommand(), runCommand(), previewCommand(), devCommand(client), opsCommand(), opCommand(), setupCommand(client), wordsCommand())
}
