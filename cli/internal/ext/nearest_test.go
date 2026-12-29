package ext

import "testing"

func TestAnUnknownIDIsToldTheNearestOne(t *testing.T) {
	ids := []string{"docker", "hindsight", "mise"}
	for id, want := range map[string]string{
		"hindsigt": "--ext hindsigt: no such extension. The catalog has docker, hindsight, mise. Did you mean hindsight?",
		"doker":    "--ext doker: no such extension. The catalog has docker, hindsight, mise. Did you mean docker?",
		"mize":     "--ext mize: no such extension. The catalog has docker, hindsight, mise. Did you mean mise?",
		"memory":   "--ext memory: no such extension. The catalog has docker, hindsight, mise.",
	} {
		if got := UnknownID(id, ids).Error(); got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
}
