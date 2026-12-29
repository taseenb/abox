// The key shapes a question is masked for before it leaves the browser (the ask), written from the Go list
// (cli/internal/mask/question.go) by TestTheWebsQuestionMaskIsThisOne, which fails when the two differ. Do not edit: run
// ABOX_GOLDEN_UPDATE=1 go test ./internal/mask/ in cli/.

/** What replaces each value masked. */
export const QUESTION_MASKED = "[masked]";

/** Each a known prefix with a run long enough that prose is never hit, or a value after what names it (the first group,
 * kept), applied in this order (Go's RE2 reads them alike). */
export const QUESTION_SHAPES: readonly string[] = [
  "-----BEGIN [A-Z ]*PRIVATE KEY[A-Z ]*-----[\\s\\S]*?(?:-----END [A-Z ]*PRIVATE KEY[A-Z ]*-----|$)",
  "(?:\\b|_)sk-[A-Za-z0-9_-]{20,}",
  "(?:\\b|_)gsk_[A-Za-z0-9]{20,}",
  "(?:\\b|_)xai-[A-Za-z0-9]{20,}",
  "(?:\\b|_)hf_[A-Za-z0-9]{30,}",
  "(?:\\b|_)pplx-[A-Za-z0-9]{20,}",
  "(?:\\b|_)gh[pousr]_[A-Za-z0-9]{30,}",
  "(?:\\b|_)github_pat_[A-Za-z0-9_]{30,}",
  "(?:\\b|_)glpat-[A-Za-z0-9_-]{20,}",
  "(?:\\b|_)xox[abprs]-[A-Za-z0-9-]{20,}",
  "(?:\\b|_)[rs]k_live_[A-Za-z0-9]{20,}",
  "((?:aws_secret_access_key|AWS_SECRET_ACCESS_KEY|[Ss]ecretAccessKey)[\"']?[ \\t]*[:=][ \\t]*[\"']?)[A-Za-z0-9/+]{40}",
  "(AKIA[0-9A-Z]{16}[ \\t,;:|\"'=]{1,8})[A-Za-z0-9/+]{40}",
  "(?:\\b|_)AKIA[0-9A-Z]{16}\\b",
  "(?:\\b|_)AIza[0-9A-Za-z_-]{35}",
];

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
