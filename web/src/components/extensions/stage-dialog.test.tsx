import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpExtStagePlan } from "@api/types";
import STAGE_JSON from "@golden/ops/ext-stage-plan.json";

import { renderView } from "@/test-render";
import { applied } from "@/test-config";
import { dialogReady, done, opsBox } from "@/test-ops";

import { optionValues, StageDialog } from "./stage-dialog";

const STAGE_PLAN = STAGE_JSON as OpExtStagePlan;
const URL = "https://github.com/acme/hello@v2.0.0";
const GREETING = { name: "greeting", type: "string", description: "The greeting it prints." };

describe("StageDialog", () => {
  it("asks for the options the staged manifest has no default for, plans again with them and installs with them", async () => {
    const asking: OpExtStagePlan = { digest: "", consent: { ...(STAGE_PLAN.consent ?? { ok: true }), options: [GREETING] } };
    const { writes } = opsBox(
      { "ext.stage": (body) => (body["step"] !== "plan" ? done(applied()) : body["options"] === undefined ? done(asking) : done(STAGE_PLAN)) },
      [],
    );
    renderView(<StageDialog onClose={() => {}} onDone={() => {}} />, "/config/extensions");
    fireEvent.change(screen.getByLabelText("Git URL (https:// followed by HOST/OWNER/REPO, and optionally @REF)"), { target: { value: URL } });
    let dialog = screen.getByRole("dialog", { name: "Add from a git URL" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan" }));
    const field = await screen.findByLabelText("greeting (string): The greeting it prints.");
    expect(dialog).toHaveTextContent("The extension needs greeting, which has no default. Fill it in here, then select Plan again.");
    expect(dialog).not.toHaveTextContent("--set");
    expect(within(dialog).getByRole("button", { name: "Install" })).toBeDisabled();
    fireEvent.change(field, { target: { value: " hi " } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan again" }));
    dialog = await dialogReady("Add from a git URL", "Install");
    // a value changed after the plan is not what it planned
    fireEvent.change(screen.getByLabelText("greeting (string): The greeting it prints."), { target: { value: "hey" } });
    expect(within(dialog).getByRole("button", { name: "Install" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("greeting (string): The greeting it prints."), { target: { value: "hi" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Install" }));
    await waitFor(() => expect(writes()).toHaveLength(3));
    expect(writes()).toEqual([
      { name: "ext.stage", body: { url: URL, step: "plan" } },
      { name: "ext.stage", body: { url: URL, options: { greeting: "hi" }, step: "plan" } },
      { name: "ext.stage", body: { id: "outside-hello", options: { greeting: "hi" }, step: "apply", digest: STAGE_PLAN.digest } },
    ]);
  });

  it("sends the values as the manifest's types, none when no field is set, and refuses a number that does not parse", () => {
    const port = { name: "port", type: "number", description: "" };
    const on = { name: "on", type: "boolean", description: "" };
    const mode = { name: "mode", type: "string", description: "", enum: ["fast", "safe"] };
    const level = { name: "level", type: "number", description: "", enum: [1, 2] };
    const fields = [GREETING, port, on, mode, level];
    expect(optionValues(fields, { greeting: " hi ", port: "8080", on: "true", mode: '"safe"', level: "2" })).toEqual({
      options: { greeting: "hi", port: 8080, on: true, mode: "safe", level: 2 },
      problems: {},
    });
    // a clear checkbox is false; an enum's value is one of its choices or nothing
    expect(optionValues([GREETING, on, mode], { greeting: " ", mode: "fastest" })).toEqual({ options: { on: false }, problems: {} });
    expect(optionValues([GREETING, mode], { greeting: " " })).toEqual({ options: undefined, problems: {} });
    expect(optionValues([GREETING, port], { greeting: "hi", port: "eighty" })).toEqual({ options: { greeting: "hi" }, problems: { port: "This is not a number." } });
  });

  it("gives a boolean a checkbox and an enum a select, and refuses to plan with a number that does not parse", async () => {
    const ask = [
      { name: "verbose", type: "boolean", description: "Say more." },
      { name: "mode", type: "string", description: "How it runs.", enum: ["fast", "safe"] },
      { name: "port", type: "number", description: "Its port." },
    ];
    const asking: OpExtStagePlan = { digest: "", consent: { ...(STAGE_PLAN.consent ?? { ok: true }), options: ask } };
    const { writes } = opsBox({ "ext.stage": (body) => (body["options"] === undefined ? done(asking) : done(STAGE_PLAN)) }, []);
    renderView(<StageDialog onClose={() => {}} onDone={() => {}} />, "/config/extensions");
    fireEvent.change(screen.getByLabelText("Git URL (https:// followed by HOST/OWNER/REPO, and optionally @REF)"), { target: { value: URL } });
    const dialog = screen.getByRole("dialog", { name: "Add from a git URL" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan" }));
    const verbose = await screen.findByLabelText("verbose (boolean): Say more.");
    expect(verbose).toHaveAttribute("type", "checkbox");
    const mode = screen.getByLabelText("mode (string): How it runs.");
    expect(mode.tagName).toBe("SELECT");
    expect([...(mode as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Not set", "fast", "safe"]);
    fireEvent.click(verbose);
    fireEvent.change(mode, { target: { value: '"safe"' } });
    fireEvent.change(screen.getByLabelText("port (number): Its port."), { target: { value: "eighty" } });
    expect(dialog).toHaveTextContent("This is not a number.");
    expect(within(dialog).getByRole("button", { name: "Plan again" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("port (number): Its port."), { target: { value: "8080" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan again" }));
    await dialogReady("Add from a git URL", "Install");
    expect(writes()[1]).toEqual({ name: "ext.stage", body: { url: URL, options: { verbose: true, mode: "safe", port: 8080 }, step: "plan" } });
  });
});
