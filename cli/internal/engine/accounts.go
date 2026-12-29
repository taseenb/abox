package engine

import (
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (e *Extensions) checkAccounts(m *ext.Manifest, before ext.Installed, update bool) ([]string, []ext.NamespaceAccount, error) {
	if m.Origin != ext.OriginOutside {
		return nil, nil, nil
	}
	present := ext.NamespaceAccounts(e.S.FS.ReadFile, e.P.Root, m.ID)
	var inst, kept *ext.Installed
	if update {
		inst = &before
	} else if k, ok := e.KeptRecords()[m.ID]; ok {
		kept = &k
	}
	if problems := ext.AccountProblems(m.ID, present, ext.AccountsOwned(inst, kept)); problems != nil {
		return nil, nil, fmt.Errorf("extension %s: %s", m.ID, strings.Join(problems, "; "))
	}
	return ext.AccountNames(present), present, nil
}

// checkNamespaces fails the apply on an account, group or folder in an installed outside extension's namespace its
// record does not own; the extension keeps running.
func (e *Extensions) checkNamespaces() error {
	state, err := e.State()
	if err != nil {
		return err
	}
	for _, id := range state.IDs() {
		inst := state[id]
		if inst.Origin != ext.OriginOutside || !inst.Settled() {
			continue
		}
		present := ext.NamespaceAccounts(e.S.FS.ReadFile, e.P.Root, id)
		problems := ext.AccountProblems(id, present, ext.AccountsOwned(&inst, nil))
		folders := ext.PresentFolders(e.S.FS.Lstat, e.P.Root, id)
		problems = append(problems, ext.FolderProblems(id, folders, ext.FoldersOwned(id, &inst, folders, e.unitText))...)
		if problems != nil {
			return fmt.Errorf("extension %s: %s", id, strings.Join(problems, "; "))
		}
	}
	return nil
}

func (e *Extensions) recordAccounts(m *ext.Manifest) error {
	if m.Origin != ext.OriginOutside {
		return nil
	}
	present := ext.NamespaceAccounts(e.S.FS.ReadFile, e.P.Root, m.ID)
	return e.update(m.ID, func(inst *ext.Installed) {
		inst.Journal.AddNames(ext.AccountNames(present), e.genOf(m.ID, inst.Journal), ext.AccountKind(present))
	})
}

// SubIDs: the subordinate user and group ids agents.subids gives the agents (rootless containers).
const SubIDs = 65536

// subids: when m asks (agents.subids) and the agents have no range, they get SubIDs of each after every range in both
// files (from 100000 at least). Never removed.
func (e *Extensions) subids(id string, m *ext.Manifest) error {
	if m.Agents == nil || !m.Agents.Subids {
		return nil
	}
	account := e.agentsAccount()
	user := account.User
	if user == "" {
		return errors.New("agents.subids: the agents' account has no name")
	}
	if err := e.assert(id, entry(ext.KindSubids, user)); err != nil {
		return err
	}
	uids, uidEnd := box.SubordinateIDs(e.readText(e.P.Root+"/etc/subuid"), user, account.UID)
	gids, gidEnd := box.SubordinateIDs(e.readText(e.P.Root+"/etc/subgid"), user, account.UID)
	if uids != nil && gids != nil {
		return nil
	}
	start := max(100000, uidEnd, gidEnd)
	ids := fmt.Sprintf("%d-%d", start, start+SubIDs-1)
	res, err := e.S.Runner.Run(e.Ctx, sys.Cmd{Name: "usermod", Args: []string{"--add-subuids", ids, "--add-subgids", ids, user},
		Stdout: e.S.Out, Stderr: e.S.Err, Timeout: sys.TimeoutTool})
	if err != nil || !res.OK() {
		return e.stopped(fmt.Errorf("could not give %s the subordinate ids %s (usermod failed)", user, ids))
	}
	e.B.Info("subordinate ids %s for %s (rootless containers)", ids, user)
	// the table holds the ids too, before a container can use one
	return e.B.ConvergeFirewall()
}

func (e *Extensions) readText(path string) string {
	data, _ := e.S.FS.ReadFile(path)
	return string(data)
}

func (e *Extensions) asAgents(args ...string) bool {
	res, err := e.B.AsAgents(e.S.Out, e.S.Err, append([]string{"systemctl", "--user"}, args...)...)
	return err == nil && res.OK()
}

func (e *Extensions) agents(a *ext.Agents, vars placeholders) (*ext.AgentsState, error) {
	return e.agentsAt(a, vars, e.B.Agents().Home)
}

// agentsAt: agents.path and agents.env as the account whose home is home (and whose uid vars holds) resolves them.
func (e *Extensions) agentsAt(a *ext.Agents, vars placeholders, home string) (*ext.AgentsState, error) {
	out := &ext.AgentsState{}
	for _, d := range a.Path {
		_, path, err := e.resolveAt(d, home)
		if err != nil {
			return nil, err
		}
		out.Path = append(out.Path, path)
	}
	if len(a.Env) > 0 {
		out.Env = map[string]string{}
		for _, k := range sortedKeys(a.Env) {
			v, err := vars.render(a.Env[k])
			if err != nil {
				return nil, fmt.Errorf("agents.env.%s: %w", k, err)
			}
			out.Env[k] = v
		}
	}
	return out, nil
}

// agentsAccount: the agents' account for the hooks' environment (a rollback's Extensions has no Box).
func (e *Extensions) agentsAccount() box.AgentAccount {
	if e.B != nil {
		return e.B.Agents()
	}
	return box.AgentAccountOf(e.P, e.S.Getenv, func(name string) (box.Account, bool) {
		return sys.LookupAccount(e.Ctx, e.S.Runner, name)
	})
}
