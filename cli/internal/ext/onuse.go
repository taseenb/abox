package ext

import "slices"

// A harness's service starts on its first use: its contract's socket unit starts it when agentd, root or the web first
// connects, and the service exits after its idle time (contracts/agent-harness@1/idle.ts), which is no failure: systemd
// leaves it stopped until the socket's next connection. Its unit has no [Install], so nothing enables it; every other
// service starts at boot.

// StartsOnUse: service name of m starts from its socket only: an agents' provider (a harness's service) that serves its
// contract on a socket systemd holds.
func (m *Manifest) StartsOnUse(name string) bool {
	return m.agentsProvider(name) && slices.ContainsFunc(m.ProvidedBy(name), m.Socketed)
}

// OnUseUnit: unit (NAME.service) is one of m's services that start on use.
func (m *Manifest) OnUseUnit(unit string) bool {
	return slices.ContainsFunc(m.ServiceNames(), func(name string) bool {
		return m.StartsOnUse(name) && m.UnitBase(name)+".service" == unit
	})
}

// OnUseSockets: the socket units that start m's service unit, sorted (none when it does not start on use).
func (m *Manifest) OnUseSockets(unit string) []string {
	var out []string
	for _, socket := range m.SocketUnits() {
		if service, ok := m.SocketService(socket); ok && service == unit && m.OnUseUnit(unit) {
			out = append(out, socket)
		}
	}
	return out
}

// HarnessSocket: the socket unit of harness id's agent-harness@1, which starts its service on use (agentd is ordered
// after it, not after the service).
func HarnessSocket(id string) string { return SocketUnit(id, HarnessContract) }
