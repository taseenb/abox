package mask

import (
	"regexp"
	"strings"
)

// What a question asked of abox (`abox ask`, the web's ask) is masked for before it leaves the client or the browser,
// and again by the operation on the box: values that look like a key, each a known prefix with a run long enough that
// prose is never hit, or a value with no prefix right after what names it (a shape's first group, kept). QuestionShapes is the one list: the web's copy (web/src/lib/mask.ts) is written from it and held
// equal by TestTheWebsQuestionMaskIsThisOne. Each shape is read alike by Go's RE2 and JavaScript (no lookaround, ASCII
// \b, [\s\S] for any character, $ the text's end).

// QuestionMasked replaces each value masked in a question.
const QuestionMasked = "[masked]"

// glued is where a key's prefix may start: at a word's start, or glued to a name by an underscore (MY_sk-...), which
// stays (Question keeps it).
const glued = `(?:\b|_)`

// QuestionShapes are applied in this order.
var QuestionShapes = []string{
	// a PEM or PGP private key block, to its end, or the text's end when it was cut
	`-----BEGIN [A-Z ]*PRIVATE KEY[A-Z ]*-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY[A-Z ]*-----|$)`,
	// a model provider's API key: sk-ant-..., sk-proj-..., sk-...; gsk_, xai-, hf_, pplx-
	glued + `sk-[A-Za-z0-9_-]{20,}`,
	glued + `gsk_[A-Za-z0-9]{20,}`,
	glued + `xai-[A-Za-z0-9]{20,}`,
	glued + `hf_[A-Za-z0-9]{30,}`,
	glued + `pplx-[A-Za-z0-9]{20,}`,
	// a code host's tokens: ghp_, gho_, ghu_, ghs_, ghr_; github_pat_; glpat-
	glued + `gh[pousr]_[A-Za-z0-9]{30,}`,
	glued + `github_pat_[A-Za-z0-9_]{30,}`,
	glued + `glpat-[A-Za-z0-9_-]{20,}`,
	// a chat workspace's tokens: xoxb-, xoxp-, xoxa-, xoxr-, xoxs-
	glued + `xox[abprs]-[A-Za-z0-9-]{20,}`,
	// a payment service's live keys: sk_live_, rk_live_
	glued + `[rs]k_live_[A-Za-z0-9]{20,}`,
	// a cloud's secret access key (40 characters, no prefix, like a commit id): only after its name, or after its key
	// id, which the next shape masks
	`((?:aws_secret_access_key|AWS_SECRET_ACCESS_KEY|[Ss]ecretAccessKey)["']?[ \t]*[:=][ \t]*["']?)[A-Za-z0-9/+]{40}`,
	`(AKIA[0-9A-Z]{16}[ \t,;:|"'=]{1,8})[A-Za-z0-9/+]{40}`,
	// a cloud's access key id and API key
	glued + `AKIA[0-9A-Z]{16}\b`,
	glued + `AIza[0-9A-Za-z_-]{35}`,
}

var questionShapes = func() []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(QuestionShapes))
	for i, shape := range QuestionShapes {
		out[i] = regexp.MustCompile(shape)
	}
	return out
}()

// Question is s with each value that looks like a key replaced by QuestionMasked, and how many were.
func Question(s string) (string, int) {
	n := 0
	for _, re := range questionShapes {
		s = re.ReplaceAllStringFunc(s, func(key string) string {
			n++
			if m := re.FindStringSubmatch(key); len(m) > 1 && m[1] != "" {
				return m[1] + QuestionMasked // what names the value stays
			}
			if strings.HasPrefix(key, "_") {
				return "_" + QuestionMasked
			}
			return QuestionMasked
		})
	}
	return s, n
}
