package render

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var usdPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?([eE][-+]?[0-9]+)?$`)

// USD: dollars with cents, four places under a cent so a small spend does not read as free ("?" when unusable).
func USD(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return "?"
	}
	if v > 0 && v < 0.01 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

func USDString(s string) string {
	if !usdPattern.MatchString(s) {
		return "?"
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return "?"
	}
	return USD(v)
}

// USDVsLimit is "$0.42 / $15.00", or "$0.42 / no limit" when the cap is empty, zero or negative.
func USDVsLimit(spent, limit string) string {
	if f, err := strconv.ParseFloat(limit, 64); limit == "" || (err == nil && f <= 0) {
		return USDString(spent) + " / no limit"
	}
	return USDString(spent) + " / " + USDString(limit)
}

var iecUnits = [...]string{"", "Ki", "Mi", "Gi", "Ti", "Pi", "Ei"}

// Bytes is `numfmt --to=iec-i --suffix=B`: it rounds up, so a size never shows smaller; a negative size prints plain.
func Bytes(n int64) string {
	if n < 0 {
		return strconv.FormatInt(n, 10) + "B"
	}
	if n < 1024 {
		return strconv.FormatInt(n, 10) + "B"
	}
	value := big.NewInt(n)
	unit := big.NewInt(1)
	k := 0
	for k < len(iecUnits)-1 {
		next := new(big.Int).Lsh(unit, 10)
		if value.Cmp(next) < 0 {
			break
		}
		unit = next
		k++
	}
	ceilDiv := func(a, b *big.Int) int64 {
		q, r := new(big.Int).QuoRem(a, b, new(big.Int))
		if r.Sign() != 0 {
			q.Add(q, big.NewInt(1))
		}
		return q.Int64()
	}
	var text string
	if value.Cmp(new(big.Int).Mul(unit, big.NewInt(10))) < 0 {
		tenths := ceilDiv(new(big.Int).Mul(value, big.NewInt(10)), unit)
		if tenths < 100 {
			text = fmt.Sprintf("%d.%d", tenths/10, tenths%10)
		} else {
			text = "10"
		}
	} else {
		whole := ceilDiv(value, unit)
		if whole >= 1024 && k < len(iecUnits)-1 {
			k++
			text = "1.0"
		} else {
			text = strconv.FormatInt(whole, 10)
		}
	}
	return text + iecUnits[k] + "B"
}

func Age(seconds int64) string {
	switch {
	case seconds < 60:
		if seconds < 0 {
			seconds = 0
		}
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm", seconds/60)
	default:
		return fmt.Sprintf("%dh%02dm", seconds/3600, seconds%3600/60)
	}
}

func AgeSince(ts string, now time.Time) string {
	if ts == "" {
		return ""
	}
	t, ok := ParseTimestamp(ts)
	if !ok {
		return ""
	}
	return Age(now.Unix() - t.Unix())
}

func ParseTimestamp(ts string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, ts); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ShellWord is s as one shell word, single-quoted unless plain, for a command a hint prints to paste (a path may hold a
// space).
func ShellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./:=@%+-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
