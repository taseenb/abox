package mask_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/mask"
)

// Fake keys, split so that no committed line looks like one (the secrets guard).
var (
	anthropicKey = "sk-" + "ant-api03-" + strings.Repeat("Ab3_x-", 16)
	projectKey   = "sk-" + "proj-" + strings.Repeat("Zy9", 16)
	hostToken    = "ghp" + "_" + strings.Repeat("aB3d", 9)
	finePAT      = "github" + "_pat_" + strings.Repeat("11AB_cd", 12)
	labToken     = "glpat" + "-" + strings.Repeat("xY2_", 5)
	chatToken    = "xox" + "b-1234567890-" + strings.Repeat("Ab3", 8)
	cloudKeyID   = "AKIA" + "IOSFODNN7EXAMPLE"
	cloudAPIKey  = "AIza" + strings.Repeat("Sy0_-", 7)
	pemBlock     = "-----BEGIN " + "RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\nq83nR\n-----END " + "RSA PRIVATE KEY-----"
	pgpBlock     = "-----BEGIN " + "PGP PRIVATE KEY BLOCK-----\n\nlQOYBGZ\n=Ab3c\n-----END " + "PGP PRIVATE KEY BLOCK-----"
	groqKey      = "gsk" + "_" + strings.Repeat("Ab3d", 13)
	xaiKey       = "xai" + "-" + strings.Repeat("Ab3d", 20)
	hubToken     = "hf" + "_" + strings.Repeat("AbcDe", 7)
	pplxKey      = "pplx" + "-" + strings.Repeat("Ab3d", 12)
	liveKey      = "sk" + "_live_" + strings.Repeat("Ab3d", 6)
	restrictKey  = "rk" + "_live_" + strings.Repeat("Ab3d", 6)
	cloudSecret  = strings.Join([]string{"wJalrXUtnFEMI", "K7MDENG", "bPxRfiCYEXAMPLEKEY"}, "/")
	commitID     = strings.Repeat("3f2c8a1e9b", 4)
)

// Each key shape is masked; the near misses (prose, short runs, public blocks, digests) stay as they are.
func TestQuestionMasksTheKeyShapesAndNothingElse(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		n              int
	}{
		{"a provider's key", "my key is " + anthropicKey + ", why does it fail?", "my key is [masked], why does it fail?", 1},
		{"a project key", "OPENAI_API_KEY=" + projectKey, "OPENAI_API_KEY=[masked]", 1},
		{"a code host token", "token " + hostToken + ".", "token [masked].", 1},
		{"a fine-grained token", finePAT, "[masked]", 1},
		{"a code host token (another host)", "use " + labToken, "use [masked]", 1},
		{"a chat token", "(" + chatToken + ")", "([masked])", 1},
		{"a cloud key id", "id " + cloudKeyID + " here", "id [masked] here", 1},
		{"a cloud API key", "key=" + cloudAPIKey, "key=[masked]", 1},
		{"a PEM private key", "this one:\n" + pemBlock + "\nis it right?", "this one:\n[masked]\nis it right?", 1},
		{"a PEM key cut short", "this one:\n" + pemBlock[:40] + "\nMIIE", "this one:\n[masked]", 1},
		{"two keys", anthropicKey + " and " + hostToken, "[masked] and [masked]", 2},
		{"a PGP private key", "mine:\n" + pgpBlock + "\nok?", "mine:\n[masked]\nok?", 1},
		{"a catalog provider's keys", "groq " + groqKey + ", xai " + xaiKey + ", hub " + hubToken + ", pplx " + pplxKey, "groq [masked], xai [masked], hub [masked], pplx [masked]", 4},
		{"a payment service's live keys", liveKey + " " + restrictKey, "[masked] [masked]", 2},
		{"a key glued to a name", "MY_" + projectKey + " GROQ_" + groqKey, "MY_[masked] GROQ_[masked]", 2},
		{"a cloud secret after its name", "aws_secret_access_key = " + cloudSecret + "\nregion = us-east-1", "aws_secret_access_key = [masked]\nregion = us-east-1", 1},
		{"a cloud secret in the environment", `export AWS_SECRET_ACCESS_KEY="` + cloudSecret + `"`, `export AWS_SECRET_ACCESS_KEY="[masked]"`, 1},
		{"a cloud secret in JSON", `{"AccessKeyId": "` + cloudKeyID + `", "SecretAccessKey": "` + cloudSecret + `"}`, `{"AccessKeyId": "[masked]", "SecretAccessKey": "[masked]"}`, 2},
		{"a cloud secret after its key id", cloudKeyID + "," + cloudSecret, "[masked],[masked]", 2},
		// near misses: never prose
		{"a library's name", "sk-learn or scikit-learn?", "sk-learn or scikit-learn?", 0},
		{"a word ending in sk", "the ask-" + strings.Repeat("abcdefghij", 3) + " flag", "the ask-" + strings.Repeat("abcdefghij", 3) + " flag", 0},
		{"a short sk- run", "sk-" + strings.Repeat("a", 19), "sk-" + strings.Repeat("a", 19), 0},
		{"a short token", "ghp" + "_" + strings.Repeat("a", 29), "ghp" + "_" + strings.Repeat("a", 29), 0},
		{"a prefix alone", "what is a ghp" + "_ token, or github" + "_pat_?", "what is a ghp" + "_ token, or github" + "_pat_?", 0},
		{"a key id too long", "AKIA" + strings.Repeat("X", 17), "AKIA" + strings.Repeat("X", 17), 0},
		{"a key id too short", "AKIA" + strings.Repeat("X", 15), "AKIA" + strings.Repeat("X", 15), 0},
		{"a short chat token", "xoxb-short", "xoxb-short", 0},
		{"a public key", "-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----", "-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----", 0},
		{"a certificate", "-----BEGIN CERTIFICATE-----\nMIIC", "-----BEGIN CERTIFICATE-----\nMIIC", 0},
		{"a PGP public key", "-----BEGIN PGP PUBLIC KEY BLOCK-----\nmQIN", "-----BEGIN PGP PUBLIC KEY BLOCK-----\nmQIN", 0},
		{"a model's name", "xai-grok-code-fast-1 or hf_hub_download?", "xai-grok-code-fast-1 or hf_hub_download?", 0},
		{"a short provider run", "gsk" + "_" + strings.Repeat("a", 19) + " hf" + "_" + strings.Repeat("a", 29), "gsk" + "_" + strings.Repeat("a", 19) + " hf" + "_" + strings.Repeat("a", 29), 0},
		{"a word ending in a prefix", "the task-" + strings.Repeat("abcdefghij", 3) + " or ask_live_" + strings.Repeat("abcdefghij", 3), "the task-" + strings.Repeat("abcdefghij", 3) + " or ask_live_" + strings.Repeat("abcdefghij", 3), 0},
		{"a digest", "sha256:" + strings.Repeat("0a1b2c3d", 8), "sha256:" + strings.Repeat("0a1b2c3d", 8), 0},
		{"a uuid", "run 3f2c8a1e-9b7d-4c6e-8f0a-1b2c3d4e5f60", "run 3f2c8a1e-9b7d-4c6e-8f0a-1b2c3d4e5f60", 0},
		{"a commit id", "fixed in " + commitID + ", see " + commitID[:12], "fixed in " + commitID + ", see " + commitID[:12], 0},
		{"a 40-character run alone", "value " + cloudSecret + " here", "value " + cloudSecret + " here", 0},
		{"a secret's name alone", "where does aws_secret_access_key = go?", "where does aws_secret_access_key = go?", 0},
		{"the mask itself", "[masked]", "[masked]", 0},
	} {
		got, n := mask.Question(c.in)
		if got != c.want || n != c.n {
			t.Errorf("%s: %q, %d; want %q, %d", c.name, got, n, c.want, c.n)
		}
	}
}

// webMaskTS is web/src/lib/mask.ts: the shapes and the function that applies them as Question does.
func webMaskTS(t *testing.T) string {
	t.Helper()
	var shapes bytes.Buffer
	enc := json.NewEncoder(&shapes)
	enc.SetEscapeHTML(false)
	var b strings.Builder
	b.WriteString(`// The key shapes a question is masked for before it leaves the browser (the ask), written from the Go list
// (cli/internal/mask/question.go) by TestTheWebsQuestionMaskIsThisOne, which fails when the two differ. Do not edit: run
// ABOX_GOLDEN_UPDATE=1 go test ./internal/mask/ in cli/.

/** What replaces each value masked. */
export const QUESTION_MASKED = ` + quoted(t, mask.QuestionMasked) + `;

/** Each a known prefix with a run long enough that prose is never hit, or a value after what names it (the first group,
 * kept), applied in this order (Go's RE2 reads them alike). */
export const QUESTION_SHAPES: readonly string[] = [
`)
	for _, shape := range mask.QuestionShapes {
		shapes.Reset()
		if err := enc.Encode(shape); err != nil {
			t.Fatal(err)
		}
		b.WriteString("  " + strings.TrimSuffix(shapes.String(), "\n") + ",\n")
	}
	b.WriteString(`];

/** The question with each value that looks like a key masked, and how many were (Go's mask.Question). */
export function maskQuestion(question: string): { text: string; masked: number } {
  let masked = 0;
  let text = question;
  for (const shape of QUESTION_SHAPES) {
    text = text.replace(new RegExp(shape, "g"), (key: string, kept: unknown) => {
      masked += 1;
      // what names a value with no prefix (a shape's first group) stays
      if (typeof kept === "string" && kept !== "") return kept + QUESTION_MASKED;
      // a key glued to a name (MY_sk-...) keeps the name's underscore
      return key.startsWith("_") ? "_" + QUESTION_MASKED : QUESTION_MASKED;
    });
  }
  return { text, masked };
}
`)
	return b.String()
}

func quoted(t *testing.T, s string) string {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The web masks a question before it leaves the browser with the same shapes: its file is written from this list.
func TestTheWebsQuestionMaskIsThisOne(t *testing.T) {
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "web", "src", "lib", "mask.ts"))
	if err != nil {
		t.Fatal(err)
	}
	got := webMaskTS(t)
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := clitest.ReadGolden(t, path)
	if err != nil {
		t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 writes it)", err)
	}
	if got != string(want) {
		t.Errorf("%s is not the Go list's (ABOX_GOLDEN_UPDATE=1 go test ./internal/mask/ writes it):\n%s", path, got)
	}
}
