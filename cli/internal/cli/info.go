package cli

import "flag"

type FlagInfo struct {
	Name    string `json:"name"`
	Usage   string `json:"usage"`
	Default string `json:"default"`
	Bool    bool   `json:"bool"`
}

type CommandInfo struct {
	Command string     `json:"command"`
	Args    string     `json:"args"`
	Summary string     `json:"summary"`
	Where   string     `json:"where"`
	Remote  string     `json:"remote"`
	Needs   []string   `json:"needs"`
	JSON    bool       `json:"json"`
	Hidden  bool       `json:"hidden"`
	Flags   []FlagInfo `json:"flags"`
}

// Describe: the visible commands and their visible flags; includeHidden adds the hidden ones of both.
func (r *Registry) Describe(includeHidden bool) []CommandInfo {
	infos := []CommandInfo{}
	for _, c := range r.cmds {
		if c.Hidden && !includeHidden {
			continue
		}
		info := CommandInfo{
			Command: c.Name(),
			Args:    c.Args,
			Summary: c.Summary,
			Where:   c.Where.String(),
			Remote:  c.Remote.String(),
			Needs:   c.Needs.Names(),
			JSON:    !c.NoJSON,
			Hidden:  c.Hidden,
			Flags:   []FlagInfo{},
		}
		c.bind().flags.VisitAll(func(f *flag.Flag) {
			if flagHidden(f) && !includeHidden {
				return
			}
			boolean, ok := f.Value.(interface{ IsBoolFlag() bool })
			info.Flags = append(info.Flags, FlagInfo{
				Name:    f.Name,
				Usage:   f.Usage,
				Default: f.DefValue,
				Bool:    ok && boolean.IsBoolFlag(),
			})
		})
		infos = append(infos, info)
	}
	return infos
}
