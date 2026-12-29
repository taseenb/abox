/** A run's model override from its item's text (`../override.ts`), checked by the harness before the run is admitted. */
import { overrideProblemText, overrideRefusalText, resolveOverride } from "../override.js";
import { parseOverride } from "../grammar.js";
import type { ResolvedThread } from "../route.js";
import type { Deps } from "./deps.js";
import { publicScope } from "./links.js";
import type { ChosenHarness } from "./runharness.js";
import { recordOf } from "./threads.js";

/**
 * The item's override, resolved against the run's harness's lead model and asked of that harness (agent-harness@1
 * `models`, the lead's and builders' roles) before anything is admitted: who may start a run may pick its model.
 */
export async function overrideOf(
  d: Deps,
  message: string,
  thread: ResolvedThread,
  harness: Pick<ChosenHarness, "client" | "lead">,
): Promise<{ kind: "none" } | { kind: "set"; fields: { override: string; unpriced?: true } } | { kind: "refused"; text: string }> {
  const prefix = d.config.mentions.prefix;
  const parsed = parseOverride(message);
  if (parsed.kind === "none") return parsed;
  if (parsed.kind === "refused") return { kind: "refused", text: overrideRefusalText(parsed.text, prefix) };
  const lead = harness.lead;
  if (!lead) throw new Error("no usable model: model work must not start");
  const ref = resolveOverride(parsed, lead);
  const { problems, unpriced } = await harness.client.models({ roles: { lead: ref, builder: ref } });
  const first = problems[0];
  if (first === undefined) return { kind: "set", fields: { override: ref, ...(unpriced?.includes(ref) ? { unpriced: true } : {}) } };
  return { kind: "refused", text: overrideProblemText(ref, first.detail, prefix, await publicScope(d, thread.repo, recordOf(d, thread)?.project)) };
}
