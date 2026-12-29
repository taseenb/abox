import { Monitor, Moon, Sun } from "lucide-react";
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";

/** Kept in localStorage, never a cookie (the only cookie is the HttpOnly session). */

export type ThemeMode = "light" | "dark" | "system";
const KEY = "abox-web-theme";
const ORDER: ThemeMode[] = ["system", "light", "dark"];

export const resolveTheme = (mode: ThemeMode, systemDark: boolean): "light" | "dark" => (mode === "system" ? (systemDark ? "dark" : "light") : mode);

function readMode(): ThemeMode {
  try {
    const value = window.localStorage.getItem(KEY);
    return value === "light" || value === "dark" || value === "system" ? value : "system";
  } catch {
    return "system";
  }
}

interface ThemeValue {
  mode: ThemeMode;
  resolved: "light" | "dark";
  setMode: (mode: ThemeMode) => void;
  cycle: () => void;
}
const ThemeContext = createContext<ThemeValue | null>(null);

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [mode, setModeState] = useState<ThemeMode>(readMode);
  const [systemDark, setSystemDark] = useState(() => window.matchMedia("(prefers-color-scheme: dark)").matches);
  useEffect(() => {
    const query = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = (event: MediaQueryListEvent) => setSystemDark(event.matches);
    query.addEventListener("change", onChange);
    return () => query.removeEventListener("change", onChange);
  }, []);
  const resolved = resolveTheme(mode, systemDark);
  // the class for Tailwind's dark variant and the components; data-theme for brand/css/ (its tokens and parts)
  useEffect(() => {
    document.documentElement.classList.toggle("dark", resolved === "dark");
    document.documentElement.dataset.theme = resolved;
  }, [resolved]);
  const setMode = useCallback((next: ThemeMode) => {
    setModeState(next);
    try {
      window.localStorage.setItem(KEY, next);
    } catch {
      // no storage: the choice lasts until the page reloads
    }
  }, []);
  const cycle = useCallback(() => setMode(ORDER[(ORDER.indexOf(mode) + 1) % ORDER.length] as ThemeMode), [mode, setMode]);
  const value = useMemo(() => ({ mode, resolved, setMode, cycle }), [mode, resolved, setMode, cycle]);
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useTheme(): ThemeValue {
  const value = useContext(ThemeContext);
  if (value === null) throw new Error("useTheme needs a ThemeProvider");
  return value;
}

export function useResolvedTheme(): "light" | "dark" {
  const value = useContext(ThemeContext);
  return value?.resolved ?? (document.documentElement.classList.contains("dark") ? "dark" : "light");
}

const ICONS = { system: Monitor, light: Sun, dark: Moon } as const;

export function ThemeToggle({ className }: { className?: string }) {
  const { mode, cycle } = useTheme();
  const Icon = ICONS[mode];
  const next = ORDER[(ORDER.indexOf(mode) + 1) % ORDER.length];
  return (
    <button type="button" onClick={cycle} aria-label={`Theme: ${mode}. Switch to ${next}`} title={`Theme: ${mode}`} className={className}>
      <Icon aria-hidden="true" className="size-4" />
    </button>
  );
}
