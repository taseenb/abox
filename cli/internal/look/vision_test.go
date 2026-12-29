package look

import "testing"

// The role colours under the two common colour-vision deficiencies: Machado, Oliveira and Fernandes (2009) at severity
// 1, applied in linear sRGB, then the OKLab distance. The four roles stay apart, and apart from each status colour.
// Tritan and the spares are not held: a role is never told by its colour alone (its letter, glyph or name goes with
// it).
var deficiencies = map[string][3][3]float64{
	"protan": {{0.152286, 1.052583, -0.204868}, {0.114503, 0.786281, 0.099216}, {-0.003882, -0.048116, 1.051998}},
	"deutan": {{0.367322, 0.860646, -0.227968}, {0.280085, 0.672501, 0.047413}, {-0.011820, 0.042940, 0.968881}},
}

// seen is the colour as the deficiency m sees it.
func seen(c OKLCH, m [3][3]float64) OKLCH {
	lin := c.linear()
	var rgb [3]float64
	for i := range rgb {
		v := 0.0
		for j := range lin {
			v += m[i][j] * clamp01(lin[j])
		}
		rgb[i] = encode(clamp01(v)) * 255
	}
	return fromSRGB(rgb[0], rgb[1], rgb[2])
}

func TestTheRolesAreToldApartUnderProtanAndDeutan(t *testing.T) {
	const apart = 0.06
	roles := AgentRoles[:4] // triage, lead, builder, reviewer
	for _, name := range ThemeNames {
		th, _ := tokens(t).Theme(name)
		for kind, m := range deficiencies {
			for i, a := range roles {
				for _, b := range roles[i+1:] {
					if d := seen(th.Agents[a], m).Distance(seen(th.Agents[b], m)); d < apart {
						t.Errorf("%s, %s: %s and %s are %.3f apart, want at least %.2f", name, kind, a, b, d, apart)
					}
				}
				for key, s := range th.Status() {
					if d := seen(th.Agents[a], m).Distance(seen(s, m)); d < apart {
						t.Errorf("%s, %s: %s and status %s are %.3f apart, want at least %.2f", name, kind, a, key, d, apart)
					}
				}
			}
		}
	}
}

// The simulation itself: grey stays grey, and protan takes red toward the yellow-olive it is seen as.
func TestTheSimulationKeepsGreyAndMovesRed(t *testing.T) {
	grey := mustParse(t, "oklch(0.6 0 0)")
	for kind, m := range deficiencies {
		if d := seen(grey, m).Distance(grey); d > 0.01 {
			t.Errorf("%s moves grey by %.3f", kind, d)
		}
	}
	red := mustParse(t, "oklch(0.63 0.26 29)")
	if d := seen(red, deficiencies["protan"]).Distance(red); d < 0.1 {
		t.Errorf("protan moves red by %.3f only", d)
	}
}
