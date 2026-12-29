import { useQuery } from "@tanstack/react-query";
import { LogOut, Menu, PanelLeftClose, PanelLeftOpen, Search, X } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";

import { Badge } from "@brand/parts/badge";
import { Wordmark } from "@brand/parts/wordmark";

import { AskLauncher } from "@/components/ask/ask-launcher";
import { StandbySwitch } from "@/components/controls/standby-switch";
import { NowProvider } from "@/components/time";
import { buttonVariants } from "@/components/ui/button";
import { IconButton } from "@/components/ui/controls";
import { SyncedInput } from "@/components/ui/fields";
import { api } from "@/lib/api";
import { BoxInfoContext, readBoxContext, type BoxInfo } from "@/lib/box";
import { cn } from "@/lib/cn";
import { KIND_ICONS } from "@/lib/icons";
import { MotionProvider, MotionToggle } from "@/lib/motion";
import { Link, matchPath, navigateTo, useLocation } from "@/lib/router";
import { useSession } from "@/lib/session";
import { ThemeToggle } from "@/lib/theme";

import { BoxSwitcher } from "./box-switcher";
import { LiveStatus } from "./live-status";

/** The sidebar in two groups: what the agents do, then the box itself. One icon per kind (lib/icons.ts). */
const NAV_GROUPS = [
  {
    label: "Monitor",
    items: [
      { to: "/", label: "Overview", icon: KIND_ICONS.overview },
      { to: "/swarm", label: "Swarm", icon: KIND_ICONS.swarm },
      { to: "/runs", label: "Runs", icon: KIND_ICONS.runs },
      { to: "/tasks", label: "Tasks", icon: KIND_ICONS.tasks },
      { to: "/stats", label: "Statistics", icon: KIND_ICONS.stats },
      { to: "/search", label: "Search", icon: KIND_ICONS.search },
      { to: "/logs", label: "Logs", icon: KIND_ICONS.logs },
    ],
  },
  {
    label: "Box",
    items: [
      { to: "/health", label: "Health", icon: KIND_ICONS.health },
      { to: "/config", label: "Configuration", icon: KIND_ICONS.config },
      { to: "/settings", label: "Settings", icon: KIND_ICONS.settings },
      { to: "/ask", label: "Ask", icon: KIND_ICONS.ask },
    ],
  },
] as const;

const SIDEBAR_KEY = "abox-web-sidebar";
function readCollapsed(): boolean {
  try {
    return window.localStorage.getItem(SIDEBAR_KEY) === "collapsed";
  } catch {
    return false;
  }
}

export const isActive = (to: string, pathname: string): boolean => (to === "/" ? pathname === "/" : pathname === to || pathname.startsWith(`${to}/`));

function HeaderSearch() {
  const { pathname, search } = useLocation();
  const current = pathname === "/search" ? (new URLSearchParams(search).get("q") ?? "") : "";
  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const q = String(new FormData(event.currentTarget).get("q") ?? "").trim();
    if (q !== "") navigateTo(`/search?q=${encodeURIComponent(q)}`);
  };
  return (
    <form role="search" onSubmit={onSubmit} className="relative hidden max-w-xs flex-1 md:block">
      <label className="sr-only" htmlFor="header-search">
        Search runs and trails
      </label>
      <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted-foreground" />
      <SyncedInput id="header-search" name="q" type="search" value={current} placeholder="Search runs and trails" className="h-8 border-line bg-raised/60 pl-8 shadow-none" />
    </form>
  );
}

export function AppShell({ children }: { children: ReactNode }) {
  const { pathname } = useLocation();
  const { logout } = useSession();
  const [collapsed, setCollapsed] = useState(readCollapsed);
  // the drawer belongs to the page it was opened on: a navigation closes it (state adjusted while rendering)
  const [drawerPath, setDrawerPath] = useState<string | null>(null);
  if (drawerPath !== null && drawerPath !== pathname) setDrawerPath(null);
  const drawer = drawerPath === pathname;
  const openButton = useRef<HTMLButtonElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  const returnFocus = useRef(false);
  const closeDrawer = useCallback(() => {
    returnFocus.current = true;
    setDrawerPath(null);
  }, []);
  const main = useRef<HTMLElement>(null);
  const first = useRef(true);
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: 60_000 });
  const [stored] = useState(readBoxContext);
  const hostname = meta.data?.box.hostname ?? "";
  const box = useMemo<BoxInfo>(() => ({ ...stored, name: stored.box ?? (hostname === "" ? null : hostname) }), [stored, hostname]);

  useEffect(() => {
    if (first.current) {
      first.current = false;
      return;
    }
    main.current?.focus({ preventScroll: true });
  }, [pathname]);
  useEffect(() => {
    if (drawer) closeButton.current?.focus();
    else if (returnFocus.current) {
      returnFocus.current = false;
      openButton.current?.focus();
    }
  }, [drawer]);
  useEffect(() => {
    if (!drawer) return;
    const onKey = (event: KeyboardEvent) => event.key === "Escape" && closeDrawer();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [drawer, closeDrawer]);

  const toggleCollapsed = () => {
    const next = !collapsed;
    setCollapsed(next);
    try {
      window.localStorage.setItem(SIDEBAR_KEY, next ? "collapsed" : "expanded");
    } catch {
      // no storage: the choice lasts until the page reloads
    }
  };

  const iconButton = buttonVariants({ variant: "ghost", size: "icon-sm" });
  return (
    <BoxInfoContext.Provider value={box}>
      <MotionProvider box={box.name}>
        <NowProvider ms={5000}>
          <a href="#main" className="sr-only z-50 rounded-sm bg-background px-3 py-2 text-body focus:not-sr-only focus:fixed focus:top-2 focus:left-2">
            Skip to content
          </a>
          <div className="flex min-h-svh">
            {drawer ? <div aria-hidden="true" className="fixed inset-0 z-30 bg-black/40 backdrop-blur-xs md:hidden" onClick={closeDrawer} /> : null}
            <aside
              id="sidebar"
              className={cn(
                "fixed inset-y-0 left-0 z-40 flex w-60 shrink-0 flex-col border-r bg-sidebar transition-[transform,visibility] md:sticky md:top-0 md:h-svh md:translate-x-0 md:transition-[width]",
                // off screen: its links leave the tab order and the accessibility tree (below md only)
                drawer ? "translate-x-0" : "-translate-x-full max-md:invisible",
                collapsed && "md:w-14",
              )}
            >
              <div className={cn("flex h-14 items-center justify-between gap-2 px-4", collapsed && "md:justify-center md:px-0")}>
                {/* the brand's badge and wordmark; collapsed, the badge alone, the wordmark still the link's name */}
                <Link to="/" className="flex items-center gap-2 rounded-md text-foreground">
                  <Badge className="size-5.5 shrink-0" />
                  <Wordmark className={cn("h-4.5 w-auto", collapsed && "md:sr-only")} />
                </Link>
                <IconButton ref={closeButton} icon={X} label="Close menu" size="lg" tooltip={false} className="md:hidden" onClick={closeDrawer} />
              </div>
              <nav aria-label="Main" className="flex-1 space-y-4 px-2 py-3">
                {NAV_GROUPS.map((group) => (
                  <div key={group.label} className="space-y-1">
                    <p className={cn("px-2 pb-1 text-label font-medium text-muted-foreground", collapsed && "md:sr-only")}>{group.label}</p>
                    {group.items.map(({ to, label, icon: Icon }) => {
                      const active = isActive(to, pathname);
                      return (
                        <Link
                          key={to}
                          to={to}
                          {...(active ? { "aria-current": "page" as const } : {})}
                          title={collapsed ? label : undefined}
                          className={cn(
                            "relative flex h-8 items-center gap-2 rounded-lg px-2 text-meta font-medium text-muted-foreground transition-colors hover:bg-raised hover:text-foreground",
                            active && "bg-raised text-foreground",
                            collapsed && "md:justify-center md:px-0",
                          )}
                        >
                          <Icon aria-hidden="true" className="size-4 shrink-0" strokeWidth={active ? 2.25 : 1.75} />
                          <span className={cn(collapsed && "md:sr-only")}>{label}</span>
                        </Link>
                      );
                    })}
                  </div>
                ))}
              </nav>
              <div className={cn("flex items-center gap-1 border-t px-2 py-2 sm:max-md:hidden", collapsed && "md:flex-col")}>
                {/* on a phone the header has no room for these: the drawer carries them */}
                <span className="flex gap-1 sm:hidden">
                  <MotionToggle className={iconButton} />
                  <ThemeToggle className={iconButton} />
                </span>
                <IconButton
                  icon={collapsed ? PanelLeftOpen : PanelLeftClose}
                  label={collapsed ? "Expand the sidebar" : "Collapse the sidebar"}
                  aria-expanded={!collapsed}
                  aria-controls="sidebar"
                  onClick={toggleCollapsed}
                  className="max-md:hidden"
                />
              </div>
            </aside>

            <div className="flex min-w-0 flex-1 flex-col" inert={drawer}>
              <header className="sticky top-0 z-20 flex h-14 items-center gap-2 border-b bg-background/80 px-4 backdrop-blur-xl backdrop-saturate-150 md:gap-3 md:px-6">
                <IconButton
                  ref={openButton}
                  icon={Menu}
                  label="Open menu"
                  size="lg"
                  tooltip={false}
                  className="md:hidden"
                  aria-expanded={drawer}
                  aria-controls="sidebar"
                  onClick={() => setDrawerPath(pathname)}
                />
                {/* below md the sidebar is off screen: the header carries the badge; from md the sidebar's row does */}
                <Link to="/" className="shrink-0 rounded-md md:hidden">
                  <Badge label="abox" className="size-5.5" />
                </Link>
                <BoxSwitcher />
                <HeaderSearch />
                <div className="ml-auto flex min-w-0 items-center gap-2">
                  <LiveStatus />
                  <StandbySwitch />
                  <span aria-hidden="true" className="mx-1 hidden h-5 w-px bg-border sm:block" />
                  {/* the Ask page is the panel: there the header has neither its button nor its key */}
                  {matchPath("/ask", pathname) !== null ? null : <AskLauncher />}
                  <MotionToggle className={cn(iconButton, "max-sm:hidden")} />
                  <ThemeToggle className={cn(iconButton, "max-sm:hidden")} />
                  <IconButton icon={LogOut} label="Sign out" onClick={() => void logout()} />
                </div>
              </header>
              <main id="main" ref={main} tabIndex={-1} className="flex-1 outline-none">
                <div className="mx-auto w-full max-w-page px-4 py-6 md:px-8 md:py-8">{children}</div>
              </main>
              <footer className="border-t">
                <div className="mx-auto flex w-full max-w-page flex-wrap items-center gap-x-6 gap-y-1 px-4 py-4 text-label text-muted-foreground md:px-8">
                  <p className="flex items-center gap-2">
                    <span className="font-mono">abox {meta.data?.version ?? ""}</span>
                    {box.name !== null ? (
                      <>
                        <span aria-hidden="true" className="text-border">
                          /
                        </span>
                        <span className="font-mono">{box.name}</span>
                      </>
                    ) : null}
                  </p>
                  <p>Every change made here is in the audit trail.</p>
                  {import.meta.env.DEV ? (
                    <Link to="/look" className="ml-auto rounded-sm hover:text-foreground">
                      Look
                    </Link>
                  ) : null}
                </div>
              </footer>
            </div>
          </div>
        </NowProvider>
      </MotionProvider>
    </BoxInfoContext.Provider>
  );
}
