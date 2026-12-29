import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { resolveTheme, ThemeProvider, ThemeToggle } from "./theme";

describe("resolveTheme", () => {
  it("follows the system only in system mode", () => {
    expect(resolveTheme("system", true)).toBe("dark");
    expect(resolveTheme("system", false)).toBe("light");
    expect(resolveTheme("light", true)).toBe("light");
    expect(resolveTheme("dark", false)).toBe("dark");
  });
});

describe("ThemeProvider", () => {
  const app = (
    <ThemeProvider>
      <ThemeToggle />
    </ThemeProvider>
  );

  it("starts on the system theme, cycles system, light, dark, applies the class and remembers", () => {
    render(app);
    const button = screen.getByRole("button");
    expect(button).toHaveAccessibleName("Theme: system. Switch to light");
    expect(document.documentElement).not.toHaveClass("dark");
    fireEvent.click(button); // light
    expect(button).toHaveAccessibleName("Theme: light. Switch to dark");
    fireEvent.click(button); // dark
    expect(document.documentElement).toHaveClass("dark");
    expect(window.localStorage.getItem("abox-web-theme")).toBe("dark");
    fireEvent.click(button); // system again
    expect(document.documentElement).not.toHaveClass("dark");
  });

  it("sets data-theme with the class, for brand/css/", () => {
    render(app);
    const root = document.documentElement;
    const button = screen.getByRole("button");
    expect(root).toHaveAttribute("data-theme", "light"); // system, and jsdom's system is light
    fireEvent.click(button); // light
    expect(root).toHaveAttribute("data-theme", "light");
    expect(root).not.toHaveClass("dark");
    fireEvent.click(button); // dark
    expect(root).toHaveAttribute("data-theme", "dark");
    expect(root).toHaveClass("dark");
    fireEvent.click(button); // system again
    expect(root).toHaveAttribute("data-theme", "light");
    expect(root).not.toHaveClass("dark");
  });

  it("reads a stored choice and ignores a junk one", () => {
    window.localStorage.setItem("abox-web-theme", "dark");
    const first = render(app);
    expect(document.documentElement).toHaveClass("dark");
    first.unmount();
    document.documentElement.classList.remove("dark");
    window.localStorage.setItem("abox-web-theme", "purple");
    render(app);
    expect(screen.getByRole("button")).toHaveAccessibleName("Theme: system. Switch to light");
  });

  it("still works when storage throws", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    render(app);
    fireEvent.click(screen.getByRole("button"));
    expect(screen.getByRole("button")).toHaveAccessibleName("Theme: light. Switch to dark");
  });
});
