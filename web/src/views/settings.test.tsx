import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { renderRoute, renderView } from "@/test-render";
import { fakeApi, json, META, type Routes } from "@/test-server";
import { AUTH, PROVIDERS } from "@/test-settings";

import { SettingsCredentialsPage } from "./settings-credentials";
import { SettingsExtensionPage, SettingsIndex } from "./settings-page";
import { SettingsProvidersPage } from "./settings-providers";

const FRESH = {
  "/api/session": () =>
    json(200, { authenticated: true, expires_at: "2099-01-01T00:00:00Z", login_at: "2099-01-01T00:00:00Z", fresh_until: "2099-01-01T00:10:00Z" }),
};

const done = (result: unknown) => json(200, { id: "a".repeat(16), ok: true, result });

const READS = ["auth.status", "provider.list"];

interface Sent {
  name: string;
  body: unknown;
}

function box(ops: Record<string, (body: Record<string, unknown>) => Response>, extra: Routes = {}) {
  const sent: Sent[] = [];
  const routes: Routes = { ...FRESH, ...extra };
  for (const [name, answer] of Object.entries(ops)) {
    routes[`/api/ops/${name}`] = (_url, init) => {
      const body = typeof init.body === "string" ? (JSON.parse(init.body) as Record<string, unknown>) : {};
      sent.push({ name, body });
      return answer(body);
    };
  }
  const asked = fakeApi(routes);
  return {
    asked,
    writes: () => sent.filter((op) => !READS.includes(op.name)),
    count: (name: string) => sent.filter((op) => op.name === name).length,
  };
}

function row(list: string, text: string | RegExp): HTMLElement {
  const items = within(screen.getByRole("list", { name: list })).getAllByRole("listitem");
  const found = items.find((item) => (typeof text === "string" ? (item.textContent ?? "").includes(text) : text.test(item.textContent ?? "")));
  if (found === undefined) throw new Error(`no row of ${list} names ${String(text)}`);
  return found;
}

async function clickIn(list: string, text: string | RegExp, button: string) {
  await screen.findByRole("list", { name: list });
  fireEvent.click(within(row(list, text)).getByRole("button", { name: button }));
}

/** Opens a row's `⋯` menu: its items are in a menu of their own, outside the row. */
function menuOf(list: string, text: string): HTMLElement {
  fireEvent.click(within(row(list, text)).getByRole("button", { name: `More for ${text}` }));
  return screen.getByRole("menu", { name: `More for ${text}` });
}

async function dialogReady(title: string, button: string): Promise<HTMLElement> {
  const dialog = await screen.findByRole("dialog", { name: title });
  await waitFor(() => expect(within(dialog).getByRole("button", { name: button })).toBeEnabled());
  return dialog;
}

const LOGGED_IN = { sealed: true, applied: true, restarted: [] };

const PAGES = { "/api/meta": () => json(200, { ...META, pages: [{ id: "github", title: "GitHub", ops: ["auth.status", "auth.test"] }] }) };
const OP = "0123456789abcdef";

describe("Settings: the tabs", () => {
  it("are each extension's page, then Providers, Models and Credentials", async () => {
    box({ "provider.list": () => done(PROVIDERS) }, PAGES);
    renderView(<SettingsProvidersPage />, "/settings/providers");
    const tabs = screen.getByRole("navigation", { name: "Settings" });
    await waitFor(() => expect(within(tabs).getAllByRole("link").map((link) => [link.textContent, link.getAttribute("href")])).toEqual([
      ["GitHub", "/settings/x/github"],
      ["Providers", "/settings/providers"],
      ["Models", "/settings/models"],
      ["Credentials", "/settings/credentials"],
    ]));
    expect(within(tabs).getByRole("link", { name: "Providers" })).toHaveAttribute("aria-current", "page");
  });

  it("show an extension's icon from ext.list beside its page's name, at 16 px", async () => {
    const icon = "data:image/png;base64,iVBORw0KGgo=";
    box({ "provider.list": () => done(PROVIDERS), "ext.list": () => done({ file: "/home/charlie/.abox/config.json", extensions: [{ id: "github", name: "GitHub", description: "d", version: "1.3.0", configured: true, origin: "abox", options: {}, icon }] }) }, PAGES);
    renderView(<SettingsProvidersPage />, "/settings/providers");
    const tabs = screen.getByRole("navigation", { name: "Settings" });
    const github = await within(tabs).findByRole("link", { name: "GitHub" });
    await waitFor(() => expect(github.querySelector("img")).toHaveAttribute("src", icon));
    expect(github.querySelector("img")).toHaveAttribute("width", "16");
    expect(github).toHaveTextContent(/^GitHub$/);
    expect(within(tabs).getByRole("link", { name: "Providers" }).querySelector("img")).toBeNull();
  });

  it("/settings goes to the first: an extension's page, or Providers on a box with none", async () => {
    box({}, PAGES);
    const first = renderView(<SettingsIndex />, "/settings");
    await waitFor(() => expect(window.location.pathname).toBe("/settings/x/github"));
    first.unmount();
    box({});
    renderView(<SettingsIndex />, "/settings");
    await waitFor(() => expect(window.location.pathname).toBe("/settings/providers"));
  });
});

describe("Settings: credentials", () => {
  it("lists every credential the box holds, sealed or missing, with nothing to do", async () => {
    box({ "auth.status": () => done(AUTH) });
    renderView(<SettingsCredentialsPage />, "/settings/credentials");
    const list = await screen.findByRole("list", { name: "Credentials" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(AUTH.credentials.length);
    expect(within(row("Credentials", "Extension github's github_app_key")).getByText("sealed")).toBeInTheDocument();
    expect(within(row("Credentials", "Extension hindsight's hindsight_db_password")).getByText("missing")).toBeInTheDocument();
    const unused = within(row("Credentials", "Extension github's github_token")).getByText("not used (auth app)");
    expect(unused.closest("[data-tone]")).toHaveAttribute("data-tone", "neutral");
    expect(within(row("Credentials", "Provider deepseek key")).getByText("provider_deepseek")).toBeInTheDocument();
    expect(within(list).queryByRole("button")).not.toBeInTheDocument();
  });

  it("shows a box not connected to GitHub yet as a state with its fix, not a failure", async () => {
    const credentials = AUTH.credentials.map((c) =>
      c.name === "github_app_key" ? { ...c, sealed: false, not_connected: "sudo abox github setup" } : c,
    );
    box({ "auth.status": () => done({ ...AUTH, credentials }) });
    renderView(<SettingsCredentialsPage />, "/settings/credentials");
    await screen.findByRole("list", { name: "Credentials" });
    const github = row("Credentials", "Extension github's github_app_key");
    const state = within(github).getByText("not connected yet");
    expect(state.closest("[data-tone]")).toHaveAttribute("data-tone", "neutral");
    expect(github).toHaveTextContent("The box is not connected yet. Run sudo abox github setup to connect it.");
    expect(within(github).queryByText("missing")).not.toBeInTheDocument();
  });
});

describe("Settings: an extension's page", () => {
  const frame = () => screen.findByTitle("GitHub");

  it("is framed sandboxed, from /x/ID/, with the operation it came back with", async () => {
    box({}, PAGES);
    renderRoute("/settings/x/:id", <SettingsExtensionPage />, `/settings/x/github?op=${OP}`);
    const page = await frame();
    expect(page.tagName).toBe("IFRAME");
    expect(page).toHaveAttribute("sandbox", "allow-scripts allow-forms");
    expect(page.getAttribute("sandbox")).not.toContain("allow-popups");
    expect(page).toHaveAttribute("src", `/x/github/?op=${OP}`);
    expect(within(screen.getByRole("navigation", { name: "Settings" })).getByRole("link", { name: "GitHub" })).toHaveAttribute("aria-current", "page");
  });

  it("opens a page's link in a new tab only on the admin's click in a dialog naming its host", async () => {
    box({}, PAGES);
    renderRoute("/settings/x/:id", <SettingsExtensionPage />, "/settings/x/github");
    const page = (await frame()) as HTMLIFrameElement;
    const win = page.contentWindow as Window;
    const post = vi.spyOn(win, "postMessage").mockImplementation(() => undefined);
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    const link = (id: number) => window.dispatchEvent(new MessageEvent("message", { data: { abox: "call", id, call: "openLink", url: "https://github.com/apps/abox-test/installations/new" }, origin: "null", source: win }));
    link(1);
    const dialog = await screen.findByRole("dialog", { name: "Open github.com in a new tab?" });
    expect(open).not.toHaveBeenCalled();
    // focus on Cancel: an Enter the page times into the admin's typing does not open the link
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "Cancel" })).toHaveFocus());
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(post).toHaveBeenCalledWith({ abox: "reply", id: 1, ok: true, result: { opened: false } }, "*"));
    expect(open).not.toHaveBeenCalled();
    const clock = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 60_000);
    link(2);
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Open github.com" }));
    await waitFor(() => expect(post).toHaveBeenCalledWith({ abox: "reply", id: 2, ok: true, result: { opened: true } }, "*"));
    expect(open).toHaveBeenCalledExactlyOnceWith("https://github.com/apps/abox-test/installations/new", "_blank", "noopener,noreferrer");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    clock.mockRestore();
    open.mockRestore();
  });

  it("heads the page with its extension's icon from ext.list, the page's icon until it answers", async () => {
    const icon = "data:image/png;base64,iVBORw0KGgo=";
    box({ "ext.list": () => done({ file: "/home/charlie/.abox/config.json", extensions: [{ id: "github", name: "GitHub", description: "d", version: "1.3.0", configured: true, origin: "abox", options: {}, icon }] }) }, PAGES);
    renderRoute("/settings/x/:id", <SettingsExtensionPage />, "/settings/x/github");
    await frame();
    const section = screen.getByRole("region", { name: "GitHub" });
    await waitFor(() => expect(section.querySelector("img")).toHaveAttribute("src", icon));
  });

  it("drops an op that is not an operation id, and says so for a page no extension has", async () => {
    box({}, PAGES);
    const first = renderRoute("/settings/x/:id", <SettingsExtensionPage />, "/settings/x/github?op=../../api/runs");
    expect(await frame()).toHaveAttribute("src", "/x/github/");
    first.unmount();
    box({}, PAGES);
    renderRoute("/settings/x/:id", <SettingsExtensionPage />, "/settings/x/nope");
    expect(await screen.findByText("No such page")).toBeInTheDocument();
    expect(screen.queryByTitle("GitHub")).not.toBeInTheDocument();
  });

  it("shows a returned hand-off's answer when the extension has no page, with the way back to the extensions", async () => {
    const poll = (status: number, answer: object) => () => json(200, { state: "done", status, answer });
    box({ [OP]: poll(200, { ok: true, result: { lines: ["The app is installed."] } }) }, PAGES);
    const first = renderRoute("/settings/x/:id", <SettingsExtensionPage />, `/settings/x/acme?op=${OP}`);
    expect(await screen.findByLabelText("The answer")).toHaveTextContent("The app is installed.");
    expect(screen.getByRole("link", { name: "Back to Extensions" })).toHaveAttribute("href", "/config/extensions");
    expect(screen.queryByText("No such page")).not.toBeInTheDocument();
    first.unmount();
    box({ [OP]: poll(400, { error: "the code expired", kind: "refused" }) }, PAGES);
    renderRoute("/settings/x/:id", <SettingsExtensionPage />, `/settings/x/acme?op=${OP}`);
    expect(await screen.findByText("The operation failed")).toBeInTheDocument();
  });

  it("answers its frame's declared asks only, and sends it the theme on load", async () => {
    const { writes } = box({ "auth.test": () => done({ ok: true, results: {} }), "config.read": () => done({}) }, PAGES);
    renderRoute("/settings/x/:id", <SettingsExtensionPage />, "/settings/x/github");
    const page = (await frame()) as HTMLIFrameElement;
    const win = page.contentWindow as Window;
    const post = vi.spyOn(win, "postMessage").mockImplementation(() => undefined);
    fireEvent.load(page);
    expect(post).toHaveBeenCalledWith({ abox: "theme", theme: "light" }, "*");
    const ask = (id: number, name: string) => window.dispatchEvent(new MessageEvent("message", { data: { abox: "call", id, call: "op", name, args: { id: "github" } }, origin: "null", source: win }));
    ask(1, "config.read");
    ask(2, "auth.test");
    await waitFor(() => expect(post).toHaveBeenCalledWith({ abox: "reply", id: 2, ok: true, result: { ok: true, results: {} } }, "*"));
    expect(post).toHaveBeenCalledWith(expect.objectContaining({ abox: "reply", id: 1, ok: false }), "*");
    expect(writes()).toEqual([{ name: "auth.test", body: { id: "github" } }]);
  });
});

describe("Settings: providers", () => {
  it("lists each provider's key and users; a used one cannot be removed", async () => {
    box({ "provider.list": () => done(PROVIDERS) });
    renderView(<SettingsProvidersPage />, "/settings/providers");
    await screen.findByRole("list", { name: "Model providers" });
    const deepseek = row("Model providers", "deepseek");
    expect(within(deepseek).getByText("key sealed")).toBeInTheDocument();
    expect(within(deepseek).getByText(/Used by default model, Memory\. Change those models before you remove its key\./)).toBeInTheDocument();
    expect(within(deepseek).getByRole("button", { name: "Test" })).toBeEnabled();
    expect(within(deepseek).getByText("passed")).toBeInTheDocument();
    expect(within(menuOf("Model providers", "deepseek")).getByRole("menuitem", { name: "Remove" })).toBeDisabled();
    fireEvent.keyDown(document, { key: "Escape" });
    const groq = row("Model providers", "groq");
    expect(within(groq).getByText(/Not used by any model\./)).toBeInTheDocument();
    expect(within(groq).getByText("Not tested yet.")).toBeInTheDocument();
    expect(within(menuOf("Model providers", "groq")).getByRole("menuitem", { name: "Remove" })).toBeEnabled();
    fireEvent.keyDown(document, { key: "Escape" });
    const anthropic = row("Model providers", "anthropic");
    expect(within(anthropic).getByText("key missing")).toBeInTheDocument();
    expect(within(anthropic).getByText(/Used by role reviewer\./)).toBeInTheDocument();
    // no key to remove or test: its one action is adding it
    expect(within(anthropic).getAllByRole("button").map((button) => button.textContent)).toEqual(["Add key"]);
  });

  it("says sign-in, not a missing key, for the provider the harness runs on its own sign-in", async () => {
    const anthropicSignIn = { id: "anthropic", credential: "provider_anthropic", sealed: false, sign_in: true, users: ["default model"], env_names: ["ANTHROPIC_API_KEY"], testable: false };
    box({ "provider.list": () => done({ providers: [anthropicSignIn] }) });
    renderView(<SettingsProvidersPage />, "/settings/providers");
    await screen.findByRole("list", { name: "Model providers" });
    const anthropic = row("Model providers", "anthropic");
    expect(within(anthropic).getByText("sign-in")).toBeInTheDocument();
    expect(within(anthropic).queryByText("key missing")).not.toBeInTheDocument();
    expect(within(anthropic).getByText(/The harness uses its own sign-in for this provider, so no key is needed\./)).toBeInTheDocument();
  });

  it("removes an unused provider's key once confirmed, reading the providers again once", async () => {
    const { writes, count } = box({ "provider.list": () => done(PROVIDERS), "provider.logout": () => done({ removed: true }) });
    renderView(<SettingsProvidersPage />, "/settings/providers");
    await screen.findByRole("list", { name: "Model providers" });
    fireEvent.click(within(menuOf("Model providers", "groq")).getByRole("menuitem", { name: "Remove" }));
    const dialog = screen.getByRole("dialog", { name: "Remove groq's key?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove the key" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(writes()).toEqual([{ name: "provider.logout", body: { id: "groq" } }]);
    await waitFor(() => expect(count("provider.list")).toBe(2));
  });

  it("adds a missing key, tested by the box, and keeps it nowhere", async () => {
    const secret = "sk-ant-1";
    const { writes } = box({ "provider.list": () => done(PROVIDERS), "provider.login": () => done(LOGGED_IN) });
    renderView(<SettingsProvidersPage />, "/settings/providers");
    await clickIn("Model providers", "anthropic", "Add key");
    const dialog = await dialogReady("Add anthropic's key", "Seal the key");
    fireEvent.change(within(dialog).getByLabelText("API key"), { target: { value: secret } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Seal the key" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(writes()).toEqual([{ name: "provider.login", body: { id: "anthropic", key: secret, test: true } }]);
    expect(document.body.innerHTML).not.toContain(secret);
  });

  it("replaces a sealed key from the row's menu", async () => {
    const { writes } = box({ "provider.list": () => done(PROVIDERS), "provider.login": () => done(LOGGED_IN) });
    renderView(<SettingsProvidersPage />, "/settings/providers");
    await screen.findByRole("list", { name: "Model providers" });
    fireEvent.click(within(menuOf("Model providers", "deepseek")).getByRole("menuitem", { name: "Replace key" }));
    const dialog = await dialogReady("Replace deepseek's key", "Seal the key");
    fireEvent.change(within(dialog).getByLabelText("API key"), { target: { value: "sk-2" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Seal the key" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(writes()).toEqual([{ name: "provider.login", body: { id: "deepseek", key: "sk-2", test: true } }]);
  });

  it("adds another provider's key, checking its id first", async () => {
    const { writes } = box({ "provider.list": () => done(PROVIDERS), "provider.login": () => done(LOGGED_IN) });
    renderView(<SettingsProvidersPage />, "/settings/providers");
    fireEvent.click(await screen.findByRole("button", { name: "Add a provider's key" }));
    const dialog = await dialogReady("Add a provider's key", "Seal the key");
    fireEvent.change(within(dialog).getByLabelText("Provider"), { target: { value: "Open Router" } });
    fireEvent.change(within(dialog).getByLabelText("API key"), { target: { value: "sk-or-1" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Seal the key" }));
    expect(await within(dialog).findByText(/An ID has only lower-case letters/)).toBeInTheDocument();
    expect(writes()).toEqual([]);
    fireEvent.change(within(dialog).getByLabelText("Provider"), { target: { value: "openrouter" } });
    fireEvent.change(within(dialog).getByLabelText("API key"), { target: { value: "sk-or-1" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Seal the key" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(writes()).toEqual([{ name: "provider.login", body: { id: "openrouter", key: "sk-or-1", test: true } }]);
  });
});
