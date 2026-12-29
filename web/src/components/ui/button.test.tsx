import { render, screen } from "@testing-library/react";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

import { Button } from "./button";

/**
 * The main button is solid ink: one thing per view. A toggle's pressed state is a state, not the view's main action: a
 * raised ground with ink words and an edge, beside the muted words of a toggle that is off.
 */

const SRC = join(import.meta.dirname, "..", "..");
const sources = (dir: string): string[] =>
  readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return sources(path);
    return /\.tsx$/.test(name) && !/\.test\.tsx$/.test(name) ? [path] : [];
  });

/** Each `<Button …>` opening tag's text, up to its children or its end. */
const buttons = (text: string): string[] =>
  text
    .split(/<Button\b/)
    .slice(1)
    .map((rest) => rest.slice(0, rest.search(/\n\s*>|^\s*>|\/>|<\/Button>/m) + 1));

describe("Button", () => {
  it("draws the main action in solid ink and a pressed toggle on the raised ground", () => {
    render(
      <>
        <Button>Save</Button>
        <Button variant="pressed" aria-pressed>
          agentd
        </Button>
      </>,
    );
    expect(screen.getByRole("button", { name: "Save" })).toHaveClass("bg-primary");
    const toggle = screen.getByRole("button", { name: "agentd" });
    expect(toggle).toHaveClass("bg-raised", "text-foreground", "border-input");
    expect(toggle).not.toHaveClass("bg-primary");
  });

  it("never draws a toggle's pressed state as the main action", () => {
    const toggles = sources(SRC).flatMap((file) =>
      buttons(readFileSync(file, "utf8"))
        .filter((tag) => tag.includes("aria-pressed"))
        .map((tag) => ({ file: relative(SRC, file), tag })),
    );
    expect(toggles.length).toBeGreaterThanOrEqual(2);
    expect(toggles.filter(({ tag }) => !/variant=\{[^}]*"pressed"/.test(tag) || /"default"/.test(tag))).toEqual([]);
  });
});
