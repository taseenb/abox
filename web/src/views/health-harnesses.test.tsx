import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpHarnessStatus } from "@api/types";
import STATUS_JSON from "@golden/ops/harness-status.json";

import { Routes } from "@/lib/router";
import { done, opsBox, refused } from "@/test-ops";
import { renderView } from "@/test-render";

import { CHECKS_MESSAGE, HARNESSES_MESSAGE, HarnessesPage } from "./health-harnesses";

/** OpenCode for runs that name none, idle, on a sealed key; Claude installed, signed in, with a provider that has no key. */
const STATUS = STATUS_JSON as OpHarnessStatus;
const READS = ["harness.status"];
const [OPENCODE, CLAUDE] = STATUS.harnesses as [OpHarnessStatus["harnesses"][number], OpHarnessStatus["harnesses"][number]];

/** The answer with checks: Claude's rows that are not ok (the provider's key named by the doctor), none for OpenCode. */
const CHECKED: OpHarnessStatus = {
  ...STATUS,
  checked: true,
  harnesses: [
    OPENCODE,
    { ...CLAUDE, checks: [{ status: "warn", name: "provider openai", detail: "no key: run sudo abox provider login openai", harness: "claude-code" }, { status: "fail", name: "claude-code isolation", detail: "the agents' home is readable", harness: "claude-code" }] },
  ],
};

const renderTab = () => renderView(<Routes routes={[{ path: "/health/harnesses", element: <HarnessesPage /> }]} fallback={<p>no route</p>} />, "/health/harnesses");
const block = (name: string) => within(screen.getByRole("heading", { name: new RegExp(`^${name}`) }).closest("section") as HTMLElement);

/** The text of a harness's row: its description list is labelled by its name. */
function descriptionOf(list: string, label: string): string {
  const dl = screen.getByLabelText(list, { selector: "dl" });
  const term = within(dl).getByText(label, { selector: "dt" });
  return term.nextElementSibling?.textContent ?? "";
}

describe("the Harnesses tab", () => {
  it("shows each harness by name, the one for runs that name none marked, with its rows, and runs no checks until asked", async () => {
    const { count, sent } = opsBox({ "harness.status": () => done(STATUS) }, READS);
    renderTab();
    expect(await screen.findByText(new RegExp(HARNESSES_MESSAGE.slice(0, 40)))).toBeInTheDocument();
    expect(screen.getByText(new RegExp(CHECKS_MESSAGE.slice(0, 40)))).toBeInTheDocument();
    await screen.findByLabelText("OpenCode", { selector: "dl" });
    const headings = screen.getAllByRole("heading").map((h) => h.textContent);
    expect(headings.indexOf("OpenCode runs that name none")).toBeGreaterThan(-1);
    expect(headings.indexOf("OpenCode runs that name none")).toBeGreaterThan(headings.indexOf("Claude "));
    expect(descriptionOf("OpenCode", "Version")).toBe("1.4.2");
    expect(descriptionOf("OpenCode", "Service")).toBe("idle (starts on use) abox-opencode");
    expect(descriptionOf("OpenCode", "Your own sessions' server")).toBe("inactive abox-dev-opencode");
    expect(descriptionOf("OpenCode", "Credential")).toBe("key: deepseek");
    expect(descriptionOf("OpenCode", "Models")).toContain("lead = default");
    expect(descriptionOf("OpenCode", "Models")).toContain("reviewer deepseek/deepseek-v4-pro high");
    expect(descriptionOf("OpenCode", "Activity")).toBe("no session open · no run now, 3 ended today · $0.42 today");
    expect(descriptionOf("OpenCode", "Plugins")).toBe("hindsight");
    expect(descriptionOf("Claude", "Credential")).toBe("signed in (subscription) until 2027-01-01");
    expect(descriptionOf("Claude", "Service")).toBe("active abox-claude-code · 312.0 MB");
    expect(descriptionOf("Claude", "Pins")).toBe("@anthropic-ai/claude-code 2.1.3 installed 2.1.1");
    expect(descriptionOf("Claude", "Activity")).toBe("1 session open · 1 run now · $1.50 today");
    expect(descriptionOf("Claude", "Not wired")).toBe("memory · they give Claude nothing");
    // a cheap fact gone wrong says its fix; OpenCode has none
    expect(within(screen.getByRole("list", { name: "Claude's problems" })).getByText(/No key for openai/)).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "OpenCode's problems" })).toBeNull();
    expect(count("harness.status")).toBe(1);
    expect(sent[0]?.body).toEqual({});
    expect(screen.queryByRole("list", { name: "Claude's checks" })).toBeNull();
    expect(block("Claude").queryByText(/The doctor found nothing wrong/)).toBeNull();
  });

  it("runs the checks when asked: each harness's rows that are not ok, a missing key said once", async () => {
    let answer: (value: Response) => void = () => {};
    const { sent } = opsBox(
      { "harness.status": (body) => (body.checks === true ? (new Promise<Response>((resolve) => (answer = resolve)) as unknown as Response) : done(STATUS)) },
      READS,
    );
    renderTab();
    fireEvent.click(await screen.findByRole("button", { name: "Run the checks" }));
    expect(await screen.findByRole("button", { name: /Running the checks…/ })).toBeDisabled();
    expect(sent.map((s) => s.body)).toEqual([{}, { checks: true }]);
    answer(done(CHECKED));
    const checks = await screen.findByRole("list", { name: "Claude's checks" });
    expect(within(checks).getByText("claude-code isolation")).toBeInTheDocument();
    expect(within(checks).getByText("provider openai")).toBeInTheDocument();
    // the doctor names the missing key: the problem line does not say it again
    expect(screen.queryByRole("list", { name: "Claude's problems" })).toBeNull();
    expect(screen.getByText("The doctor found nothing wrong with OpenCode.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Run the checks again" })).toBeEnabled();
    expect(screen.getByText(/^Checked/)).toBeInTheDocument();
  });

  it("says a box with no harness, a harness with no model, a failed service, and an error in its words", async () => {
    let answer = done({ default: "", harnesses: [] });
    opsBox({ "harness.status": () => answer }, READS);
    const first = renderTab();
    expect(await screen.findByText("This box has no harness")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run the checks" })).toBeNull();
    first.unmount();

    const { credential, ...bare } = CLAUDE;
    expect(credential).toBeDefined(); // the fixture has one; this case drops it
    answer = done({ default: "opencode", harnesses: [{ ...bare, service: { unit: "abox-claude-code.service", state: "failed" }, missing_keys: [] }] });
    const second = renderTab();
    const problems = await screen.findByRole("list", { name: "Claude's problems" });
    expect(within(problems).getByText(/No model, so it runs nothing/)).toBeInTheDocument();
    expect(within(problems).getByText("Its service failed. The checks say why.")).toBeInTheDocument();
    expect(descriptionOf("Claude", "Credential")).toBe("none (no model)");
    second.unmount();

    // a sign-in that ended, or none: the date or the words, and its fix
    for (const [signin, words, problem] of [
      [{ state: "ended", ends_at: "2026-12-01T08:00:00Z" }, "sign-in ended on 2026-12-01", "Its sign-in ended on 2026-12-01. Run sudo abox harness login claude-code on the box."],
      [{ state: "none" }, "not signed in", "It is not signed in. Run sudo abox harness login claude-code on the box."],
    ] as const) {
      answer = done({ default: "opencode", harnesses: [{ ...CLAUDE, signin, missing_keys: [] }] });
      const view = renderTab();
      const listed = await screen.findByRole("list", { name: "Claude's problems" });
      expect(listed.textContent).toContain(problem);
      expect(descriptionOf("Claude", "Credential")).toBe(words);
      view.unmount();
    }

    answer = refused(502, "the admin helper did not answer in time", "failed");
    renderTab();
    await waitFor(() => expect(screen.getByText("the admin helper did not answer in time")).toBeInTheDocument());
    expect(screen.getByText("Could not read the harnesses")).toBeInTheDocument();
  });
});
