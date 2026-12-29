import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpExtension, OpExtensions, OpExtUpdatePlan } from "@api/types";
import EXT_LIST_JSON from "@golden/ops/ext-list.json";
import UPDATE_JSON from "@golden/ops/ext-update-plan.json";

import { applied } from "@/test-config";
import { renderView } from "@/test-render";
import { clickIn, dialogReady, done, opsBox } from "@/test-ops";
import { ConfigExtensionsPage } from "@/views/config-extensions";

import { ExtensionRow } from "./extension-row";

const ext = (more: Partial<OpExtension>): OpExtension => ({
  id: "outside-hello",
  name: "Outside hello",
  description: "An example.",
  version: "1.0.0",
  installed: "1.0.0",
  configured: true,
  origin: "outside",
  source: { kind: "git", location: "https://example.com/acme/outside-hello", ref: "v1.0.0", digest: "sha256:ab", added_at: "2026-11-10T12:00:00Z" },
  options: {},
  ...more,
});

describe("ExtensionRow", () => {
  it("shows the newer version ext update --check recorded beside its state, as the CLI's list does", () => {
    const { container } = render(<ExtensionRow ext={ext({ latest: "1.3.0" })} status={undefined} onChange={() => {}} />);
    expect(container).toHaveTextContent("installed, 1.3.0 available");
  });

  it("leads with its icon, or the kind's icon without one", () => {
    const icon = "data:image/png;base64,iVBORw0KGgo=";
    const drawn = render(<ExtensionRow ext={ext({ icon })} status={undefined} onChange={() => {}} />);
    expect(drawn.container.querySelector("li img")).toHaveAttribute("src", icon);
    drawn.unmount();
    const bare = render(<ExtensionRow ext={ext({})} status={undefined} onChange={() => {}} />);
    expect(bare.container.querySelector("li img")).toBeNull();
    expect(bare.container.querySelector("li svg")).not.toBeNull();
  });

  it("shows the state alone when none is recorded", () => {
    const { container } = render(<ExtensionRow ext={ext({})} status={undefined} onChange={() => {}} />);
    expect(container).toHaveTextContent("installed");
    expect(container).not.toHaveTextContent("available");
  });

  it("offers the tree the last update replaced (ext.status's previous) and puts it back through ext.update with back", async () => {
    const plan = UPDATE_JSON as OpExtUpdatePlan;
    const backPlan: OpExtUpdatePlan = { ...plan, consent: { ...(plan.consent ?? { ok: true }), back: "back to 1.1.0 (the tree kept from before the update of 2026-12-01)" } };
    const status = { extensions: [{ id: "pgvector", installed: true, version: "1.2.0", status: "installed", previous: { version: "1.1.0", kept_at: "2026-12-01T10:00:00Z" }, ok: true }], ok: true };
    const { writes } = opsBox(
      { "ext.list": () => done(EXT_LIST_JSON as OpExtensions), "ext.status": () => done(status), "ext.update": (body) => (body["step"] === "plan" ? done(backPlan) : done(applied())) },
      ["ext.list", "ext.status", "config.read", "config.deployed", "config.validate"],
    );
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await clickIn("Extensions", "pgvector", "More for pgvector");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Back to 1.1.0" }));
    let dialog = await screen.findByRole("dialog", { name: "Put pgvector back to 1.1.0" });
    expect(within(dialog).queryByLabelText("Ref (a branch, a tag or a commit)")).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan" }));
    dialog = await dialogReady("Put pgvector back to 1.1.0", "Apply");
    expect(dialog).toHaveTextContent("Going back to 1.1.0 (the tree kept from before the update of 2026-12-01).");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(/pgvector is back to 1\.1\.0\./)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "ext.update", body: { id: "pgvector", back: true, step: "plan" } },
      { name: "ext.update", body: { id: "pgvector", step: "apply", digest: plan.digest } },
    ]);
  });

  it("offers no way back when no tree is kept", async () => {
    render(<ExtensionRow ext={ext({})} status={{ id: "outside-hello", installed: true, ok: true }} onChange={() => {}} />);
    expect(screen.queryByRole("button", { name: "More for Outside hello" })).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "More for Outside hello" }));
    expect(screen.queryByRole("menuitem", { name: /Back to/ })).toBeNull();
  });

  it("offers Back up and Restore… for an installed extension with a data hook, and not without one", () => {
    const { unmount } = render(<ExtensionRow ext={ext({ data: true })} status={undefined} onChange={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "More for Outside hello" }));
    expect(screen.getByRole("menuitem", { name: "Back up" })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Restore…" })).toBeInTheDocument();
    unmount();
    render(<ExtensionRow ext={ext({})} status={undefined} onChange={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "More for Outside hello" }));
    expect(screen.queryByRole("menuitem", { name: "Back up" })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: "Restore…" })).toBeNull();
  });
});
