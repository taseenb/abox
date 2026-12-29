import { useQueryClient } from "@tanstack/react-query";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { ApiUnreachable, LoginFailed, NotLoggedIn, SessionExpired, Splash } from "@/components/states";

import { api, ApiFailure, onUnauthorized } from "./api";
import { type BoxContext, parseFragment, readBoxContext, saveBoxContext } from "./box";
import { OPENED_BY_LOGIN } from "./open-to";
import { navigateTo } from "./router";

/** The grant token is in the URL fragment so the page load, a proxy or a log never sends it to a server. It is removed
 * from the address bar first and traded for the HttpOnly cookie with one `POST /api/login`. A link works once. */

export type SessionState =
  | { status: "loading" }
  | { status: "authenticated"; expiresAt: string | null }
  | { status: "anonymous" }
  | { status: "expired" }
  | { status: "unreachable" }
  | { status: "login-failed"; reason: "invalid" | "rate-limited" | "unavailable"; retryAfter?: number };

function loginFailure(error: unknown): SessionState {
  if (error instanceof ApiFailure) {
    if (error.kind === "unreachable") return { status: "unreachable" };
    if (error.kind === "rate-limited") return { status: "login-failed", reason: "rate-limited", ...(error.retryAfter !== undefined ? { retryAfter: error.retryAfter } : {}) };
    if (error.kind === "unauthorized") return { status: "login-failed", reason: "invalid" };
  }
  return { status: "login-failed", reason: "unavailable" };
}

async function fetchSession(): Promise<SessionState> {
  try {
    const session = await api.session();
    return session.authenticated ? { status: "authenticated", expiresAt: session.expires_at } : { status: "anonymous" };
  } catch {
    return { status: "unreachable" };
  }
}

/** Any website can link here. Until its grant logs in, a link that is not the tab's own client's replaces nothing. */
function trusted(context: BoxContext): boolean {
  const saved = readBoxContext();
  return (saved.box === null && saved.switch === null) || (saved.switch !== null && saved.switch.token === context.switch?.token);
}

export async function bootSession(): Promise<SessionState> {
  const fragment = parseFragment(window.location.hash);
  if (fragment !== null) {
    // out of the address bar, the history entry and any screenshot before the request is even sent
    navigateTo(`${window.location.pathname}${window.location.search}`, { replace: true });
    if (fragment.context !== null && trusted(fragment.context)) saveBoxContext(fragment.context);
  }
  const grant = fragment?.grant ?? null;
  if (grant !== null) {
    if (grant === "") return { status: "login-failed", reason: "invalid" };
    try {
      await api.login(grant);
    } catch (error) {
      return loginFailure(error);
    }
    if (fragment?.context) saveBoxContext(fragment.context);
    if (fragment?.to === undefined && window.location.pathname === "/login") navigateTo("/", { replace: true });
  }
  // abox web --open's page (a task's, an extension's op form or its page), checked by parseFragment; its entry is
  // marked as the login's, which alone opens the op form: a link without a grant opens the page, not the form
  if (fragment?.to !== undefined) navigateTo(fragment.to, { replace: true, ...(grant !== null ? { state: OPENED_BY_LOGIN } : {}) });
  return fetchSession();
}

interface SessionValue {
  state: SessionState;
  retry: () => void;
  logout: () => Promise<void>;
}
const SessionContext = createContext<SessionValue | null>(null);

export function SessionProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<SessionState>({ status: "loading" });
  const queryClient = useQueryClient();
  // Development mounts effects twice, and a login link works once: the boot must run once per page.
  const started = useRef(false);
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    void bootSession().then(setState);
  }, []);
  useEffect(() => {
    const onHashChange = () => {
      if (parseFragment(window.location.hash) === null) return;
      setState({ status: "loading" });
      void bootSession().then(setState);
    };
    window.addEventListener("hashchange", onHashChange);
    return () => window.removeEventListener("hashchange", onHashChange);
  }, []);
  useEffect(() => onUnauthorized(() => setState((current) => (current.status === "authenticated" ? { status: "expired" } : current))), []);
  useEffect(() => {
    if (state.status !== "authenticated" && state.status !== "loading") queryClient.clear();
  }, [state.status, queryClient]);
  const retry = useCallback(() => {
    setState({ status: "loading" });
    void fetchSession().then(setState);
  }, []);
  const logout = useCallback(async () => {
    try {
      await api.logout();
    } catch {
      // logged out here either way
    }
    setState({ status: "anonymous" });
  }, []);
  const value = useMemo(() => ({ state, retry, logout }), [state, retry, logout]);
  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

export function useSession(): SessionValue {
  const value = useContext(SessionContext);
  if (value === null) throw new Error("useSession needs a SessionProvider");
  return value;
}

export function SessionGate({ children }: { children: ReactNode }) {
  const { state, retry } = useSession();
  switch (state.status) {
    case "loading":
      return <Splash />;
    case "authenticated":
      return <>{children}</>;
    case "anonymous":
      return <NotLoggedIn />;
    case "expired":
      return <SessionExpired />;
    case "unreachable":
      return <ApiUnreachable onRetry={retry} />;
    case "login-failed":
      return <LoginFailed reason={state.reason} retryAfter={state.retryAfter} />;
  }
}
