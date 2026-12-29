/** The core's acknowledgement of a work item in its channel (the source's reaction); its replies go through `post.ts`. */
import { errorMessage } from "../util.js";
import type { Deps } from "./deps.js";
import { eventsOf, type Incoming } from "./items.js";

export async function acknowledge(d: Deps, incoming: Incoming): Promise<void> {
  try {
    await eventsOf(d, incoming.item.source).ack({ id: incoming.item.id });
  } catch (error) {
    if (d.backoff.noteHostFailure("reaction", error)) return;
    d.log({
      level: "warn",
      msg: "could not react to a mention",
      repo: incoming.comment.repo,
      comment: incoming.comment.ref,
      error: errorMessage(error),
    });
  }
}
