//go:build aboxtesthooks

package ext

// ServiceSandbox: the sandbox lines a generated root system service named unit carries in its own text (`abox
// internal sandbox unit`, the privileged test's probe).
func ServiceSandbox(m *Manifest, s Sandbox, unit string, network bool) []string {
	return s.lines(m, unit, network, false, false)
}

// PlantRegistryRevision: the registry's revision of contract name is revision until the returned restore runs (a test
// of the revision's warning and refusal; every contract is at revision 1).
func PlantRegistryRevision(name string, revision int) (restore func()) {
	was, ok := registryRevisions[name]
	reg := was
	reg.revision = revision
	registryRevisions[name] = reg
	return func() {
		if ok {
			registryRevisions[name] = was
		} else {
			delete(registryRevisions, name)
		}
	}
}
