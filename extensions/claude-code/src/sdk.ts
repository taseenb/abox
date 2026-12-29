// The extension's own copy of the few Claude Agent SDK types it reads, so it type-checks and tests run without the SDK.
// The SDK's sdk.d.ts is the authority; the names here are its names.

type SettingSource = "user" | "project" | "local";

export interface AgentDefinition {
  description: string;
  prompt: string;
  tools?: string[];
  disallowedTools?: string[];
  model?: string;
  effort?: "low" | "medium" | "high" | "xhigh" | "max";
}

export interface PreToolUseInput {
  hook_event_name: "PreToolUse";
  tool_name: string;
  tool_input: unknown;
  tool_use_id: string;
  cwd?: string;
  /** BaseHookInput's: set only when the hook fires in a subagent, absent on the main thread. */
  agent_id?: string;
}

/** PostToolUseHookInput: a tool's call after it ran. */
interface PostToolUseInput extends Omit<PreToolUseInput, "hook_event_name"> {
  hook_event_name: "PostToolUse";
  tool_response?: unknown;
}



export type HookCallback = (input: PreToolUseInput, toolUseID: string | undefined, options: { signal: AbortSignal }) => Promise<Record<string, unknown>>;
/** A PostToolUse callback (the SDK passes each event's own input). */
export type PostHookCallback = (input: PostToolUseInput, toolUseID: string | undefined, options: { signal: AbortSignal }) => Promise<Record<string, unknown>>;

export interface QueryOptions {
  abortController?: AbortController;
  agents?: Record<string, AgentDefinition>;
  /** The tools that run without asking (under dontAsk, any other is denied); it does not restrict the set (`tools` does). */
  allowedTools?: string[];
  canUseTool?: (toolName: string, input: Record<string, unknown>, options: { signal: AbortSignal }) => Promise<{ behavior: "deny"; message: string; interrupt?: boolean }>;
  cwd?: string;
  /** Tools removed from the model's context. */
  disallowedTools?: string[];
  env?: Record<string, string | undefined>;
  /** By event: PreToolUse's callbacks take PreToolUseInput, PostToolUse's PostToolUseInput; the managed plugins' (plugins.ts) any event's input. */
  hooks?: Record<string, Array<{ matcher?: string; hooks: Array<HookCallback | PostHookCallback>; timeout?: number }>>;
  managedSettings?: Record<string, unknown>;
  /** MCP servers by name (the SDK's McpStdioServerConfig: the render's managed-mcp.json). */
  mcpServers?: Record<string, { type?: "stdio"; command: string; args?: string[]; env?: Record<string, string> }>;
  /** true: the model's output as it comes too (`stream_event` messages), the whole messages still after. */
  includePartialMessages?: boolean;
  /** The conversation turns before the query stops (a result `error_max_turns`). */
  maxTurns?: number;
  model?: string;
  effort?: "low" | "medium" | "high" | "xhigh" | "max";
  pathToClaudeCodeExecutable?: string;
  permissionMode?: "default" | "acceptEdits" | "bypassPermissions" | "plan" | "dontAsk" | "auto";
  /** false: the session is not saved to ~/.claude/projects (it cannot be resumed). */
  persistSession?: boolean;
  resume?: string;
  settingSources?: SettingSource[];
  /** The skills the main session lists (none: `[]`). */
  skills?: string[] | "all";
  stderr?: (data: string) => void;
  /** Only the `mcpServers` given run: no project, user or plugin MCP configuration. */
  strictMcpConfig?: boolean;
  systemPrompt?: string | { type: "preset"; preset: "claude_code"; append?: string };
  /** The base set of built-in tools: `[]` none, the preset all of Claude Code's. */
  tools?: string[] | { type: "preset"; preset: "claude_code" };
}

export interface ModelUsage {
  inputTokens: number;
  outputTokens: number;
  thinkingTokens?: number;
  cacheReadInputTokens: number;
  cacheCreationInputTokens: number;
  costUSD: number;
  /** The model's context window (tokens). */
  contextWindow?: number;
}

export interface ContentBlock {
  type: string;
  text?: string;
  id?: string;
  name?: string;
  input?: unknown;
  tool_use_id?: string;
  content?: unknown;
  is_error?: boolean;
}

/**
 * A partial message's event (SDKPartialAssistantMessage's `event`: the Messages API's stream event); the ask's stream
 * reads `content_block_delta` with a `text_delta`.
 */
interface StreamEvent {
  type: string;
  index?: number;
  delta?: { type: string; text?: string };
}

/** The messages the extension reads; any other `type` (status, hooks) is passed over. */
export type SDKMessage =
  | { type: "system"; subtype: string; session_id: string; model?: string; uuid?: string }
  | {
      type: "assistant";
      message: { id?: string; model?: string; content: ContentBlock[]; stop_reason?: string | null; usage?: Record<string, number> };
      parent_tool_use_id: string | null;
      error?: string;
      session_id: string;
      uuid: string;
    }
  | { type: "user"; message: { role: "user"; content: string | ContentBlock[] }; parent_tool_use_id: string | null; session_id: string; uuid?: string }
  | { type: "stream_event"; event: StreamEvent; parent_tool_use_id: string | null; session_id: string; uuid?: string }
  | {
      type: "result";
      subtype: string;
      is_error: boolean;
      num_turns: number;
      stop_reason?: string | null;
      result?: string;
      errors?: string[];
      total_cost_usd: number;
      modelUsage: Record<string, ModelUsage>;
      session_id: string;
      uuid?: string;
    }
  | { type: string; session_id?: string };

/** query()'s answer: the messages as they come; `interrupt` stops the turn. */
export interface Query extends AsyncIterable<SDKMessage> {
  interrupt?(): Promise<void>;
}

export type QueryFn = (params: { prompt: string; options?: QueryOptions }) => Query;
