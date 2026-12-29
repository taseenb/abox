import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { DiffView } from "@api/types";

import { fakeApi, json } from "@/test-server";
import { runDetail } from "@/test-data";
import { renderView } from "@/test-render";

import { RunDiff } from "./run-diff";

const TEXT = [
  "diff --git a/src/login.ts b/src/login.ts",
  "--- a/src/login.ts",
  "+++ b/src/login.ts",
  "@@ -1,2 +1,2 @@",
  " const a = 1;",
  "-redirect('/');",
  '+redirect("<script>alert(1)</script>");',
  "diff --git a/README.md b/README.md",
  "--- a/README.md",
  "+++ b/README.md",
  "@@ -1 +1 @@",
  "+<img src=x onerror=alert(2)>",
  "",
].join("\n");

const diffView = (patch: Partial<DiffView> = {}): DiffView => ({ run_id: "run-1", stored: true, truncated: false, reason: null, files: 2, added: 14, removed: 3, text: TEXT, ...patch });

const section = () => screen.getByRole("heading", { name: "Changes" }).closest("section") as HTMLElement;

describe("RunDiff", () => {
  it("shows the change's size, its files and its text, one section a file, lines classed", async () => {
    const asked = fakeApi({ "/api/runs/run-1/diff": () => json(200, diffView()) });
    renderView(<RunDiff detail={runDetail({ paths: { list: ["src/login.ts", "README.md"], more: 0 } })} />);
    expect(await screen.findByLabelText("The change to src/login.ts")).toBeInTheDocument();
    expect(asked).toContain("/api/runs/run-1/diff");
    expect(within(section()).getByText(/^2 files/).textContent).toBe("2 files · +14 −3");
    expect(within(screen.getByRole("list", { name: "Changed files" })).getAllByRole("listitem").map((item) => item.textContent)).toEqual(["src/login.ts", "README.md"]);
    const login = screen.getByLabelText("The change to src/login.ts");
    const kinds = [...login.querySelectorAll("[data-kind]")].map((line) => line.getAttribute("data-kind"));
    expect(kinds).toEqual(["meta", "meta", "meta", "hunk", "context", "del", "add"]);
    expect(login.querySelector('[data-kind="add"]')).toHaveClass("text-success");
    expect(login.querySelector('[data-kind="del"]')).toHaveClass("text-destructive");
  });

  it("draws the text as text: markup in a change is never markup", async () => {
    fakeApi({ "/api/runs/run-1/diff": () => json(200, diffView()) });
    const { container } = renderView(<RunDiff detail={runDetail()} />);
    expect(await screen.findByText('+redirect("<script>alert(1)</script>");')).toBeInTheDocument();
    expect(screen.getByText("+<img src=x onerror=alert(2)>")).toBeInTheDocument();
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
  });

  it("opens the first ten files and folds the rest", async () => {
    const text = Array.from({ length: 12 }, (_, i) => `diff --git a/f${i} b/f${i}\n@@ -1 +1 @@\n+x\n`).join("");
    fakeApi({ "/api/runs/run-1/diff": () => json(200, diffView({ text })) });
    const { container } = renderView(<RunDiff detail={runDetail()} />);
    await screen.findByLabelText("The change to f0");
    const details = [...container.querySelectorAll("details")];
    expect(details).toHaveLength(12);
    expect(details.map((d) => d.open)).toEqual([...Array<boolean>(10).fill(true), false, false]);
  });

  it("says when part of the change was left out", async () => {
    fakeApi({ "/api/runs/run-1/diff": () => json(200, diffView({ truncated: true })) });
    renderView(<RunDiff detail={runDetail()} />);
    expect(await screen.findByText("Part of the change was left out: the box keeps its first 256 KiB.")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Part of the change was left out");
  });

  it("says the text was pruned with the trail", async () => {
    fakeApi({ "/api/runs/run-1/diff": () => json(200, diffView({ stored: false, reason: "pruned", text: "" })) });
    renderView(<RunDiff detail={runDetail()} />);
    expect(await screen.findByText("The text was deleted when the trail was pruned.")).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Changed files" })).toBeInTheDocument();
  });

  it("says why the text was not stored", async () => {
    fakeApi({ "/api/runs/run-1/diff": () => json(200, diffView({ stored: false, reason: "existing change", files: null, added: null, removed: null, text: "" })) });
    renderView(<RunDiff detail={runDetail({ paths: null }, { diff: { files: null, added: null, removed: null, stored: false } })} />);
    expect(await screen.findByText("The text was not stored: existing change.")).toBeInTheDocument();
    expect(within(section()).getByText("files not counted")).toBeInTheDocument();
  });

  it("lists twenty paths and counts the rest, the ones the ledger left out among them", () => {
    fakeApi({});
    const list = Array.from({ length: 25 }, (_, i) => `src/file${i}.ts`);
    renderView(<RunDiff detail={runDetail({ paths: { list, more: 5 } }, { diff: null })} />);
    const items = within(screen.getByRole("list", { name: "Changed files" })).getAllByRole("listitem");
    expect(items).toHaveLength(21);
    expect(items[20]).toHaveTextContent("and 10 more");
    expect(within(section()).getByText("30 files")).toBeInTheDocument();
  });

  it("asks for no text when the ledger has no diff, and shows nothing for a run with no change", () => {
    const asked = fakeApi({});
    const { container } = renderView(<RunDiff detail={runDetail({ paths: null }, { diff: null })} />);
    expect(container).toBeEmptyDOMElement();
    expect(asked).not.toContain("/api/runs/run-1/diff");
  });

  it("says when the text could not be read", async () => {
    fakeApi({ "/api/runs/run-1/diff": () => json(500, { error: "boom" }) });
    renderView(<RunDiff detail={runDetail()} />);
    // LoadFailed: the failure is an alert, its title and the box's words
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Could not read the change");
    expect(alert).toHaveTextContent("boom");
  });
});
