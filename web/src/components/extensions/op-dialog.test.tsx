import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { OpExtensions } from "@api/types";
import EXT_LIST_JSON from "@golden/ops/ext-list.json";

import { OPENED_BY_LOGIN } from "@/lib/open-to";
import { browser } from "@/lib/page-broker";
import { renderView } from "@/test-render";
import { clickIn, dialogReady, done, FRESH_LOGIN, opsBox, refused, STALE } from "@/test-ops";
import { ConfigExtensionsPage } from "@/views/config-extensions";

// pgvector (installed, from the Go fixture) declares four ops: a hand-off, a write with each arg type, a sensitive write
// with a secret, and a read; docker declares none.
const READS = ["ext.list", "ext.status", "config.read", "config.deployed", "config.validate"];
const LIST = EXT_LIST_JSON as OpExtensions;
const base = { "ext.list": () => done(LIST), "ext.status": () => done({ extensions: [], ok: true }) };

async function open(op: string): Promise<HTMLElement> {
  await clickIn("Extensions", "pgvector", "Operations");
  const dialog = await dialogReady("pgvector's operations", /Run|Continue/);
  fireEvent.change(within(dialog).getByLabelText("Operation"), { target: { value: op } });
  return dialog;
}

afterEach(() => vi.restoreAllMocks());

describe("an extension's operations", () => {
  it("are offered on an installed extension that declares one, and not on one that declares none", async () => {
    opsBox(base, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await screen.findByRole("list", { name: "Extensions" });
    const rows = within(screen.getByRole("list", { name: "Extensions" })).getAllByRole("listitem");
    const named = (text: string) => rows.find((item) => (item.textContent ?? "").includes(text)) as HTMLElement;
    expect(within(named("pgvector")).getByRole("button", { name: "Operations" })).toBeInTheDocument();
    expect(within(named("Docker")).queryByRole("button", { name: "Operations" })).toBeNull();
    expect(within(named("Notes")).queryByRole("button", { name: "Operations" })).toBeNull();
  });

  it("draws each arg by its type, checks pattern and max_len before sending, and confirms a write", async () => {
    const { writes } = opsBox({ ...base, "pgvector.create_db": () => done({ created: "tests" }) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    const dialog = await open("pgvector.create_db");
    expect(within(dialog).getByRole("textbox", { name: "name" })).toBeInTheDocument();
    expect(within(dialog).getByRole("checkbox", { name: "vector" })).not.toBeChecked();
    const template = within(dialog).getByRole("combobox", { name: "template" });
    expect(within(template).getAllByRole("option").map((option) => option.textContent)).toEqual(["Not set", "empty", "vectors"]);
    expect(within(dialog).getByRole("textbox", { name: "keep_days" })).toBeInTheDocument();

    fireEvent.change(within(dialog).getByRole("textbox", { name: "name" }), { target: { value: "Bad Name" } });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "keep_days" }), { target: { value: "seven" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    expect(await within(dialog).findByText("This does not match the pattern ^[a-z][a-z0-9_]{0,30}$.")).toBeInTheDocument();
    expect(within(dialog).getByText("This is not a number.")).toBeInTheDocument();
    fireEvent.change(within(dialog).getByRole("textbox", { name: "name" }), { target: { value: "a".repeat(32) } });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "keep_days" }), { target: { value: "7" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    expect(await within(dialog).findByText("This is longer than 31 bytes.")).toBeInTheDocument();
    expect(writes()).toEqual([]);

    fireEvent.change(within(dialog).getByRole("textbox", { name: "name" }), { target: { value: "tests" } });
    fireEvent.change(template, { target: { value: "vectors" } });
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "vector" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    const confirm = await within(dialog).findByLabelText("Confirm");
    expect(confirm).toHaveTextContent('name: "tests"');
    expect(writes()).toEqual([]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Run create_db" }));
    expect(await within(dialog).findByLabelText("The answer")).toHaveTextContent('"created": "tests"');
    expect(writes()).toEqual([{ name: "pgvector.create_db", body: { keep_days: 7, name: "tests", template: "vectors", vector: true } }]);
  });

  it("asks a secret in a password field, sends it once and never shows it", async () => {
    const secret = "hunter2-correct-horse";
    const { writes } = opsBox({ ...base, "pgvector.set_password": () => done(null) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    const dialog = await open("pgvector.set_password");
    const field = within(dialog).getByLabelText("password");
    expect(field).toHaveAttribute("type", "password");
    fireEvent.change(field, { target: { value: secret } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    expect(await within(dialog).findByLabelText("Confirm")).toHaveTextContent("password: (a secret, not shown)");
    expect(document.body.innerHTML).not.toContain(secret);
    fireEvent.click(within(dialog).getByRole("button", { name: "Run set_password" }));
    expect(await within(dialog).findByText("Done.")).toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain(secret);
    expect((within(dialog).getByLabelText("password") as HTMLInputElement).value).toBe("");
    expect(writes()).toEqual([{ name: "pgvector.set_password", body: { password: secret } }]);
  });

  it("sends a stale login to the fresh link before a sensitive op is typed", async () => {
    opsBox(base, READS, STALE);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await clickIn("Extensions", "pgvector", "Operations");
    // the first op (connect_cloud) is sensitive
    expect(await screen.findByRole("dialog", { name: "This needs a fresh login link" })).toHaveTextContent("This needs a login of the last 10 minutes.");
  });

  it("shows the fresh link when the box asks for one", async () => {
    opsBox({ ...base, "pgvector.set_password": FRESH_LOGIN }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    const dialog = await open("pgvector.set_password");
    fireEvent.change(within(dialog).getByLabelText("password"), { target: { value: "x" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    fireEvent.click(await within(dialog).findByRole("button", { name: "Run set_password" }));
    expect(await screen.findByRole("dialog", { name: "This needs a fresh login link" })).toBeInTheDocument();
  });

  it("begins a hand-off with the extension's page as its return path, then goes to the box's form page", async () => {
    const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
    const { writes } = opsBox({ ...base, "pgvector.connect_cloud": () => done({ flow: "0123456789abcdef", origin: "https://cloud.example" }) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    const dialog = await open("pgvector.connect_cloud");
    fireEvent.change(within(dialog).getByRole("combobox", { name: "region" }), { target: { value: "eu" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Continue in the browser" }));
    fireEvent.click(await within(dialog).findByRole("button", { name: "Run connect_cloud" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/handoff/new?flow=0123456789abcdef"));
    expect(writes()).toEqual([{ name: "pgvector.connect_cloud", body: { region: "eu", return_path: "/settings/x/pgvector" } }]);
  });

  it("runs a read at once and shows a setup's answer as its words and link", async () => {
    const show = { lines: ["Two databases.", "vectors: 12 MB"], link: { label: "The dashboard", url: "https://cloud.example/db" } };
    const { count } = opsBox({ ...base, "pgvector.status": () => done(show) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    const dialog = await open("pgvector.status");
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    const answer = await within(dialog).findByLabelText("The answer");
    expect(answer).toHaveTextContent("Two databases.");
    expect(within(answer).getByRole("link", { name: "The dashboard" })).toHaveAttribute("href", "https://cloud.example/db");
    expect(count("pgvector.status")).toBe(1);
  });

  it("opens from a link (abox web --open) with that op picked and its args filled; a bad value and a secret are not taken, and nothing runs until Run", async () => {
    const { writes } = opsBox({ ...base, "pgvector.create_db": () => done({ created: "tests" }) }, READS);
    const link =
      "/config/extensions?op=pgvector.create_db&pgvector.create_db.name=tests&pgvector.create_db.template=vectors" +
      "&pgvector.create_db.vector=true&pgvector.create_db.keep_days=seven";
    renderView(<ConfigExtensionsPage />, link, OPENED_BY_LOGIN);
    const dialog = await dialogReady("pgvector's operations", /Run/);
    expect(within(dialog).getByLabelText("Operation")).toHaveValue("pgvector.create_db");
    expect(within(dialog).getByRole("textbox", { name: "name" })).toHaveValue("tests");
    expect(within(dialog).getByRole("combobox", { name: "template" })).toHaveValue("vectors");
    expect(within(dialog).getByRole("checkbox", { name: "vector" })).toBeChecked();
    expect(within(dialog).getByRole("textbox", { name: "keep_days" })).toHaveValue("");
    expect(writes()).toEqual([]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    fireEvent.click(await within(dialog).findByRole("button", { name: "Run create_db" }));
    expect(await within(dialog).findByLabelText("The answer")).toHaveTextContent('"created": "tests"');
    expect(writes()).toEqual([{ name: "pgvector.create_db", body: { name: "tests", template: "vectors", vector: true } }]);
  });

  it("takes no bad value, no unknown enum and never a secret from a link", async () => {
    opsBox(base, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions?op=pgvector.set_password&pgvector.set_password.password=from-the-url", OPENED_BY_LOGIN);
    const dialog = await dialogReady("pgvector's operations", /Run/);
    expect(within(dialog).getByLabelText("password")).toHaveValue("");
    expect(document.body.innerHTML).not.toContain("from-the-url");
    fireEvent.change(within(dialog).getByLabelText("Operation"), { target: { value: "pgvector.create_db" } });
    expect(within(dialog).getByRole("textbox", { name: "name" })).toHaveValue("");
  });

  it("opens nothing for a link to an op no installed extension has", async () => {
    opsBox(base, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions?op=docker.prune&docker.prune.all=true", OPENED_BY_LOGIN);
    await screen.findByRole("list", { name: "Extensions" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("opens no form from a link to the query alone: only the login's `to` opens one", async () => {
    const { writes } = opsBox(base, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions?op=pgvector.create_db&pgvector.create_db.name=tests");
    await screen.findByRole("list", { name: "Extensions" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(writes()).toEqual([]);
  });

  it("shows the box's words when the op is refused, and an extension's own refusal", async () => {
    let answer = refused(400, "region is not one of eu, us", "bad-request");
    opsBox({ ...base, "pgvector.status": () => answer }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    const dialog = await open("pgvector.status");
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    expect(await within(dialog).findByText("Region is not one of eu, us.")).toBeInTheDocument();
    answer = done({ error: "the database is not running" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    expect(await within(dialog).findByText("The database is not running.")).toBeInTheDocument();
  });
});
