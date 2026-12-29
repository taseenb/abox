import { createContext, useContext, useEffect, useMemo, useSyncExternalStore, type AnchorHTMLAttributes, type MouseEvent, type ReactNode } from "react";


export interface Location {
  pathname: string;
  search: string;
  hash: string;
  /** The history entry's state, as a navigateTo gave it (a string), or null: what put the page there. */
  state: string | null;
}

const NAVIGATE_EVENT = "abox:navigate";

function subscribe(onChange: () => void): () => void {
  window.addEventListener("popstate", onChange);
  window.addEventListener(NAVIGATE_EVENT, onChange);
  return () => {
    window.removeEventListener("popstate", onChange);
    window.removeEventListener(NAVIGATE_EVENT, onChange);
  };
}
const href = (): string => `${window.location.pathname}${window.location.search}${window.location.hash}`;
const entryState = (): string | null => (typeof window.history.state === "string" ? window.history.state : null);
// The snapshot is a string so that React compares by value: the href, then the entry's state after a newline (which no
// href holds).
const snapshot = (): string => {
  const state = entryState();
  return state === null ? href() : `${href()}\n${state}`;
};

// No URL literal anywhere in the bundle but the ones tests/web-dist.test.sh allows: relative targets resolve against the
// page.
function parseLocation(shot: string): Location {
  const at = shot.indexOf("\n");
  const url = new URL(at < 0 ? shot : shot.slice(0, at), window.location.href);
  return { pathname: url.pathname, search: url.search, hash: url.hash, state: at < 0 ? null : shot.slice(at + 1) };
}

export interface NavigateOptions {
  replace?: boolean;
  /** The entry's state (useLocation's `state`): only the page's own code sets one, never a link. */
  state?: string;
}

export function navigateTo(to: string, options: NavigateOptions = {}): void {
  const url = new URL(to, window.location.href);
  if (url.origin !== window.location.origin) return;
  const next = `${url.pathname}${url.search}${url.hash}`;
  const state = options.state ?? null;
  if (next === href() && state === entryState()) return;
  const pathChanged = url.pathname !== window.location.pathname;
  if (options.replace) window.history.replaceState(state, "", next);
  else window.history.pushState(state, "", next);
  window.dispatchEvent(new Event(NAVIGATE_EVENT));
  if (pathChanged) window.scrollTo(0, 0);
}

const RouterContext = createContext<boolean>(false);

export function RouterProvider({ children }: { children: ReactNode }) {
  return <RouterContext.Provider value={true}>{children}</RouterContext.Provider>;
}

export function useLocation(): Location {
  const inRouter = useContext(RouterContext);
  if (!inRouter) throw new Error("useLocation needs a RouterProvider");
  const href = useSyncExternalStore(subscribe, snapshot, () => "/");
  return useMemo(() => parseLocation(href), [href]);
}

export function matchPath(pattern: string, path: string): Record<string, string> | null {
  const clean = (p: string) => (p.length > 1 ? p.replace(/\/+$/, "") : p);
  const want = clean(pattern).split("/");
  const have = clean(path).split("/");
  if (want.length !== have.length) return null;
  const params: Record<string, string> = {};
  for (let i = 0; i < want.length; i += 1) {
    const w = want[i] as string;
    const h = have[i] as string;
    if (w.startsWith(":")) {
      if (h === "") return null;
      try {
        params[w.slice(1)] = decodeURIComponent(h);
      } catch {
        return null;
      }
    } else if (w !== h) {
      return null;
    }
  }
  return params;
}

export interface RouteDef {
  path: string;
  element: ReactNode;
}

const ParamsContext = createContext<Record<string, string>>({});
export const useParams = (): Record<string, string> => useContext(ParamsContext);

export function Routes({ routes, fallback }: { routes: RouteDef[]; fallback: ReactNode }) {
  const { pathname } = useLocation();
  for (const route of routes) {
    const params = matchPath(route.path, pathname);
    if (params !== null) return <ParamsContext.Provider value={params}>{route.element}</ParamsContext.Provider>;
  }
  return <>{fallback}</>;
}

export interface LinkProps extends Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> {
  to: string;
  replace?: boolean;
}

export function Link({ to, replace, onClick, target, ...rest }: LinkProps) {
  const { pathname } = useLocation();
  const handle = (event: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(event);
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    if (target !== undefined && target !== "_self") return;
    event.preventDefault();
    navigateTo(to, { replace: replace ?? false });
  };
  const here = matchPath(new URL(to, window.location.href).pathname, pathname) !== null && !to.includes("?");
  return <a {...rest} {...(here ? { "aria-current": "page" as const } : {})} href={to} target={target} onClick={handle} />;
}

export function Redirect({ to }: { to: string }) {
  useEffect(() => navigateTo(to, { replace: true }), [to]);
  return null;
}
