import { hostErrorOf } from "../src/http/errors.ts";

/** What the core is told of a failure (`hostErrorOf`): a rate limit, a rejected credential. */
export const isRateLimitError = (error: unknown): boolean => hostErrorOf(error).kind === "rate";
export const isAuthError = (error: unknown): boolean => hostErrorOf(error).kind === "auth";
