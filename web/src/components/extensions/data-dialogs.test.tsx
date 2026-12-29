import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpExtensions } from "@api/types";
import EXT_LIST_JSON from "@golden/ops/ext-list.json";

import { renderView } from "@/test-render";
import { clickIn, dialogReady, done, FRESH_LOGIN, opsBox, STALE } from "@/test-ops";
import { ConfigExtensionsPage } from "@/views/config-extensions";

import { archiveTime } from "./data-dialogs";

const READS = ["ext.list", "ext.status", "config.read", "config.deployed", "config.validate"];
const DIR = "/var/backups/abox/docker";
// docker declares a data hook (ext.list's data)
const list = (): OpExtensions => {
  const view = EXT_LIST_JSON as OpExtensions;
  return { ...view, extensions: view.extensions.map((ext) => (ext.id === "docker" ? { ...ext, data: true } : ext)) };
};
const status = { extensions: [], ok: true };

async function openMenu(item: string) {
  await clickIn("Extensions", "Docker", "More for Docker");
  fireEvent.click(await screen.findByRole("menuitem", { name: item }));
}

describe("the data of an extension", () => {
  it("backs it up with ext.backup and says where the archive is, as abox ext backup does", async () => {
    const archive = `${DIR}/docker-20261208T120000Z.tar.gz`;
    const { writes } = opsBox({ "ext.list": () => done(list()), "ext.status": () => done(status), "ext.backup": () => done({ id: "docker", archive }) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await openMenu("Back up");
    const dialog = await dialogReady("Back up Docker's data", "Back up");
    expect(dialog).toHaveTextContent("The box writes docker-STAMP.tar.gz and its .sha256 to /var/backups/abox/docker");
    fireEvent.click(within(dialog).getByRole("button", { name: "Back up" }));
    expect(await screen.findByText(`Backed up Docker's data to ${archive}.`)).toBeInTheDocument();
    expect(writes()).toEqual([{ name: "ext.backup", body: { id: "docker" } }]);
  });

  it("lists the archives newest first and restores the one chosen with ext.restore", async () => {
    const newest = `${DIR}/docker-20261208T120000Z.tar.gz`;
    const older = `${DIR}/docker-20261201T020000Z.tar.gz`;
    const undo = `${DIR}/before-restore-20261130T020000Z.tar.gz`;
    const before = `${DIR}/before-restore-20261209T120000Z.tar.gz`;
    const { writes } = opsBox(
      {
        "ext.list": () => done(list()),
        "ext.status": () => done(status),
        "ext.restore": (body) => (body["archive"] === undefined ? done({ id: "docker", archives: [newest, older, undo] }) : done({ id: "docker", archives: [], restored: body["archive"], before })),
      },
      READS,
    );
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await openMenu("Restore…");
    const dialog = await dialogReady("Restore Docker's data", "Restore");
    const radios = within(dialog).getAllByRole("radio");
    expect(radios.map((radio) => (radio as HTMLInputElement).value)).toEqual([newest, older, undo]);
    expect(within(dialog).getAllByText(/the data from before a restore/)).toHaveLength(1);
    expect(radios[0]).toBeChecked();
    expect(dialog).toHaveTextContent("The box checks the archive's .sha256, then runs Docker's restore hook with it, which replaces Docker's data with the archive's. It backs up the data from before first, so you can restore them here.");
    fireEvent.click(within(dialog).getByRole("radio", { name: /docker-20261201T020000Z\.tar\.gz/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Restore" }));
    expect(await screen.findByText(`Restored Docker's data from ${older}. The data from before are in ${before}.`)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "ext.restore", body: { id: "docker" } },
      { name: "ext.restore", body: { id: "docker", archive: older } },
    ]);
  });

  it("says to back it up first when it has no archive", async () => {
    opsBox({ "ext.list": () => done(list()), "ext.status": () => done(status), "ext.restore": () => done({ id: "docker", archives: [] }) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await openMenu("Restore…");
    const dialog = await screen.findByRole("dialog", { name: "Restore Docker's data" });
    expect(await within(dialog).findByText("No backup of Docker yet. Back it up first.")).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "Restore" })).toBeNull();
  });

  it("asks for a fresh login first, as the other sensitive actions do", async () => {
    const { count } = opsBox({ "ext.list": () => done(list()), "ext.status": () => done(status), "ext.restore": FRESH_LOGIN }, READS, STALE);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await openMenu("Restore…");
    expect(await screen.findByRole("dialog", { name: /fresh/i })).toBeInTheDocument();
    expect(count("ext.restore")).toBe(0);
  });

  it("reads an archive's time from its name", () => {
    expect(archiveTime(`${DIR}/docker-20261201T020000Z.tar.gz`)).toBe("2026-12-01T02:00:00Z");
    expect(archiveTime(`${DIR}/docker-20261201T020000Z.1.tar.gz`)).toBe("2026-12-01T02:00:00Z");
    expect(archiveTime(`${DIR}/odd.tar.gz`)).toBeNull();
  });
});
