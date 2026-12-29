/**
 * The per-run override: `model=PROVIDER/MODEL[#VARIANT]` and `variant=VARIANT` on a run's command line,
 * and `harness=ID`, the harness the run starts on: parsed by the grammar (grammar.ts), resolved and answered
 * here, checked by the harness's `models` before the run is admitted (daemon/mentions.ts), never echoed when malformed.
 */
import type { ModelRef } from "./config.js";
import { publicText } from "./publictext.js";
import { inlineCode, NO_SCOPE, type PublicTextScope } from "./safetext.js";
import { truncate } from "./util.js";

/** The reply to a malformed `harness=`. */
export function harnessRefusalText(text: string, prefix: string): string {
  return `${text} Nothing was started; comment \`${prefix}\` again with a corrected \`harness=\`, or without it for the box's harness.`;
}

/** The reference the run's lead (and its builders) use: `variant=` alone keeps the lead's model. */
export function resolveOverride(parsed: { model?: string; variant?: string }, lead: ModelRef): string {
  const base = parsed.model ?? `${lead.providerID}/${lead.id}`;
  return parsed.variant !== undefined ? `${base.split("#")[0]}#${parsed.variant}` : base;
}

/** The reply to a malformed override. */
export function overrideRefusalText(text: string, prefix: string): string {
  return `${text} Nothing was started; comment \`${prefix}\` again with a corrected override, or without one for the box's models.`;
}

/** The reply to an override the harness cannot run: its detail as outside text, on one line. */
export function overrideProblemText(ref: string, detail: string, prefix: string, scope: PublicTextScope = NO_SCOPE): string {
  const said = publicText(detail, scope, { inline: true, prepare: (clean) => truncate(clean, 300) });
  return (
    `The model override ${inlineCode(ref)} cannot be used${said ? ` (${said})` : ""}, so nothing was started. ` +
    `\`abox model list\` on the box shows the models its harness can run; comment \`${prefix}\` again with another.`
  );
}
