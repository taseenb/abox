package ext

import "maps"

// ForPerson: the person's account gets the agents block's path, variables and directories too (agents.person, true
// unless false). Docker's is false: its daemon is the agents' alone.
func (a *Agents) ForPerson() bool { return a != nil && (a.Person == nil || *a.Person) }

func init() {
	maps.Copy(schemaText, map[string]string{
		"agents.person": "false: the person's account gets none of agents.path, agents.env and agents.dirs (a tool that " +
			"works only as the agents, such as a daemon of theirs). Absent or true: the person's account gets them too, " +
			"with its own home and uid.",
	})
}
