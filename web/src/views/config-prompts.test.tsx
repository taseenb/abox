import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpPlanned, OpPromptBackups, OpPrompts, OpPromptText } from "@api/types";
import BACKUPS_JSON from "@golden/ops/prompt-backups.json";
import CORRECT_JSON from "@golden/ops/prompt-read-correct.json";
import REVIEWER_JSON from "@golden/ops/prompt-read-reviewer.json";
import PROMPT_PLAN_JSON from "@golden/ops/prompt-write-plan.json";
import PROMPTS_JSON from "@golden/ops/prompts-list.json";

import { renderView } from "@/test-render";
import { applied, DIGEST, NOTICE, plan, READS } from "@/test-config";
import { clickIn, dialogReady, done, opsBox, refused, row, STALE, toneOf } from "@/test-ops";

import { ConfigPromptsPage } from "./config-prompts";

const PROMPTS = PROMPTS_JSON as OpPrompts;
const CORRECT = CORRECT_JSON as OpPromptText;

const REVIEWER = REVIEWER_JSON as OpPromptText;
const BACKUPS = BACKUPS_JSON as OpPromptBackups;

const PROMPT_PLAN = PROMPT_PLAN_JSON as OpPlanned;

describe("Configuration: the prompts", () => {
  const promptOp = (body: Record<string, unknown>) => (body["step"] === "plan" ? done(PROMPT_PLAN) : done(applied()));

  it("lists the seven by kind with their states, and edits a run template through the plan, against the digest it was read at", async () => {
    const { writes } = opsBox({ "prompts.list": () => done(PROMPTS), "prompts.read": () => done(CORRECT), "prompts.write": promptOp }, READS);
    renderView(<ConfigPromptsPage />, "/config/prompts");
    await screen.findByRole("list", { name: "Run templates" });
    expect(within(row("Run templates", "run/triage")).getByText("default")).toBeInTheDocument();
    expect(within(row("Run templates", "run/build")).getByText("yours")).toBeInTheDocument();
    expect(toneOf(within(row("Run templates", "run/correct")).getByText("yours, default changed"))).toBe("warn");
    expect(within(row("Agents", "agent/builder")).getByText("yours, base unknown")).toBeInTheDocument();
    expect(within(row("Agents", "agent/reviewer")).getByText("not applied")).toBeInTheDocument();
    expect(within(row("Agents", "agent/lead")).queryByText("not applied")).not.toBeInTheDocument();
    expect(screen.getByText(/run\/build: the agent will no longer see the run's test commands/)).toBeInTheDocument();

    fireEvent.click(within(row("Run templates", "run/correct")).getByRole("button", { name: "Edit" }));
    const area = await screen.findByRole("textbox", { name: "run/correct" });
    expect(area).toHaveValue(CORRECT.yours);
    const used = (name: string) => within(row("Placeholders", `{{${name}}}`)).getByText(/used/).textContent;
    expect(used("FEEDBACK")).toBe("used");
    expect(used("TESTS")).toBe("not used");
    expect(within(row("Placeholders", "{{ISSUE_JSON}}")).getByText("required")).toBeInTheDocument();
    const plan = screen.getByRole("button", { name: "Plan and apply" });
    expect(plan).toBeDisabled();
    const text = `${CORRECT.yours ?? ""}Run {{TESTS}}.\n`;
    fireEvent.change(area, { target: { value: text } });
    expect(used("TESTS")).toBe("used");
    fireEvent.click(plan);

    const dialog = await dialogReady("Write run/correct?", "Apply");
    const prompts = within(within(dialog).getByRole("region", { name: "Your prompts" }));
    expect(prompts.getByText(/the agent will no longer see the run's test commands/)).toBeInTheDocument();
    expect(prompts.getByLabelText("The prompt run/correct's differences")).toHaveTextContent("+Be brief.");
    expect(prompts.getByText("~ prompt agent/builder (the default it was written against)")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`run/correct is written. ${NOTICE}`)).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "run/correct" })).not.toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "prompts.write", body: { name: "run/correct", text, base: CORRECT.digest, step: "plan" } },
      { name: "prompts.write", body: { name: "run/correct", text, base: CORRECT.digest, step: "apply", digest: DIGEST } },
    ]);
  });

  it("shows what changed in abox's default beside its text, and keeps yours at once", async () => {
    const { writes } = opsBox({ "prompts.list": () => done(PROMPTS), "prompts.read": () => done(CORRECT), "prompts.keep": () => done(applied()) }, READS);
    renderView(<ConfigPromptsPage />, "/config/prompts");
    await clickIn("Run templates", "run/correct", "Edit");
    expect(await screen.findByText("abox's default changed since yours was written")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "What changed" }));
    const diff = screen.getByLabelText("What changed in abox's default");
    expect(diff).toHaveTextContent("-Correct the {{CHANGE_WORD}} {{CHANGE}} on {{BRANCH}}.");
    expect(diff).toHaveTextContent("+Run {{TESTS}}.");
    fireEvent.click(screen.getByRole("tab", { name: "abox's default" }));
    expect(screen.getByRole("textbox", { name: "abox's default of run/correct" })).toHaveValue(CORRECT.default);
    expect(screen.getByRole("textbox", { name: "abox's default of run/correct" })).toHaveAttribute("readonly");
    fireEvent.click(screen.getByRole("button", { name: "Keep mine" }));
    expect(await screen.findByText(`run/correct keeps your text, now based on abox's current default. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()).toEqual([{ name: "prompts.keep", body: { name: "run/correct" } }]);
  });

  it("shows an agent's front matter over its body; a new override starts from the default, with nothing to reset or keep", async () => {
    const fresh: OpPromptText = { ...REVIEWER, state: "default", digest: "" };
    delete fresh.yours;
    delete fresh.base;
    opsBox({ "prompts.list": () => done(PROMPTS), "prompts.read": () => done(fresh) }, READS);
    renderView(<ConfigPromptsPage />, "/config/prompts");
    await clickIn("Agents", "agent/reviewer", "Edit");
    const area = await screen.findByRole("textbox", { name: "agent/reviewer" });
    expect(area).toHaveValue(REVIEWER.default);
    expect(screen.getByLabelText("abox's front matter")).toHaveTextContent("mode: subagent");
    expect(screen.getByText(/You have no override. This is abox's default/)).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Placeholders" })).not.toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "What changed" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Reset to default" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Keep mine" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Plan and apply" })).toBeDisabled();
    fireEvent.change(area, { target: { value: `${REVIEWER.default}Also read the tests.\n` } });
    expect(screen.getByRole("button", { name: "Plan and apply" })).toBeEnabled();
  });

  it("says in an empty state that a prompt has no backup yet", async () => {
    opsBox({ "prompts.list": () => done(PROMPTS), "prompts.read": () => done(CORRECT), "prompts.backups": () => done({ ...BACKUPS, backups: [] }) }, READS);
    renderView(<ConfigPromptsPage />, "/config/prompts");
    await clickIn("Run templates", "run/correct", "Edit");
    fireEvent.click(await screen.findByRole("button", { name: "Backups" }));
    const empty = (await screen.findByText("No backup of run/correct yet")).closest(".border-dashed");
    expect(empty).toHaveTextContent("Each write, reset, keep and restore makes one.");
  });

  it("resets to the default and restores a backup, each through its plan", async () => {
    const { writes } = opsBox(
      { "prompts.list": () => done(PROMPTS), "prompts.read": () => done(CORRECT), "prompts.backups": () => done(BACKUPS), "prompts.reset": promptOp, "prompts.restore": promptOp },
      READS,
    );
    renderView(<ConfigPromptsPage />, "/config/prompts");
    await clickIn("Run templates", "run/correct", "Edit");
    fireEvent.click(await screen.findByRole("button", { name: "Reset to default" }));
    const reset = await dialogReady("Reset run/correct to abox's default?", "Reset");
    expect(within(reset).getByText(/keeps a backup of both/)).toBeInTheDocument();
    fireEvent.click(within(reset).getByRole("button", { name: "Reset" }));
    expect(await screen.findByText(`run/correct is abox's default again. ${NOTICE}`)).toBeInTheDocument();

    await clickIn("Run templates", "run/correct", "Edit");
    fireEvent.click(await screen.findByRole("button", { name: "Backups" }));
    await screen.findByRole("list", { name: "Backups of run/correct" });
    expect(row("Backups of run/correct", "with its base")).toHaveTextContent("812 B");
    fireEvent.click(within(row("Backups of run/correct", "with its base")).getByRole("button", { name: "Restore" }));
    const restore = await dialogReady(/^Restore the backup of /, "Restore");
    fireEvent.click(within(restore).getByRole("button", { name: "Restore" }));
    expect(await screen.findByText(`The backup of run/correct is restored. ${NOTICE}`)).toBeInTheDocument();
    expect(writes().map((op) => [op.name, op.body])).toEqual([
      ["prompts.reset", { name: "run/correct", step: "plan" }],
      ["prompts.reset", { name: "run/correct", step: "apply", digest: DIGEST }],
      ["prompts.restore", { name: "run/correct", stamp: "20261119T213000.000Z", step: "plan" }],
      ["prompts.restore", { name: "run/correct", stamp: "20261119T213000.000Z", step: "apply", digest: DIGEST }],
    ]);
  });

  it("shows a text the check refuses by its problems, and the box's refusal of a write with nothing to do", async () => {
    const invalid = { plan: plan({ valid: false, problems: [{ path: "", message: "/home/charlie/.abox/prompts/run/correct.md: line 3: {{ISSUE_JSON}} is missing" }], digest: "" }), digest: "" };
    let plans = 0;
    opsBox(
      {
        "prompts.list": () => done(PROMPTS),
        "prompts.read": () => done(CORRECT),
        "prompts.write": () => (++plans === 1 ? done(invalid) : refused(409, "run/correct is already this text: nothing to do")),
      },
      READS,
    );
    renderView(<ConfigPromptsPage />, "/config/prompts");
    await clickIn("Run templates", "run/correct", "Edit");
    fireEvent.change(await screen.findByRole("textbox", { name: "run/correct" }), { target: { value: "Correct it.\n" } });
    fireEvent.click(screen.getByRole("button", { name: "Plan and apply" }));
    let dialog = await screen.findByRole("dialog", { name: "Write run/correct?" });
    expect(await within(dialog).findByText(/line 3: \{\{ISSUE_JSON\}\} is missing/)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Apply" })).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Plan and apply" }));
    dialog = await screen.findByRole("dialog", { name: "Write run/correct?" });
    expect(await within(dialog).findByText(/already this text: nothing to do/)).toBeInTheDocument();
  });

  it("offers a fresh link before a prompt's editor opens, when the login is too old", async () => {
    const { sent } = opsBox({ "prompts.list": () => done(PROMPTS), "prompts.read": () => done(CORRECT) }, READS, STALE);
    renderView(<ConfigPromptsPage />, "/config/prompts");
    await clickIn("Run templates", "run/correct", "Edit");
    const fresh = await screen.findByRole("dialog", { name: /This needs a fresh login link/ });
    expect(screen.queryByRole("textbox", { name: "run/correct" })).not.toBeInTheDocument();
    fireEvent.click(within(fresh).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(sent.map((op) => op.name)).toEqual(["prompts.list"]);
  });
});
