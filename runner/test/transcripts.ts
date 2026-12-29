import { readFileSync } from "node:fs";
import { join } from "node:path";

import type { ContentPart, Message, ToolCall } from "../src/contracts.js";
import { neutralMessage, neutralTool } from "./harness-fixtures.js";

// The recorded transcripts (fixtures/README.md). A file holds what a message or a call says, a call's output as its
// text; every other field is empty.
type WrittenCall = Partial<Omit<ToolCall, "output">> & { name: string; output?: string };
type Written = Partial<Omit<Message, "tools">> & Pick<Message, "id" | "kind"> & { tools?: WrittenCall[] };

export interface TranscriptSession {
  id: string;
  agent: string;
  parent: string | null;
}

const read = <T>(path: string): T => JSON.parse(readFileSync(join(import.meta.dirname, "fixtures", path), "utf8")) as T;

export const textPart = (text: string): ContentPart => ({ type: "text", text, name: null, uri: null, mime: null });

const messagesOf = (list: Written[], session: string): Message[] => list.map(({ tools, ...said }) => neutralMessage({
  ...said, session, tools: (tools ?? []).map(({ output, ...call }) => neutralTool({ ...call, output: output === undefined ? [] : [textPart(output)] })),
}));

/** The lead's session of a reviewed run, and its sessions. */
export function reviewTranscript(name: string): { sessions: TranscriptSession[]; lead: Message[] } {
  const { sessions, lead } = read<{ sessions: TranscriptSession[]; lead: Written[] }>(`review/${name}.json`);
  return { sessions, lead: messagesOf(lead, "ses_lead") };
}

/** The sessions of one delivered run. */
export const trailSessions = (): Array<TranscriptSession & { model: string }> => read("trail/sessions.json");

export type TrailAgent = "triage" | "lead" | "builder" | "reviewer";

export const trailTranscript = (agent: TrailAgent): Message[] =>
  messagesOf(read<{ messages: Written[] }>(`trail/${agent}.json`).messages, `ses_${agent}`);

/** The lead while it waits for the builder: its last message is still open, with no text yet. */
export function leadInProgress(): Message[] {
  const messages = trailTranscript("lead").slice(0, 7);
  const open = messages.pop() as Message;
  return [...messages, neutralMessage({ id: open.id, kind: open.kind, session: open.session, model: open.model, agent: open.agent, time: { created: open.time.created, completed: null } })];
}
