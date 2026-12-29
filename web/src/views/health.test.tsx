import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpBackupStatus } from "@api/types";

import { DIGEST, applied, planned } from "@/test-config";
import { dialogReady, done, opsBox, refused } from "@/test-ops";
import { renderView } from "@/test-render";
import { BACKUP, HEALTH, json, META } from "@/test-server";

import { HealthPage } from "./health";
import { parseRetention } from "./health-retention";

const card = async (title: string) => screen.findByRole("region", { name: title });

describe("the Health page's backup", () => {
  const status = (over: Partial<OpBackupStatus> = {}) => () => done({ ...BACKUP, ...over });
  const last = BACKUP.last!;

  it("shows the nightly backup, the newest archive, its size and parts, from backup.status", async () => {
    const { count } = opsBox({ "backup.status": status() }, ["backup.status"]);
    renderView(<HealthPage />, "/health");
    const panel = await card("Backup");
    await within(panel).findByText("on");
    expect(within(panel).getByText(last.name)).toBeInTheDocument();
    expect(within(panel).getByText("abox/admin, abox/opencode, credentials, ext/hindsight")).toBeInTheDocument();
    const when = within(panel).getByText("Last").nextElementSibling as HTMLElement;
    expect(when.querySelector("time")).toHaveAttribute("dateTime", last.at);
    expect(when.querySelector("[data-stale]")).toBeNull();
    expect(count("backup.status")).toBe(1);
  });

  it("warns of none yet or one older than two days while it is on, and not when it is off", async () => {
    for (const [over, text, warned] of [
      [{ last: null }, "none yet", true],
      [{ last: { ...last, age_h: 49 } }, /older than 2 days/, true],
      [{ scheduled: false, last: null }, "none yet", false],
    ] as const) {
      opsBox({ "backup.status": status(over) }, ["backup.status"]);
      const { unmount } = renderView(<HealthPage />, "/health");
      const found = await within(await card("Backup")).findByText(text);
      expect(found.classList.contains("text-warning")).toBe(warned);
      unmount();
    }
  });

  it("says in an alert when the backup status cannot be read", async () => {
    opsBox({ "backup.status": () => refused(500, "the helper is down") }, ["backup.status"]);
    renderView(<HealthPage />, "/health");
    const alert = await within(await card("Backup")).findByRole("alert");
    expect(alert).toHaveTextContent("Could not read the backup status");
    expect(alert).toHaveTextContent("the helper is down");
  });

  it("names the problem of an archive whose manifest cannot be read", async () => {
    opsBox({ "backup.status": status({ last: { ...last, parts: [], problem: "unexpected EOF" } }) }, ["backup.status"]);
    renderView(<HealthPage />, "/health");
    expect(await within(await card("Backup")).findByText("unexpected EOF")).toHaveClass("text-warning");
  });
});

describe("the Health page's retention", () => {
  it("shows the two values beside the trails, and that a paused box does not prune", async () => {
    opsBox({}, [], {
      "/api/health": () => json(200, { ...HEALTH, paused: true }),
      "/api/meta": () => json(200, { ...META, retention: { trail_retention_days: 0, trail_max_mb: 250 } }),
    });
    renderView(<HealthPage />, "/health");
    const panel = await card("Retention");
    await within(panel).findByText("forever");
    expect(within(panel).getByText("250 MB")).toBeInTheDocument();
    expect(within(panel).getByText(/12 runs, 5\.0 MB/)).toBeInTheDocument();
    expect(within(panel).getByText("Oldest").nextElementSibling?.querySelector("time")).toHaveAttribute("dateTime", HEALTH.trails.oldest);
    expect(within(panel).getByText("The box is on standby. A box on standby does not prune its trails.")).toBeInTheDocument();
  });

  it("changes them with limits.set: the form, its plan, then its apply with the plan's digest; the values asked again", async () => {
    let metaAsked = 0;
    const { writes } = opsBox(
      { "limits.set": (body) => (body["step"] === "plan" ? done(planned()) : done(applied())) },
      [],
      { "/api/meta": () => (metaAsked++, json(200, META)) },
    );
    renderView(<HealthPage />, "/health");
    const panel = await card("Retention");
    await within(panel).findByText("30 days");
    expect(within(panel).queryByText(/A box on standby/)).not.toBeInTheDocument();
    fireEvent.click(within(panel).getByRole("button", { name: "Change" }));
    const form = await screen.findByRole("dialog", { name: "The trails' retention" });
    const days = within(form).getByLabelText("Keep trails for (days)");
    expect(days).toHaveValue("30");
    expect(within(form).getByLabelText("Size cap (MB)")).toHaveValue("100");
    const next = within(form).getByRole("button", { name: "Plan" });
    expect(next).toBeDisabled();
    fireEvent.change(days, { target: { value: "-1" } });
    expect(within(form).getByText("Must be a whole number of 0 or more.")).toBeInTheDocument();
    expect(next).toBeDisabled();
    fireEvent.change(days, { target: { value: "7" } });
    fireEvent.click(next);

    const dialog = await dialogReady("Change the trails' retention?", "Apply");
    expect(writes()).toEqual([{ name: "limits.set", body: { values: { trail_retention_days: 7 }, step: "plan" } }]);
    const before = metaAsked;
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(/The retention is changed\./)).toBeInTheDocument();
    expect(writes()[1]).toEqual({ name: "limits.set", body: { values: { trail_retention_days: 7 }, step: "apply", digest: DIGEST } });
    await waitFor(() => expect(metaAsked).toBeGreaterThan(before));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("reads a field as a whole number of 0 or more", () => {
    expect(parseRetention(" 14 ")).toEqual({ value: 14 });
    expect(parseRetention("0")).toEqual({ value: 0 });
    for (const bad of ["", "1.5", "-2", "auto", "1e3"]) expect("problem" in parseRetention(bad)).toBe(true);
  });
});

describe("the Health page's models", () => {
  it("shows the configured models, paused, when a paused agentd has not checked them", async () => {
    const models = { triage: "acme/small", lead: "acme/big", builder: "acme/big", reviewer: "acme/big" };
    opsBox({}, [], { "/api/health": () => json(200, { ...HEALTH, paused: true, models, models_unchecked: true, model_problem: null }) });
    const { unmount } = renderView(<HealthPage />, "/health");
    const panel = await card("Models");
    expect(await within(panel).findByText("acme/small")).toBeInTheDocument();
    expect(within(panel).getByText("standby")).toBeInTheDocument();
    expect(within(panel).getByText(/The box is on standby, so its harness has not checked them yet/)).toBeInTheDocument();
    expect(within(panel).queryByText("No model information.")).not.toBeInTheDocument();
    unmount();
    opsBox({}, [], { "/api/health": () => json(200, { ...HEALTH, models }) });
    renderView(<HealthPage />, "/health");
    const checked = await card("Models");
    await within(checked).findByText("acme/small");
    expect(within(checked).queryByText("standby")).not.toBeInTheDocument();
  });
});

describe("the Health page's idle harness", () => {
  it("says a harness at rest is idle (starts on use), and that agentd checks its models at its first run", async () => {
    const models = { triage: "acme/small", lead: "acme/big", builder: "acme/big", reviewer: "acme/big" };
    const units = [{ name: "abox-opencode.service", active_state: "inactive", sub_state: "dead", since: null, idle: true as const }, ...HEALTH.units];
    opsBox({}, [], { "/api/health": () => json(200, { ...HEALTH, units, models, models_unchecked: true }) });
    renderView(<HealthPage />, "/health");
    const services = await card("Services");
    expect(await within(services).findByText("idle (starts on use)")).toBeInTheDocument();
    expect(within(services).queryByText(/inactive/)).not.toBeInTheDocument();
    const panel = await card("Models");
    expect(await within(panel).findByText("acme/small")).toBeInTheDocument();
    expect(within(panel).getByText("unchecked")).toBeInTheDocument();
    expect(within(panel).getByText(/The harness is idle \(it starts on use\), so agentd checks them at its first run/)).toBeInTheDocument();
    expect(within(panel).queryByText("standby")).not.toBeInTheDocument();
  });
});

describe("the Health page's agentd", () => {
  it("names each run in flight by its thread, then its phase", async () => {
    opsBox({}, [], { "/api/health": () => json(200, { ...HEALTH, agentd: { ...HEALTH.agentd, runs: [{ source: "github", thread: "acme/api#7", repo: "acme/api", phase: "building" }] } }) });
    renderView(<HealthPage />, "/health");
    expect(await within(await card("agentd")).findByText("acme/api#7 · building")).toBeInTheDocument();
  });
});

describe("the Health page's agent server", () => {
  it("names the harness whose server runs connect to when they name none, and points to each harness", async () => {
    opsBox({}, [], { "/api/health": () => json(200, { ...HEALTH, server: { ...HEALTH.server, harness: "opencode" } }) });
    const first = renderView(<HealthPage />, "/health");
    const panel = await card("Agent server");
    expect(await within(panel).findByText("opencode, for runs that name none")).toBeInTheDocument();
    expect(within(panel).getByRole("link", { name: "Harnesses" })).toHaveAttribute("href", "/health/harnesses");
    first.unmount();
    // a box with no harness: none
    opsBox({}, [], { "/api/health": () => json(200, HEALTH) });
    renderView(<HealthPage />, "/health");
    expect(within(await card("Agent server")).getByText("none")).toBeInTheDocument();
  });

  it("names that harness by its extension's name from harness.show, its id in the title, as the Runs list does", async () => {
    const shown = { default: "claude-code", harnesses: [{ id: "claude-code", name: "Claude", installed: true, default: true }] };
    opsBox({ "harness.show": () => done(shown) }, ["harness.show"], { "/api/health": () => json(200, { ...HEALTH, server: { ...HEALTH.server, harness: "claude-code" } }) });
    renderView(<HealthPage />, "/health");
    const named = await within(await card("Agent server")).findByText("Claude, for runs that name none");
    expect(named).toHaveAttribute("title", "claude-code");
  });
});
