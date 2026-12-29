// The extension's own copy of the few @opencode/client types it reads, so it type-checks and its tests run without
// the client. The box loads the client at run time from its packages.npm pin (extension.json, /opt/abox/opencode/client/;
// opencode.ts' loadClient). The client's dist/promise/index.d.ts (2.4.1) is the authority; the names here are its names.

type Json = string | number | boolean | null | Json[] | { [x: string]: Json };
type Metadata = { [x: string]: Json };

interface ModelRef {
  id: string;
  providerID: string;
  variant?: string;
}

interface TokenUsageInfo {
  input: number;
  output: number;
  reasoning: number;
  cache: { read: number; write: number };
}

interface SessionStructuredError {
  type: string;
  message: string;
  status?: number;
  response?: { body: string };
  retryAfterMs?: number;
}

interface ServerInfo {
  version: string;
  pid: number;
}

interface ModelVariant {
  id: string;
}

export interface ModelInfo {
  id: string;
  providerID: string;
  name: string;
  variants: ModelVariant[];
  enabled: boolean;
  limit: { context: number; input?: number; output: number };
}

export interface SessionInfo {
  id: string;
  parentID?: string;
  projectID: string;
  agent?: string;
  model?: ModelRef;
  cost: number;
  tokens: TokenUsageInfo;
  outcome?: "succeeded" | "failed" | "interrupted";
  time: { created: number; updated: number; busy?: number; idle?: number; viewed?: number; archived?: number };
  title?: string;
  metadata?: Metadata;
  location: { directory: string };
}

interface MessageBase {
  id: string;
  metadata?: Metadata;
  time: { created: number; completed?: number };
}

interface SessionMessageUser extends MessageBase {
  type: "user";
  text: string;
}

interface SessionMessageSynthetic extends MessageBase {
  type: "synthetic";
  text: string;
  description?: string;
}

interface SessionMessageShell extends MessageBase {
  type: "shell";
  command: string;
  status: "running" | "exited" | "timeout" | "killed";
  output?: { output: string; cursor: number; size: number; truncated: boolean };
}

interface SessionMessageAssistantText {
  type: "text";
  text: string;
}

interface SessionMessageAssistantReasoning {
  type: "reasoning";
  text: string;
}

/** A tool's output part: text, or a file the extension reads by its name, uri and mime. */
type ToolContent = { type: "text"; text: string } | { type: "file"; uri: string; mime: string; name?: string | null };

interface SessionMessageAssistantTool {
  type: "tool";
  id: string;
  name: string;
  state:
    | { status: "streaming" | "running"; input?: { [x: string]: Json }; metadata?: Metadata }
    | { status: "completed"; input: { [x: string]: Json }; content: ToolContent[]; metadata?: Metadata }
    | { status: "error"; input: { [x: string]: Json }; error: SessionStructuredError; content?: ToolContent[]; metadata?: Metadata };
  time: { created: number; ran?: number; completed?: number };
}

export interface SessionMessageAssistant extends MessageBase {
  type: "assistant";
  agent: string;
  model: ModelRef;
  content: Array<SessionMessageAssistantText | SessionMessageAssistantReasoning | SessionMessageAssistantTool>;
  finish?: "stop" | "length" | "tool-calls" | "content-filter" | "error" | "unknown";
  cost?: number;
  tokens?: TokenUsageInfo;
  error?: SessionStructuredError;
}

export interface SessionMessageIdle extends MessageBase {
  type: "idle";
  outcome: "succeeded" | "failed" | "interrupted";
  error?: SessionStructuredError;
  cost?: number;
  tokens?: TokenUsageInfo;
}

/** The messages the extension does not read: switches, system and skill notes, compactions. */
interface SessionMessageOther extends MessageBase {
  type: "agent-switched" | "model-switched" | "location-switched" | "system" | "skill" | "compaction";
}

export type SessionMessageInfo =
  | SessionMessageUser
  | SessionMessageSynthetic
  | SessionMessageShell
  | SessionMessageAssistant
  | SessionMessageIdle
  | SessionMessageOther;

export interface PermissionRequest {
  id: string;
  sessionID: string;
  action: string;
  resources: string[];
  metadata?: Metadata;
  message?: string;
}

type Call<In, Out> = (input: In, requestOptions?: { signal?: AbortSignal }) => Promise<Out>;
type Listed<T> = { location: { directory: string }; data: T[] };

/** The client's calls the extension makes (`OpenCode.make`'s answer), each as the client declares it, narrowed to what is read. */
export interface OpenCodeClient {
  server: { info: (requestOptions?: { signal?: AbortSignal }) => Promise<ServerInfo> };
  plugin: { list: Call<{ location?: { directory: string } } | undefined, Listed<unknown>> };
  model: {
    list: Call<Record<string, unknown> | undefined, Listed<ModelInfo>>;
    default: Call<Record<string, unknown> | undefined, { location: { directory: string }; data: ModelInfo | null }>;
  };
  provider: { list: Call<Record<string, unknown> | undefined, unknown> };
  integration: { list: Call<Record<string, unknown> | undefined, unknown> };
  message: { list: Call<Record<string, unknown>, { data: SessionMessageInfo[]; cursor: { previous?: string | null; next?: string | null } }> };
  permission: {
    list: Call<{ sessionID: string }, PermissionRequest[]>;
    reply: Call<Record<string, unknown>, void>;
  };
  session: {
    create: Call<Record<string, unknown>, SessionInfo>;
    get: Call<{ sessionID: string }, SessionInfo>;
    list: Call<Record<string, unknown>, { data: SessionInfo[]; cursor: { previous?: string | null; next?: string | null } }>;
    prompt: Call<Record<string, unknown>, unknown>;
    remove: Call<{ sessionID: string }, void>;
    interrupt: Call<{ sessionID: string }, { interrupted: boolean }>;
    synthetic: Call<Record<string, unknown>, unknown>;
    context: Call<{ sessionID: string }, SessionMessageInfo[]>;
  };
}

/** The module the box loads (`OpenCode.make`): its constructor's options as the extension passes them. */
export interface ClientModule {
  OpenCode: { make(options: { baseUrl: string; headers?: Record<string, string>; fetch?: typeof globalThis.fetch }): OpenCodeClient };
}
