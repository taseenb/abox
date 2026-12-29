import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderView } from "@/test-render";
import { applied, CONFIG, DIGEST, DIGEST2, NOTICE, plan, planned, planOp, READS } from "@/test-config";
import { dialogReady, done, opsBox, refused } from "@/test-ops";

import { ConfigLimitsPage } from "./config-limits";

describe("Configuration: limits and the plan panel", () => {
  it("shows each limit set or as its default, and plans a change before applying it with the plan's digest", async () => {
    const { writes } = opsBox({ "config.read": () => done(CONFIG), "limits.set": planOp() }, READS);
    renderView(<ConfigLimitsPage />, "/config/limits");
    const loops = await screen.findByLabelText("Review rounds");
    expect(loops).toHaveValue("2");
    const day = screen.getByLabelText("Cost per day (USD)");
    expect(day).toHaveValue("");
    expect(day).toHaveAttribute("placeholder", "default (15)");
    expect(screen.getByLabelText("Parallel runs")).toHaveValue("auto");
    const save = screen.getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();

    fireEvent.change(loops, { target: { value: "3" } });
    fireEvent.change(screen.getByLabelText("Parallel runs"), { target: { value: "" } });
    fireEvent.change(day, { target: { value: "lots" } });
    expect(screen.getByText("Must be a number.")).toBeInTheDocument();
    expect(save).toBeDisabled();
    fireEvent.change(day, { target: { value: "" } });
    fireEvent.click(save);

    const dialog = await dialogReady("Change the limits?", "Apply");
    expect(within(dialog).getByText("Differences to deploy:")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("The configuration's differences")).toHaveTextContent(/\+ "max_fix_loops": 3,/);
    expect(within(dialog).getByText("abox-agentd.service: reload (limits.max_fix_loops)")).toBeInTheDocument();
    expect(within(dialog).getByText("abox-opencode.service: no change")).toBeInTheDocument();
    const values = { max_fix_loops: 3, max_parallel_runs: null };
    expect(writes()).toEqual([{ name: "limits.set", body: { values, step: "plan" } }]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`The limits are changed. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()[1]).toEqual({ name: "limits.set", body: { values, step: "apply", digest: DIGEST } });
  });

  it("groups the stalled-run limits: the window and the whole-run limit as fields, the nudge as a switch", async () => {
    const { writes } = opsBox({ "config.read": () => done(CONFIG), "limits.set": planOp() }, READS);
    renderView(<ConfigLimitsPage />, "/config/limits");
    const window = await screen.findByLabelText("Silence window (minutes)");
    expect(window).toHaveAttribute("placeholder", "default (10)");
    expect(screen.getByText("Stalled runs")).toBeInTheDocument();
    expect(screen.getByText(/With the nudge, 10 minutes mean up to 20\./)).toBeInTheDocument();
    expect(screen.getByLabelText("Whole run (minutes)")).toHaveAttribute("placeholder", "default (0)");
    const nudge = screen.getByRole("switch", { name: "Nudge once" });
    expect(nudge).toHaveAttribute("aria-checked", "true");
    const save = screen.getByRole("button", { name: "Save" });
    fireEvent.click(nudge);
    fireEvent.click(nudge);
    expect(nudge).toHaveAttribute("aria-checked", "true");
    expect(save).toBeDisabled();

    fireEvent.click(nudge);
    expect(nudge).toHaveAttribute("aria-checked", "false");
    fireEvent.change(window, { target: { value: "0.5" } });
    fireEvent.click(save);
    await dialogReady("Change the limits?", "Apply");
    expect(writes()).toEqual([{ name: "limits.set", body: { values: { stall_min: 0.5, stall_nudge: false }, step: "plan" } }]);
  });

  it("shows a stale plan's conflict with the plan as it is now, and applies that one only when asked again", async () => {
    let applies = 0;
    const now = plan({ diff: ['+  "max_fix_loops": 4,'], digest: DIGEST2 });
    const { writes } = opsBox(
      {
        "config.read": () => done(CONFIG),
        "limits.set": (body) =>
          body["step"] === "plan"
            ? done(planned())
            : ++applies === 1
              ? refused(409, "the configuration changed since its plan. Plan it again", "conflict", { plan: now, digest: DIGEST2 })
              : done(applied()),
      },
      READS,
    );
    renderView(<ConfigLimitsPage />, "/config/limits");
    fireEvent.change(await screen.findByLabelText("Review rounds"), { target: { value: "3" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    const dialog = await dialogReady("Change the limits?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await within(dialog).findByText(/The configuration changed after the earlier plan was made\. This is the new plan\./)).toBeInTheDocument();
    expect(within(dialog).getByLabelText("The configuration's differences")).toHaveTextContent(/\+ "max_fix_loops": 4,/);
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply this plan" }));
    expect(await screen.findByText(`The limits are changed. ${NOTICE}`)).toBeInTheDocument();
    expect(writes().map((op) => [op.body["step"], op.body["digest"]])).toEqual([
      ["plan", undefined],
      ["apply", DIGEST],
      ["apply", DIGEST2],
    ]);
  });

  it("shows a plan that is not valid by its problems' paths, with nothing to apply", async () => {
    const invalid = { plan: plan({ valid: false, problems: [{ path: "limits.max_fix_loops", message: "must be a whole number >= 0" }], digest: "" }), digest: "" };
    opsBox({ "config.read": () => done(CONFIG), "limits.set": () => done(invalid) }, READS);
    renderView(<ConfigLimitsPage />, "/config/limits");
    fireEvent.change(await screen.findByLabelText("Review rounds"), { target: { value: "2.5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    const dialog = await screen.findByRole("dialog", { name: "Change the limits?" });
    expect(await within(dialog).findByText("The configuration is not valid")).toBeInTheDocument();
    expect(within(dialog).getByText("limits.max_fix_loops")).toBeInTheDocument();
    expect(within(dialog).getByText(/must be a whole number >= 0/)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Apply" })).toBeDisabled();
  });
});
