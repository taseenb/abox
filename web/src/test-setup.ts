import "@testing-library/jest-dom/vitest";
import { cleanup, configure } from "@testing-library/react";
import { afterEach, beforeEach, vi } from "vitest";

// jsdom does not implement these; the app calls them on navigation and theme changes.
Object.defineProperty(window, "scrollTo", { value: () => undefined, writable: true });
Object.defineProperty(window, "matchMedia", {
  writable: true,
  value: (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    addListener: () => undefined,
    removeListener: () => undefined,
    dispatchEvent: () => false,
  }),
});

// jsdom has no canvas: a chart or a figure draws nothing in a test
Object.defineProperty(HTMLCanvasElement.prototype, "getContext", { value: () => null, writable: true });

beforeEach(() => {
  window.history.replaceState(null, "", "/");
  try {
    window.localStorage.clear();
    window.sessionStorage.clear();
  } catch {
    // no storage in this environment
  }
});
afterEach(() => cleanup());

// The bounds fail a hang, not a busy machine: a test takes about a second alone and several under load (several
// agents' suites at once), and findBy and waitFor still return as soon as the page shows it.
vi.setConfig({ testTimeout: 30_000 });
configure({ asyncUtilTimeout: 10_000 });
