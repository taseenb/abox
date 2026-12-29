// Package look holds the colours of abox's design tokens (tokens.json), oklch converted to sRGB and the xterm palette.
// The file's motion is the web's.
package look

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
)

//go:embed tokens.json
var tokensJSON []byte

var AgentRoles = []string{"triage", "lead", "builder", "reviewer", "spare1", "spare2", "spare3", "spare4"}

var ThemeNames = []string{"light", "dark"}

type OKLCH struct{ L, C, H float64 }

var oklchPattern = regexp.MustCompile(`^oklch\(([0-9.]+) ([0-9.]+) ([0-9.]+)\)$`)

func ParseOKLCH(s string) (OKLCH, error) {
	m := oklchPattern.FindStringSubmatch(s)
	if m == nil {
		return OKLCH{}, fmt.Errorf("%q is not oklch(L C h)", s)
	}
	var v [3]float64
	for i := range v {
		f, err := strconv.ParseFloat(m[i+1], 64)
		if err != nil {
			return OKLCH{}, fmt.Errorf("%q: %w", s, err)
		}
		v[i] = f
	}
	c := OKLCH{L: v[0], C: v[1], H: v[2]}
	if c.L > 1 || c.C > 0.4 || c.H >= 360 {
		return OKLCH{}, fmt.Errorf("%q is out of range (L 0-1, C 0-0.4, h 0-360)", s)
	}
	return c, nil
}

func (c OKLCH) String() string {
	return fmt.Sprintf("oklch(%s %s %s)", trim(c.L), trim(c.C), trim(c.H))
}

func trim(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func (c OKLCH) Lab() (l, a, b float64) {
	h := c.H * math.Pi / 180
	return c.L, c.C * math.Cos(h), c.C * math.Sin(h)
}

func (c OKLCH) Distance(o OKLCH) float64 {
	l1, a1, b1 := c.Lab()
	l2, a2, b2 := o.Lab()
	return math.Sqrt((l1-l2)*(l1-l2) + (a1-a2)*(a1-a2) + (b1-b2)*(b1-b2))
}

func (c OKLCH) linear() [3]float64 {
	L, a, b := c.Lab()
	l := cube(L + 0.3963377774*a + 0.2158037573*b)
	m := cube(L - 0.1055613458*a - 0.0638541728*b)
	s := cube(L - 0.0894841775*a - 1.2914855480*b)
	return [3]float64{
		+4.0767416621*l - 3.3077115913*m + 0.2309699292*s,
		-1.2684380046*l + 2.6097574011*m - 0.3413193965*s,
		-0.0041960863*l - 0.7034186147*m + 1.7076147010*s,
	}
}

func cube(x float64) float64 { return x * x * x }

func clamp01(x float64) float64 { return math.Max(0, math.Min(1, x)) }

func encode(x float64) float64 {
	x = clamp01(x)
	if x <= 0.0031308 {
		return 12.92 * x
	}
	return 1.055*math.Pow(x, 1/2.4) - 0.055
}

func (c OKLCH) SRGB() (r, g, b uint8) {
	lin := c.linear()
	to8 := func(x float64) uint8 { return uint8(math.Round(encode(x) * 255)) }
	return to8(lin[0]), to8(lin[1]), to8(lin[2])
}

func (c OKLCH) Hex() string {
	r, g, b := c.SRGB()
	return fmt.Sprintf("#%02x%02x%02x", r, g, b)
}

func (c OKLCH) ANSI256() int {
	best, bestD := 16, math.Inf(1)
	for i := 16; i < 256; i++ {
		if d := c.Distance(xterm[i]); d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

// xterm: palette colours 16-255 (0-15 depend on the terminal's theme and are never chosen).
var xterm = func() [256]OKLCH {
	var p [256]OKLCH
	levels := []float64{0, 95, 135, 175, 215, 255}
	for i := 16; i < 232; i++ {
		n := i - 16
		p[i] = fromSRGB(levels[n/36], levels[n/6%6], levels[n%6])
	}
	for i := 232; i < 256; i++ {
		v := float64(8 + 10*(i-232))
		p[i] = fromSRGB(v, v, v)
	}
	return p
}()

func fromSRGB(r, g, b float64) OKLCH {
	dec := func(x float64) float64 {
		x /= 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	R, G, B := dec(r), dec(g), dec(b)
	l := math.Cbrt(0.4122214708*R + 0.5363325363*G + 0.0514459929*B)
	m := math.Cbrt(0.2119034982*R + 0.6806995451*G + 0.1073969566*B)
	s := math.Cbrt(0.0883024619*R + 0.2817188376*G + 0.6299787005*B)
	L := 0.2104542553*l + 0.7936177850*m - 0.0040720468*s
	A := 1.9779984951*l - 2.4285922050*m + 0.4505937099*s
	Bv := 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
	h := math.Atan2(Bv, A) * 180 / math.Pi
	if h < 0 {
		h += 360
	}
	return OKLCH{L: L, C: math.Hypot(A, Bv), H: h}
}

var ThemeKeys = []string{"bg", "surface", "raised", "line", "edge", "ink", "muted", "focus", "ok", "warn", "error"}

type Theme struct {
	Name                                                                string
	BG, Surface, Raised, Line, Edge, Ink, Muted, Focus, OK, Warn, Error OKLCH
	Agents                                                              map[string]OKLCH
}

func (t Theme) Status() map[string]OKLCH {
	return map[string]OKLCH{"ok": t.OK, "warn": t.Warn, "error": t.Error}
}

type Tokens struct {
	Themes map[string]Theme
}

type pair struct {
	Dark  string `json:"dark"`
	Light string `json:"light"`
}

type file struct {
	V      int                          `json:"v"`
	Themes map[string]map[string]string `json:"themes"`
	Agents map[string]pair              `json:"agents"`
}

func Load() (*Tokens, error) { return Parse(tokensJSON) }

func Parse(raw []byte) (*Tokens, error) {
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("tokens: %w", err)
	}
	if f.V != 1 {
		return nil, fmt.Errorf("tokens: version %d, want 1", f.V)
	}
	t := &Tokens{Themes: map[string]Theme{}}
	for _, name := range ThemeNames {
		colours, ok := f.Themes[name]
		if !ok {
			return nil, fmt.Errorf("tokens: no %s theme", name)
		}
		get := func(key, raw string) (OKLCH, error) {
			c, err := ParseOKLCH(raw)
			if err != nil {
				return OKLCH{}, fmt.Errorf("tokens: %s %s: %w", name, key, err)
			}
			return c, nil
		}
		th := Theme{Name: name, Agents: map[string]OKLCH{}}
		dsts := []*OKLCH{&th.BG, &th.Surface, &th.Raised, &th.Line, &th.Edge, &th.Ink, &th.Muted, &th.Focus, &th.OK, &th.Warn, &th.Error}
		for i, key := range ThemeKeys {
			c, err := get(key, colours[key])
			if err != nil {
				return nil, err
			}
			*dsts[i] = c
		}
		pick := func(p pair) string {
			if name == "dark" {
				return p.Dark
			}
			return p.Light
		}
		for _, role := range AgentRoles {
			c, err := get("agent "+role, pick(f.Agents[role]))
			if err != nil {
				return nil, err
			}
			th.Agents[role] = c
		}
		t.Themes[name] = th
	}
	return t, nil
}

func (t *Tokens) Theme(name string) (Theme, error) {
	th, ok := t.Themes[name]
	if !ok {
		return Theme{}, fmt.Errorf("no theme %q (light or dark)", name)
	}
	return th, nil
}
