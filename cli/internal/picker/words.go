package picker

import (
	"fmt"
	"math"
	"strconv"

	"github.com/taseenb/abox/cli/internal/box"
)

// PriceText: a model's price per million tokens, or "no price".
func PriceText(c *box.CatalogCost) string {
	if c == nil {
		return "no price"
	}
	return fmt.Sprintf("$%v in / $%v out per 1M tokens", c.Input, c.Output)
}

// CostText: a model's price as a table says it, "4/20" (in/out per 1M tokens), or "no price".
func CostText(c *box.CatalogCost) string {
	if c == nil {
		return "no price"
	}
	return fmt.Sprintf("%v/%v", c.Input, c.Output)
}

// KeyWord: a provider's key as the tables say it: sealed, the harness's sign-in, or no key.
func KeyWord(sealed, signIn bool) string {
	switch {
	case sealed:
		return "sealed"
	case signIn:
		return "sign-in"
	}
	return "no key"
}

// ContextText: a context window, short (1048576: "1M context"); "" none.
func ContextText(v any) string {
	if v == nil {
		return ""
	}
	n, err := strconv.ParseInt(fmt.Sprint(v), 10, 64)
	switch {
	case err != nil || n <= 0:
		return ""
	case n >= 1_000_000:
		return strconv.FormatFloat(math.Round(float64(n)/100_000)/10, 'f', -1, 64) + "M context"
	case n >= 1000:
		return fmt.Sprintf("%dK context", n/1000)
	}
	return fmt.Sprintf("%d context", n)
}
