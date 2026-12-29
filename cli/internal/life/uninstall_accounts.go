package life

import "fmt"

// 7. the web account, the person's account, the agents' account, then the service account
func (u *Uninstall) accounts() error {
	if u.webName != "" && !u.Opt.KeepAccount && u.web.exists(u.webName) {
		if u.Opt.DryRun {
			fmt.Fprintf(u.out(), "would: userdel %s\n", u.webName)
		} else if err := u.web.RemoveWeb(u.webName); err != nil {
			return err
		}
	}
	if u.devName != "" && !u.Opt.KeepAccount && u.dev.exists(u.devName) {
		if u.Opt.DryRun {
			fmt.Fprintf(u.out(), "would: userdel --remove %s\n", u.devName)
		} else if err := u.dev.RemoveDev(u.devName); err != nil {
			return err
		}
	}
	if u.agentsName != "" && !u.Opt.KeepAccount && u.agents.exists(u.agentsName) {
		if u.Opt.DryRun {
			fmt.Fprintf(u.out(), "would: userdel --remove %s\n", u.agentsName)
		} else if err := u.agents.RemoveAgents(u.agentsName); err != nil {
			return err
		}
	}
	switch {
	case u.Opt.KeepAccount:
		u.info("kept service account %s (--keep-account)", u.P.User)
	case !u.recordsAccount && u.Acct.exists(u.P.User):
		u.warn("the instance manifest records no service account, so %s is kept. If it is abox's, remove it with userdel", u.P.User)
	case u.P.User != "" && u.Acct.exists(u.P.User):
		if u.Opt.DryRun {
			fmt.Fprintf(u.out(), "would: userdel --remove %s\n", u.P.User)
		} else if err := u.Acct.Remove(u.P.User); err != nil {
			return err
		}
	}
	return nil
}
