/** GitHub's source's channel steps behind trigger@1's `prepare`, `shown`, `open` and `reopen`; a failure is a HostError. */
import type { TaskState } from "../../contracts/trigger@1/types.ts";
import type { GitHub } from "../api/client.ts";
import { asHost, splitRef } from "../http/errors.ts";
import { ALL_LABELS, STATUS_LABEL } from "./labels.ts";

type ChannelClient = Pick<GitHub, "listLabels" | "createLabel" | "openIssuesWithLabel" | "threadStates" | "reopenIssue">;

/** The repository's labels exist, made when missing (`label list`, then `label create` for each missing). */
export function prepareLabels(gh: ChannelClient, slug: string): Promise<void> {
  return asHost(async () => {
    let existing = new Set<string>();
    try {
      existing = await gh.listLabels(slug);
    } catch {
      // Creating a label that already exists is tolerated; listing is only an optimisation.
    }
    for (const label of ALL_LABELS) {
      if (existing.has(label.name)) continue;
      await gh.createLabel(slug, label.name, label.color, label.description);
    }
  });
}

/** The open issues with the state's label (`issue list --label`); none for a state without one. */
export async function threadsShowing(gh: ChannelClient, slug: string, state: TaskState): Promise<string[]> {
  const label = STATUS_LABEL[state];
  if (!label) return [];
  return (await asHost(() => gh.openIssuesWithLabel(slug, label))).map((issue) => `${slug}#${issue.number}`);
}

/**
 * The threads asked that are closed (one GraphQL call per repository and 100), closed iff CLOSED: a merged pull
 * request is not, nor a number GitHub does not resolve. A thread not GitHub's refuses the request before any call.
 */
export async function threadsClosed(gh: ChannelClient, threads: readonly string[]): Promise<string[]> {
  const bySlug = new Map<string, Array<{ thread: string; number: number }>>();
  for (const thread of threads) {
    const { slug, number } = splitRef(thread, "thread");
    bySlug.set(slug, [...(bySlug.get(slug) ?? []), { thread, number }]);
  }
  const closed: string[] = [];
  for (const [slug, asked] of bySlug) {
    const states = await asHost(() => gh.threadStates(slug, asked.map((one) => one.number)));
    for (const { thread, number } of asked) if (states.get(number) === "CLOSED" && !closed.includes(thread)) closed.push(thread);
  }
  return closed;
}

/** The thread's issue opened again (an open one stays open); a pull request is refused, never reopened. */
export async function reopenThread(gh: ChannelClient, thread: string): Promise<void> {
  const { slug, number } = splitRef(thread, "thread");
  await asHost(() => gh.reopenIssue(slug, number));
}
