package look

import (
	"fmt"
	"strings"
	"testing"
)

// Luminance is the colour's relative luminance, and Contrast the WCAG ratio of two: the tests' measure.
func (c OKLCH) Luminance() float64 {
	lin := c.linear()
	return 0.2126*clamp01(lin[0]) + 0.7152*clamp01(lin[1]) + 0.0722*clamp01(lin[2])
}

func Contrast(x, y OKLCH) float64 {
	a, b := x.Luminance(), y.Luminance()
	if a < b {
		a, b = b, a
	}
	return (a + 0.05) / (b + 0.05)
}

func mustParse(t *testing.T, s string) OKLCH {
	t.Helper()
	c, err := ParseOKLCH(s)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTheConversionMatchesKnownValues(t *testing.T) {
	for s, want := range map[string]string{
		"oklch(1 0 0)":                    "#ffffff",
		"oklch(0 0 0)":                    "#000000",
		"oklch(0.627955 0.257683 29.23)":  "#ff0000",
		"oklch(0.86644 0.294827 142.5)":   "#00ff00",
		"oklch(0.452014 0.313214 264.05)": "#0000ff",
		"oklch(0.5999 0 0)":               "#808080",
	} {
		if got := mustParse(t, s).Hex(); got != want {
			t.Errorf("%s: %s, want %s", s, got, want)
		}
	}
	for s, want := range map[string]int{
		"oklch(1 0 0)":                    231,
		"oklch(0 0 0)":                    16,
		"oklch(0.627955 0.257683 29.23)":  196,
		"oklch(0.452014 0.313214 264.05)": 21,
	} {
		if got := mustParse(t, s).ANSI256(); got != want {
			t.Errorf("%s: ANSI %d, want %d", s, got, want)
		}
	}
	if got := Contrast(mustParse(t, "oklch(1 0 0)"), mustParse(t, "oklch(0 0 0)")); got < 20.99 || got > 21.01 {
		t.Errorf("white on black %.2f, want 21", got)
	}
}

func TestParseRefusesAnythingButOpaqueOKLCH(t *testing.T) {
	for _, s := range []string{"", "#fff", "oklch(0.5 0.1)", "oklch(50% 0.1 20)", "oklch(0.5 0.1 20 / 0.5)", "oklch(1.2 0.1 20)", "oklch(0.5 0.1 360)", "OKLCH(0.5 0.1 20)"} {
		if _, err := ParseOKLCH(s); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
	if c := mustParse(t, "oklch(0.72 0.11 55)"); c.String() != "oklch(0.72 0.11 55)" {
		t.Fatalf("%s", c)
	}
}

func tokens(t *testing.T) *Tokens {
	t.Helper()
	tk, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func TestEveryTokenIsInTheSRGBGamut(t *testing.T) {
	for _, name := range ThemeNames {
		th, _ := tokens(t).Theme(name)
		for key, c := range named(th) {
			if !c.inGamut() {
				t.Errorf("%s %s %s is outside sRGB", name, key, c)
			}
		}
	}
}

func named(th Theme) map[string]OKLCH {
	out := th.colours()
	for role, c := range th.Agents {
		out["agent "+role] = c
	}
	return out
}

func TestTheAgentsAndTheStatusColoursAreToldApart(t *testing.T) {
	const agents, status = 0.10, 0.08
	for _, name := range ThemeNames {
		th, _ := tokens(t).Theme(name)
		for i, a := range AgentRoles {
			for _, b := range AgentRoles[i+1:] {
				if d := th.Agents[a].Distance(th.Agents[b]); d < agents {
					t.Errorf("%s: %s and %s are %.3f apart in OKLab, want at least %.2f", name, a, b, d, agents)
				}
			}
			for key, s := range th.Status() {
				if d := th.Agents[a].Distance(s); d < status {
					t.Errorf("%s: status %s and agent %s are %.3f apart, want at least %.2f", name, key, a, d, status)
				}
			}
		}
	}
}

// Contrast: agent colours and a control's edge stand out 3:1 (WCAG 1.4.11); text and the focus colour 4.5:1.
func TestTheColoursStandOutFromTheirSurfaces(t *testing.T) {
	for _, name := range ThemeNames {
		th, _ := tokens(t).Theme(name)
		check := func(what string, c OKLCH, min float64, under ...string) {
			grounds := map[string]OKLCH{"bg": th.BG, "surface": th.Surface, "raised": th.Raised}
			for _, ground := range under {
				if r := Contrast(c, grounds[ground]); r < min {
					t.Errorf("%s: %s on %s is %.2f:1, want %.1f:1", name, what, ground, r, min)
				}
			}
		}
		for _, role := range AgentRoles {
			check("agent "+role, th.Agents[role], 3, "bg", "surface")
		}
		// focus is link text too (the docs site, the website): text's 4.5:1, on every ground
		check("focus", th.Focus, 4.5, "bg", "surface", "raised")
		check("edge", th.Edge, 3, "bg", "surface")
		check("ink", th.Ink, 4.5, "bg", "surface", "raised")
		check("muted", th.Muted, 4.5, "bg", "surface", "raised")
		for key, c := range th.Status() {
			check("status "+key, c, 3, "bg", "surface")
		}
	}
}

func TestParseNamesWhatIsMissingOrWrong(t *testing.T) {
	good := string(tokensJSON)
	// the dark surface as the file writes it (the themes are in the file's order: dark first), so a new palette keeps it
	dark, _ := tokens(t).Theme("dark")
	surface := `"surface": "` + dark.Surface.String() + `"`
	if !strings.Contains(good, surface) {
		t.Fatalf("tokens.json does not write %s", surface)
	}
	for name, c := range map[string]struct{ edit, want string }{
		"a version": {strings.Replace(good, `"v": 1`, `"v": 2`, 1), "version 2"},
		"a colour":  {strings.Replace(good, surface, `"surface": "#000"`, 1), "dark surface"},
		"an agent":  {strings.Replace(good, `"triage": {`, `"triagex": {`, 1), "agent triage"},
		"not JSON":  {"{", "tokens"},
		"a theme":   {strings.Replace(good, `"light": {`+"\n", `"lite": {`+"\n", 1), "no light theme"},
	} {
		if _, err := Parse([]byte(c.edit)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// TestPrintThePalette prints every token's sRGB, ANSI code and contrast (go test -run Palette -v).
func TestPrintThePalette(t *testing.T) {
	if !testing.Verbose() {
		t.Skip("for the design check: go test -run Palette -v")
	}
	for _, name := range ThemeNames {
		th, _ := tokens(t).Theme(name)
		for _, key := range append(append([]string{}, ThemeKeys...), prefixed(AgentRoles)...) {
			c := named(th)[key]
			fmt.Printf("%-5s %-15s %-24s %s ansi %3d  on bg %.2f:1  on surface %.2f:1\n", name, key, c, c.Hex(), c.ANSI256(), Contrast(c, th.BG), Contrast(c, th.Surface))
		}
		nearest, pair := 9.0, ""
		for i, a := range AgentRoles {
			for _, b := range AgentRoles[i+1:] {
				if d := th.Agents[a].Distance(th.Agents[b]); d < nearest {
					nearest, pair = d, a+"/"+b
				}
			}
		}
		fmt.Printf("%-5s nearest agents %s %.3f\n", name, pair, nearest)
	}
}

func prefixed(roles []string) []string {
	out := make([]string, len(roles))
	for i, r := range roles {
		out[i] = "agent " + r
	}
	return out
}
