import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpAuditEntry } from "@api/types";

import { done, opsBox, refused } from "@/test-ops";
import { renderView } from "@/test-render";
import { HealthPage } from "./health";
import { AuditPage } from "./health-audit";

const READS = ["audit.list"];

const SESSION = "c0ffee12";
const ENTRIES: OpAuditEntry[] = [
  { ts: "2026-11-17T08:00:00.000Z", id: "1".repeat(16), op: "repos.set", via: "cli", actor: { user: "admin" }, args: { slug: "acme/api", step: "apply", fields: ["timeout_min"] }, outcome: "ok", ms: 912 },
  { ts: "2026-11-17T09:00:00.000Z", id: "2".repeat(16), op: "secret.put", via: "web", actor: { session: SESSION }, args: { repo: "acme/api", name: "API_KEY" }, outcome: "refused", detail: "covers every site under the public suffix supabase.co", ms: 4 },
  { ts: "2026-11-17T10:00:00.000Z", id: "3".repeat(16), op: "standby.on", via: "web", actor: { session: SESSION }, args: {}, outcome: "failed", detail: "agentd did not answer", ms: 10003 },
];

const trail = (entries: OpAuditEntry[] = ENTRIES) => () => done({ file: "/var/log/abox/admin.jsonl", entries });

const rowsOf = async () => within(await screen.findByRole("table", { name: "The audit trail" })).getAllByRole("row").slice(1);

describe("the Audit page", () => {
  it("lists the trail newest first: time, operation, face, who, arguments, outcome and its detail, time taken", async () => {
    const { sent } = opsBox({ "audit.list": trail() }, READS);
    renderView(<AuditPage />, "/health/audit");
    const rows = await rowsOf();
    expect(rows).toHaveLength(3);
    expect(rows.map((row) => within(row).getAllByRole("cell")[1]?.textContent)).toEqual(["standby.on", "secret.put", "repos.set"]);

    const [pause, secret, repos] = rows as [HTMLElement, HTMLElement, HTMLElement];
    expect(within(pause).getByText("failed")).toBeInTheDocument();
    expect(within(pause).getByText("agentd did not answer")).toBeInTheDocument();
    expect(within(pause).getByText("10.0 s")).toBeInTheDocument();
    expect(within(secret).getByText("refused")).toBeInTheDocument();
    expect(within(secret).getByText(/public suffix supabase\.co/)).toBeInTheDocument();
    // a web session is its 8-hex digest; an admin is their login
    expect(within(secret).getByText("login c0ffee12")).toBeInTheDocument();
    expect(within(secret).getByText("web")).toBeInTheDocument();
    expect(within(repos).getByText("admin")).toBeInTheDocument();
    expect(within(repos).getByText("cli")).toBeInTheDocument();
    expect(within(repos).getByText("ok")).toBeInTheDocument();
    expect(within(repos).getByText("912 ms")).toBeInTheDocument();
    expect(within(repos).getByText("slug=acme/api")).toBeInTheDocument();
    expect(within(repos).getByText('fields=["timeout_min"]')).toBeInTheDocument();
    expect(within(repos).getAllByRole("cell")[0]?.querySelector("time")).toHaveAttribute("dateTime", "2026-11-17T08:00:00.000Z");

    expect(screen.getByText(/\/var\/log\/abox\/admin\.jsonl/)).toBeInTheDocument();
    expect(sent.filter((op) => op.name === "audit.list").map((op) => op.body)).toEqual([{ n: 50 }]);
  });

  it("asks for more lines when told, the count kept in the URL", async () => {
    const { sent } = opsBox({ "audit.list": trail() }, READS);
    renderView(<AuditPage />, "/health/audit");
    await rowsOf();
    fireEvent.change(screen.getByLabelText("Lines"), { target: { value: "1000" } });
    await waitFor(() => expect(sent.filter((op) => op.name === "audit.list").map((op) => op.body)).toEqual([{ n: 50 }, { n: 1000 }]));
    expect(window.location.search).toBe("?n=1000");
  });

  it("reads a count that is not one of its choices as the default", async () => {
    const { sent } = opsBox({ "audit.list": trail() }, READS);
    renderView(<AuditPage />, "/health/audit?n=99999");
    await rowsOf();
    expect(sent.filter((op) => op.name === "audit.list").map((op) => op.body)).toEqual([{ n: 50 }]);
  });

  it("says so when the trail is empty", async () => {
    opsBox({ "audit.list": trail([]) }, READS);
    renderView(<AuditPage />, "/health/audit");
    expect(await screen.findByText("No change recorded yet")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("says why when the box does not answer", async () => {
    opsBox({ "audit.list": () => refused(502, "the admin helper cannot be reached (ENOENT)", "failed") }, READS);
    renderView(<AuditPage />, "/health/audit");
    expect(await screen.findByText("Could not read the audit trail")).toBeInTheDocument();
    expect(screen.getByText(/the admin helper cannot be reached/)).toBeInTheDocument();
  });

  it("is linked from the Health page", async () => {
    opsBox({}, READS);
    renderView(<HealthPage />, "/health");
    expect(await screen.findByRole("link", { name: "Audit trail" })).toHaveAttribute("href", "/health/audit");
  });
});
