import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpConsent } from "@api/types";

import { ConsentView, UpdateAnswer } from "./consent";

const BASE: OpConsent = { ok: true, id: "hello", version: "1.0.0", name: "Hello", digest: "sha256:" + "0".repeat(64), files: 3, bytes: 400 };

const pageRows = () => within(screen.getByRole("list", { name: "Page" })).getAllByRole("listitem").map((li) => li.textContent);

describe("the consent's page", () => {
  it("lists the operations a page may ask, and those of a fresh login (extflow.DrawConsent's Page row)", () => {
    render(<ConsentView consent={{ ...BASE, page: { ops: ["auth.status", "hello.set_key"], sensitive: ["hello.set_key"] } }} />);
    expect(pageRows()).toEqual(["a web page in Settings, sandboxed: it may ask the admin helper auth.status, hello.set_key (of a fresh login: hello.set_key)"]);
  });

  it("says a page that asks nothing, and draws no row for a tree with no page", () => {
    const first = render(<ConsentView consent={{ ...BASE, page: { ops: [], sensitive: [] } }} />);
    expect(pageRows()).toEqual(["a web page in Settings, sandboxed: it asks nothing of the box"]);
    first.unmount();
    render(<ConsentView consent={BASE} />);
    expect(screen.queryByRole("list", { name: "Page" })).not.toBeInTheDocument();
  });
});

describe("the consent's Provides row", () => {
  it("names each contract the tree provides with its risk, after the risk (extflow.DrawConsent's Provides row)", () => {
    const risk = { level: "elevated" as const, reasons: [{ level: "elevated" as const, text: "provides trigger@1: can start agent runs" }] };
    render(<ConsentView consent={{ ...BASE, risk, provides: ["trigger@1: can start agent runs", "repo-host@1: holds code-host credentials"] }} />);
    const rows = within(screen.getByRole("list", { name: "Provides" })).getAllByRole("listitem").map((li) => li.textContent);
    expect(rows).toEqual(["trigger@1: can start agent runs", "repo-host@1: holds code-host credentials"]);
    const head = screen.getByRole("list", { name: "Why" }).compareDocumentPosition(screen.getByRole("list", { name: "Provides" }));
    expect(head & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("draws no row for a tree that provides nothing", () => {
    render(<ConsentView consent={BASE} />);
    expect(screen.queryByRole("list", { name: "Provides" })).not.toBeInTheDocument();
  });

  it("names each core contract the tree consumes with its risk, after Provides (DrawConsent's Consumes row)", () => {
    const line = "run-state@1: reads the box's runs: their repositories, threads, phases and times";
    render(<ConsentView consent={{ ...BASE, provides: ["trigger@1: can start agent runs"], consumes: [line] }} />);
    const rows = within(screen.getByRole("list", { name: "Consumes" })).getAllByRole("listitem").map((li) => li.textContent);
    expect(rows).toEqual([line]);
    const order = screen.getByRole("list", { name: "Provides" }).compareDocumentPosition(screen.getByRole("list", { name: "Consumes" }));
    expect(order & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("draws no Consumes row for a tree that consumes nothing", () => {
    render(<ConsentView consent={BASE} />);
    expect(screen.queryByRole("list", { name: "Consumes" })).not.toBeInTheDocument();
  });
});

describe("the services' network (extflow.networkWord)", () => {
  const units = { packages: [], units: [{ name: "abox-x.service", user: "dynamic" }], units_network: true, hooks: [], files: [], data: [], credentials: [] };
  const diff = { from_version: "1.0.0", from_digest: "", manifest: [], texts: [], files: [], contracts: [], drops: [],
    service_network: { old: false, new: true } };

  it("is named in the units' row, and in an update that adds it", () => {
    render(<ConsentView consent={{ ...BASE, as_root: units, diff }} />);
    expect(screen.getByText(/abox-x\.service .* sandboxed, with the network: /)).toBeInTheDocument();
    expect(screen.getByText("The services' network: no network → with the network.")).toBeInTheDocument();
  });
});

it("names the data hooks that run as the agents", () => {
  render(<ConsentView consent={{ ...BASE, agents: { path: [], env: [], dirs: [], prepare: [], skills: [], units: [], hooks: ["backup", "restore"] } }} />);
  expect(screen.getByText("hooks as the agents: backup, restore; sandboxed, no network")).toBeInTheDocument();
});

describe("the consent's closing line", () => {
  const asRoot = (over: Partial<NonNullable<OpConsent["as_root"]>>): OpConsent => ({
    ...BASE,
    as_root: { packages: [], units: [], units_network: false, hooks: [], files: [], data: [], credentials: [], ...over },
  });
  const closing = (consent: OpConsent): string => {
    const view = render(<ConsentView consent={consent} />);
    const text = screen.getByText(/from outside abox/).textContent ?? "";
    view.unmount();
    return text;
  };

  it("says root code only when something runs as root or the risk is root's (extflow.consentClosing)", () => {
    expect(closing(BASE)).toMatch(/^This is code from outside abox\./);
    expect(closing(asRoot({ units: [{ name: "abox-hello.service", user: "dynamic" }] }))).toMatch(/^This is code from outside abox\./);
    for (const root of [
      asRoot({ packages: ["jq"] }),
      asRoot({ hooks: ["up"] }),
      asRoot({ units: [{ name: "abox-hello.service", user: "" }] }),
      { ...BASE, risk: { level: "root-equivalent" as const, reasons: [] } },
    ]) {
      expect(closing(root)).toMatch(/^This is root code from outside abox\./);
    }
  });
});

describe("an update's answer", () => {
  it("says there is nothing to update when the repository has no version tag above the recorded one", () => {
    const { container } = render(<UpdateAnswer answer={{ digest: "", newest: "v1.2.0" }} />);
    expect(container).toHaveTextContent("Nothing to update: the repository has no version tag above v1.2.0.");
  });
});
