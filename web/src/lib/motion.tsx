import { Zap, ZapOff } from "lucide-react";
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";

/** Kept per box in localStorage; off whatever it says when the system asks for reduced motion. */

const KEY = "abox-web-motion";

export const motionKey = (box: string | null): string => (box === null || box === "" ? KEY : `${KEY}:${box}`);

function readSetting(key: string): boolean {
  try {
    return window.localStorage.getItem(key) !== "off";
  } catch {
    return true;
  }
}

const reducedQuery = (): MediaQueryList | null =>
  typeof window.matchMedia === "function" ? window.matchMedia("(prefers-reduced-motion: reduce)") : null;

export interface MotionValue {
  on: boolean;
  setting: boolean;
  reduced: boolean;
  toggle: () => void;
}

const MotionContext = createContext<MotionValue>({ on: false, setting: false, reduced: false, toggle: () => {} });

export function MotionProvider({ box, children }: { box: string | null; children: ReactNode }) {
  const key = motionKey(box);
  const [stored, setStored] = useState(() => ({ key, on: readSetting(key) }));
  if (stored.key !== key) setStored({ key, on: readSetting(key) });
  const [reduced, setReduced] = useState(() => reducedQuery()?.matches ?? false);
  useEffect(() => {
    const query = reducedQuery();
    if (query === null) return;
    const onChange = (event: MediaQueryListEvent) => setReduced(event.matches);
    query.addEventListener("change", onChange);
    return () => query.removeEventListener("change", onChange);
  }, []);
  const on = stored.on && !reduced;
  useEffect(() => {
    document.documentElement.dataset.motion = on ? "on" : "off";
  }, [on]);
  const toggle = useCallback(() => {
    setStored((current) => {
      const next = { key: current.key, on: !current.on };
      try {
        window.localStorage.setItem(current.key, next.on ? "on" : "off");
      } catch {
        // no storage: the choice lasts until the page reloads
      }
      return next;
    });
  }, []);
  const value = useMemo(() => ({ on, setting: stored.on, reduced, toggle }), [on, stored.on, reduced, toggle]);
  return <MotionContext.Provider value={value}>{children}</MotionContext.Provider>;
}

export const useMotion = (): MotionValue => useContext(MotionContext);

export function MotionToggle({ className }: { className?: string }) {
  const { setting, reduced, toggle } = useMotion();
  const Icon = setting && !reduced ? Zap : ZapOff;
  const label = reduced ? "Motion: off because the system asks for reduced motion" : `Motion: ${setting ? "on" : "off"}. Turn it ${setting ? "off" : "on"}`;
  return (
    <button type="button" onClick={toggle} disabled={reduced} aria-pressed={setting && !reduced} aria-label={label} title={label} className={className}>
      <Icon aria-hidden="true" className="size-4" />
    </button>
  );
}
