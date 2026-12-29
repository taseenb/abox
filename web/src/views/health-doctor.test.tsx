import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { DoctorReport } from "@api/types";
import REPORT_JSON from "@golden/ops/doctor-report.json";

import { Routes } from "@/lib/router";
import { done, opsBox, refused } from "@/test-ops";
import { renderView } from "@/test-render";

import { HealthPage } from "./health";
import { AuditPage } from "./health-audit";
import { DOCTOR_MESSAGE, DoctorPage } from "./health-doctor";

const REPORT = REPORT_JSON as DoctorReport;
const READS = ["doctor.report", "audit.list"];

const HEALTH_ROUTES = [
  { path: "/health", element: <HealthPage /> },
  { path: "/health/doctor", element: <DoctorPage /> },
  { path: "/health/audit", element: <AuditPage /> },
];
const renderHealth = (url: string) => renderView(<Routes routes={HEALTH_ROUTES} fallback={<p>no route</p>} />, url);
const tabs = () => within(screen.getByRole("navigation", { name: "Health" }));

describe("Health's tabs", () => {
  it("Overview, Harnesses, Doctor and Audit trail, the current one marked", async () => {
    opsBox({ "audit.list": () => done({ file: "/var/log/abox/admin.jsonl", entries: [] }) }, READS);
    renderHealth("/health");
    await screen.findByText("Nothing needs attention");
    expect(tabs().getAllByRole("link").map((link) => [link.textContent, link.getAttribute("href")])).toEqual([
      ["Overview", "/health"],
      ["Harnesses", "/health/harnesses"],
      ["Doctor", "/health/doctor"],
      ["Audit trail", "/health/audit"],
    ]);
    expect(tabs().getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
    fireEvent.click(tabs().getByRole("link", { name: "Audit trail" }));
    expect(await screen.findByText(/No change recorded yet/)).toBeInTheDocument();
    expect(tabs().getByRole("link", { name: "Audit trail" })).toHaveAttribute("aria-current", "page");
    fireEvent.click(tabs().getByRole("link", { name: "Doctor" }));
    expect(await screen.findByText(DOCTOR_MESSAGE)).toBeInTheDocument();
    expect(tabs().getByRole("link", { name: "Doctor" })).toHaveAttribute("aria-current", "page");
  });
});

describe("the Doctor tab", () => {
  it("explains itself and runs nothing until asked", async () => {
    const { count } = opsBox({ "doctor.report": () => done(REPORT) }, READS);
    renderHealth("/health/doctor");
    expect(await screen.findByText(DOCTOR_MESSAGE)).toBeInTheDocument();
    expect(DOCTOR_MESSAGE).toBe(
      "The doctor checks this box: its services, accounts and files, the repository host's credential, each provider's key, the repositories and the extensions. It calls the repository host and the providers to check the credential and the keys. It changes nothing and takes up to two minutes.",
    );
    expect(screen.getByRole("button", { name: "Run the doctor" })).toBeEnabled();
    expect(count("doctor.report")).toBe(0);
  });

  it("runs, says it is running, then shows the counts, the failures, the warnings, the planned checks, and the passing ones folded", async () => {
    let answer: (value: Response) => void = () => {};
    const { count, sent } = opsBox({ "doctor.report": () => new Promise<Response>((resolve) => (answer = resolve)) as unknown as Response }, READS);
    renderHealth("/health/doctor");
    fireEvent.click(await screen.findByRole("button", { name: "Run the doctor" }));
    const running = await screen.findByRole("button", { name: /Running the checks…/ });
    expect(running).toBeDisabled();
    expect(count("doctor.report")).toBe(1);
    expect(sent[0]?.body).toEqual({});
    answer(done(REPORT));
    const failed = await screen.findByRole("list", { name: "Failed checks" });
    expect(within(failed).getByText("GitHub credential")).toBeInTheDocument();
    expect(within(failed).getByText("the App's key is refused: 401 Bad credentials")).toBeInTheDocument();
    const lists = screen.getAllByRole("list").map((list) => list.getAttribute("aria-label"));
    expect(lists.filter((name) => name === "Warnings" || name?.endsWith(" checks"))).toEqual(["Failed checks", "Warnings", "Planned checks", "Passed checks"]);
    expect(within(screen.getByRole("list", { name: "Warnings" })).getByText("12% free on /var/lib/abox")).toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "Planned checks" })).getByText("backup")).toBeInTheDocument();
    const passed = screen.getByRole("list", { name: "Passed checks" });
    expect(passed.closest("details")).not.toHaveAttribute("open");
    expect(within(passed).getAllByRole("listitem")).toHaveLength(3);
    expect(screen.getByText("3 checks passed")).toBeInTheDocument();
    expect(screen.getByText("1 failed")).toBeInTheDocument();
    expect(screen.getByText("1 warning")).toBeInTheDocument();
    expect(screen.getByText("1 planned")).toBeInTheDocument();
    expect(screen.getByText(/Last run/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Run the doctor again" })).toBeEnabled();
  });

  it("keeps the last report while the app is open: another tab and back shows it, with no second run", async () => {
    const { count } = opsBox({ "doctor.report": () => done(REPORT) }, READS);
    renderHealth("/health/doctor");
    fireEvent.click(await screen.findByRole("button", { name: "Run the doctor" }));
    await screen.findByRole("list", { name: "Failed checks" });
    fireEvent.click(tabs().getByRole("link", { name: "Overview" }));
    await screen.findByText("Nothing needs attention");
    fireEvent.click(tabs().getByRole("link", { name: "Doctor" }));
    expect(await screen.findByRole("list", { name: "Failed checks" })).toBeInTheDocument();
    expect(count("doctor.report")).toBe(1);
  });

  it("a report with no failure says so; an error is shown in its words and the doctor can run again", async () => {
    let fail = true;
    opsBox(
      {
        "doctor.report": () =>
          fail ? refused(502, "the admin helper did not answer in time", "failed") : done({ ok: 2, warn: 0, plan: 0, fail: 0, checks: REPORT.checks.filter((c) => c.status === "ok").slice(0, 2) }),
      },
      READS,
    );
    renderHealth("/health/doctor");
    fireEvent.click(await screen.findByRole("button", { name: "Run the doctor" }));
    expect(await screen.findByText("the admin helper did not answer in time")).toBeInTheDocument();
    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "Run the doctor" }));
    expect(await screen.findByText("Every check passed")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("the admin helper did not answer in time")).toBeNull());
    expect(screen.queryByRole("list", { name: "Failed checks" })).toBeNull();
  });
});
