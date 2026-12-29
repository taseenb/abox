// Claude's stderr for the service's debug log, credentials masked.

/**
 * A text for the log with credentials masked: the exact secrets, an Anthropic key, a bearer token, and the value of an
 * Authorization or x-api-key header (the subset of agentd's masker, runner/src/mask.ts, a CLI error can repeat).
 */
export function maskLog(text: string, secrets: readonly string[] = []): string {
  let out = text;
  for (const secret of secrets) if (secret.length >= 8) out = out.split(secret).join("[MASKED]");
  return out
    .replace(/\bsk-ant-[A-Za-z0-9_-]{8,}/g, "[MASKED]")
    .replace(/(\bBearer[ \t]+)[A-Za-z0-9._~+/=-]{8,}/gi, "$1[MASKED]")
    .replace(/\b((?:Proxy-)?Authorization|x-api-key)([ \t]*[:=][ \t]*)[^\s"',;]+/gi, "$1$2[MASKED]");
}
