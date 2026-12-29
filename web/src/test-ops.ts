import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect } from "vitest";

import { fakeApi, json, type Routes } from "@/test-server";


/** A session whose login is fresh (fakeApi's is stale against the real clock): a sensitive dialog shows its form. */
export const FRESH: Routes = {
  "/api/session": () =>
    json(200, { authenticated: true, expires_at: "2099-01-01T00:00:00Z", login_at: "2099-01-01T00:00:00Z", fresh_until: "2099-01-01T00:10:00Z" }),
};
export const STALE: Routes = {
  "/api/session": () =>
    json(200, { authenticated: true, expires_at: "2099-01-01T00:00:00Z", login_at: "2026-11-10T12:00:00Z", fresh_until: "2026-11-10T12:10:00Z" }),
};

export const done = (result: unknown) => json(200, { id: "a".repeat(16), ok: true, result });
export const refused = (status: number, error: string, kind = "refused", extra: object = {}) => json(status, { id: "a".repeat(16), error, kind, ...extra });
export const FRESH_LOGIN = () => json(403, { error: "fresh_login", detail: "this needs a login of the last 10 minutes. Run abox web to open a fresh link" });

export interface Sent {
  name: string;
  body: Record<string, unknown>;
  /** X-Abox-Via, only when the request carries it (an answer's proposal's plan or apply). */
  via?: string;
}

/** The session is fresh unless `extra` says; `reads` change nothing: `writes()` leaves them out. */
export function opsBox(ops: Record<string, (body: Record<string, unknown>) => Response>, reads: string[], extra: Routes = {}) {
  const sent: Sent[] = [];
  const routes: Routes = { ...FRESH, ...extra };
  for (const [name, answer] of Object.entries(ops)) {
    routes[`/api/ops/${name}`] = (_url, init) => {
      const body = typeof init.body === "string" ? (JSON.parse(init.body) as Record<string, unknown>) : {};
      const headers = init.headers as Record<string, string> | undefined;
      const via = headers?.["X-Abox-Via"];
      sent.push({ name, body, ...(via === undefined ? {} : { via }) });
      return answer(body);
    };
  }
  const asked = fakeApi(routes);
  return {
    asked,
    sent,
    writes: () => sent.filter((op) => !reads.includes(op.name)),
    count: (name: string) => sent.filter((op) => op.name === name).length,
  };
}

export function row(list: string, text: string | RegExp): HTMLElement {
  const items = within(screen.getByRole("list", { name: list })).getAllByRole("listitem");
  const found = items.find((item) => (typeof text === "string" ? (item.textContent ?? "").includes(text) : text.test(item.textContent ?? "")));
  if (found === undefined) throw new Error(`no row of ${list} names ${String(text)}`);
  return found;
}

export async function clickIn(list: string, text: string | RegExp, button: string | RegExp) {
  await screen.findByRole("list", { name: list });
  fireEvent.click(within(row(list, text)).getByRole("button", { name: button }));
}

export async function dialogReady(title: string | RegExp, button: string | RegExp): Promise<HTMLElement> {
  const dialog = await screen.findByRole("dialog", { name: title });
  await waitFor(() => expect(within(dialog).getByRole("button", { name: button })).toBeEnabled());
  return dialog;
}

/** A row's rarer action: its `⋯` menu, then the item (the menu is drawn on the page's body). */
export async function menuIn(list: string, text: string | RegExp, item: string) {
  await screen.findByRole("list", { name: list });
  fireEvent.click(within(row(list, text)).getByRole("button", { name: /^More for / }));
  fireEvent.click(screen.getByRole("menuitem", { name: item }));
}

/** A status badge's tone. */
export const toneOf = (text: HTMLElement) => text.closest("[data-tone]")?.getAttribute("data-tone");
