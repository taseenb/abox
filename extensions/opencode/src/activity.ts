// A run's activity for agent-harness@1's `cost`: each session's last message, tool call or tool result, a call
// still running counting as now up to the bound the render sets (`mcp.timeout.execution`, CALL_BOUND_MS). An idle
// session's is its `time.updated`; a busy one's also reads its newest message (`order: "desc"`, one message: OpenCode
// 2.4.1's `session.message.list` serves newest first with it), as OpenCode may not move `time.updated` per tool part.
import { activityOf } from "../contracts/agent-harness@1/activity.ts";
import type { OpenCodeClient, SessionInfo, SessionMessageInfo } from "./client.ts";

const finite = (value: unknown): value is number => typeof value === "number" && Number.isFinite(value);

/** A message's newest time (its own and its tool parts') and the starts of its tool calls still running. */
export function messageTimes(message: SessionMessageInfo): { newest: number; running: number[] } {
  let newest = Math.max(0, ...[message.time?.created, message.time?.completed].filter(finite));
  const running: number[] = [];
  if (message.type !== "assistant") return { newest, running };
  for (const part of message.content) {
    if (part.type !== "tool") continue;
    newest = Math.max(newest, ...[part.time?.created, part.time?.ran, part.time?.completed].filter(finite));
    const start = part.time?.ran ?? part.time?.created;
    if (part.state.status === "running" && finite(start)) running.push(start);
  }
  return { newest, running };
}

/** One session's activity (ms), or none without a time; a failed read of its newest message leaves its own time. */
async function sessionActivity(client: OpenCodeClient, info: SessionInfo, busy: boolean, now: number): Promise<number | null> {
  const own = [info.time?.updated, info.time?.created].find(finite);
  let newest = own ?? 0;
  let running: number[] = [];
  if (busy) {
    try {
      const listed = await client.message.list({ sessionID: info.id, order: "desc", limit: 1 });
      const last = listed.data[0];
      if (last !== undefined) {
        const times = messageTimes(last);
        newest = Math.max(newest, times.newest);
        running = times.running;
      }
    } catch {
      // the session's own time stands: the activity never fails `cost`
    }
  }
  if (own === undefined && newest === 0 && running.length === 0) return null;
  return activityOf(newest, running, now);
}

/** The tree's activity, by session id: the busy sessions' newest messages are read together. */
export async function treeActivity(
  client: OpenCodeClient,
  sessions: readonly { info: SessionInfo; busy: boolean }[],
  now: number,
): Promise<Record<string, number>> {
  const read = await Promise.all(sessions.map(async ({ info, busy }) => [info.id, await sessionActivity(client, info, busy, now)] as const));
  return Object.fromEntries(read.filter((entry): entry is readonly [string, number] => entry[1] !== null));
}
