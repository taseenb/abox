package box

import (
	_ "embed"
	"strings"
	"sync"
)

// The Public Suffix List (MPL-2.0, header kept), parsed once; scripts/dev/psl-update.sh refreshes it. IDN rules: xn--.

//go:embed public_suffix_list.dat
var suffixList string

type suffixRules struct {
	exact, wildcard, exception map[string]bool
	// below is, for each name with a rule under it, the first such rule (amazonaws.com: s3.amazonaws.com's)
	below map[string]string
}

var (
	suffixOnce sync.Once
	suffixes   *suffixRules
)

func theSuffixes() *suffixRules {
	suffixOnce.Do(func() { suffixes = parseSuffixList(suffixList) })
	return suffixes
}

func parseSuffixList(text string) *suffixRules {
	r := &suffixRules{exact: map[string]bool{}, wildcard: map[string]bool{}, exception: map[string]bool{}, below: map[string]string{}}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "//") {
			continue
		}
		rule := asciiName(strings.ToLower(f[0]))
		name, under := rule, parentName(rule)
		switch {
		case strings.HasPrefix(rule, "!"):
			r.exception[rule[1:]] = true
			continue
		case strings.HasPrefix(rule, "*."):
			name = rule[2:]
			r.wildcard[name] = true
			under = name
		default:
			r.exact[name] = true
		}
		for a := under; a != ""; a = parentName(a) {
			if _, ok := r.below[a]; !ok {
				r.below[a] = rule
			}
		}
	}
	return r
}

func parentName(name string) string {
	_, parent, _ := strings.Cut(name, ".")
	return parent
}

func PublicSuffix(host string) string {
	r := theSuffixes()
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for name := host; name != ""; name = parentName(name) {
		switch {
		case r.exception[name]:
			return parentName(name)
		case r.exact[name] || r.wildcard[parentName(name)]:
			return name
		}
	}
	return host[strings.LastIndex(host, ".")+1:]
}

func IsPublicSuffix(name string) bool { return name != "" && PublicSuffix(name) == name }

// suffixUnder is the public suffix `*.X` covers, or "": X itself, or the list's first rule under X.
func suffixUnder(host string) string {
	name, ok := strings.CutPrefix(host, "*.")
	if !ok {
		return ""
	}
	if IsPublicSuffix(name) {
		return name
	}
	return theSuffixes().below[name]
}

func asciiName(name string) string {
	labels := strings.Split(name, ".")
	for i, l := range labels {
		for _, c := range l {
			if c >= 0x80 {
				labels[i] = "xn--" + punycode([]rune(l))
				break
			}
		}
	}
	return strings.Join(labels, ".")
}

func punycode(label []rune) string {
	const base, tmin, tmax = 36, 1, 26
	var out []byte
	for _, c := range label {
		if c < 0x80 {
			out = append(out, byte(c))
		}
	}
	basic := len(out)
	if basic > 0 {
		out = append(out, '-')
	}
	n, delta, bias := rune(0x80), 0, 72
	for h := basic; h < len(label); n++ {
		m := rune(0x10FFFF + 1)
		for _, c := range label {
			if c >= n && c < m {
				m = c
			}
		}
		delta += int(m-n) * (h + 1)
		n = m
		for _, c := range label {
			if c < n {
				delta++
			}
			if c != n {
				continue
			}
			q := delta
			for k := base; ; k += base {
				t := min(max(k-bias, tmin), tmax)
				if q < t {
					break
				}
				out = append(out, punyDigit(t+(q-t)%(base-t)))
				q = (q - t) / (base - t)
			}
			out = append(out, punyDigit(q))
			bias = punyAdapt(delta, h+1, h == basic)
			delta = 0
			h++
		}
		delta++
	}
	return string(out)
}

func punyDigit(d int) byte {
	if d < 26 {
		return byte('a' + d)
	}
	return byte('0' + d - 26)
}

func punyAdapt(delta, points int, first bool) int {
	if first {
		delta /= 700
	} else {
		delta /= 2
	}
	delta += delta / points
	k := 0
	for delta > (36-1)*26/2 {
		delta /= 36 - 1
		k += 36
	}
	return k + 36*delta/(delta+38)
}
