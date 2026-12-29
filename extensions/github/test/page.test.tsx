import { readFileSync } from "node:fs";
import { join } from "node:path";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { installStub } from "../../../web/kit/stub.js";

/** The github extension's page, run as its frame runs it on a stub of the page kit: it asks its own ops (github.*)
 * and abox's reads only. */

const WEB = join(import.meta.dirname, "..", "web");
const read = (name: string) => readFileSync(join(WEB, name), "utf8");
const BODY = /<body>([\s\S]*)<\/body>/.exec(read("index.html"))?.[1] ?? "";
const SCRIPTS = [read("view.js"), read("repos.js"), read("app.js")];

const IN_9_DAYS = new Date(Date.now() + 9.5 * 86400000).toISOString();
const STATUS_APP = {
  mode: "app",
  sealed: { github_token: true, github_app_key: true },
  app: { ok: true, app_id: 123456, slug: "abox-my-box", name: "abox-my-box", login: "abox-my-box[bot]", missing: [], installations: [{ id: 1, account: "acme", type: "Organization" }] },
  login: "abox-my-box[bot]",
};
const STATUS_TOKEN = {
  mode: "token",
  sealed: { github_token: true, github_app_key: false },
  token: { ok: true, login: "charlie", scopes: ["repo"], expires: IN_9_DAYS },
  login: "charlie",
};
const REPOS = { file: "/home/admin/.config/abox/config.json", repos: [{ slug: "acme/api" }, { slug: "acme/web" }] };

const OP = "0123456789abcdef";

class KitError extends Error {
  kind: string;
  constructor(kind: string, message: string) {
    super(message);
    this.name = "AboxError";
    this.kind = kind;
  }
}
const refused = (message: string) => Promise.reject(new KitError("refused", message));

const READS = ["github.status", "repos.list", "repos.host"];

type Answer = (args: Record<string, unknown>) => Promise<unknown>;

function page(ops: Record<string, Answer>, { returned = null as string | null, poll = (() => new Promise(() => undefined)) as () => Promise<unknown> } = {}) {
  const calls: { call: string; name: string; args: Record<string, unknown> }[] = [];
  const answer = (call: string) => (name: string, args: Record<string, unknown> = {}) => {
    calls.push({ call, name, args });
    const found = ops[name];
    return found === undefined ? Promise.reject(new KitError("refused", `no answer for ${name}`)) : found(args);
  };
  installStub(window, {});
  const kit = {
    ui: abox.ui,
    op: answer("op"),
    handoff: answer("handoff"),
    openLink: (url: string) => {
      calls.push({ call: "openLink", name: url, args: {} });
      return Promise.resolve({ opened: true });
    },
    poll: (id: string) => {
      calls.push({ call: "poll", name: id, args: {} });
      return poll();
    },
    returned,
    theme: () => "light",
    onTheme: () => undefined,
  };
  vi.stubGlobal("abox", kit);
  document.body.innerHTML = BODY;
  for (const source of SCRIPTS) (0, eval)(source);
  return {
    calls,
    writes: () => calls.filter((c) => !READS.includes(c.name)),
    count: (name: string) => calls.filter((c) => c.name === name).length,
  };
}

/** A credential's row, named by its title. */
function row(text: string): HTMLElement {
  return within(screen.getByRole("list", { name: "GitHub credentials" })).getByRole("listitem", { name: text });
}

async function click(rowTitle: string, button: string) {
  await screen.findByText(/The box works on GitHub|not known/);
  fireEvent.click(within(row(rowTitle)).getByRole("button", { name: button }));
}

afterEach(() => {
  document.body.innerHTML = "";
});

const ok = (value: unknown) => () => Promise.resolve(value);

describe("the GitHub page", () => {
  it("shows the mode, its login, each credential and its probe", async () => {
    page({ "github.status": ok(STATUS_APP) });
    expect(await screen.findByText("The box works on GitHub as a GitHub App")).toBeInTheDocument();
    expect(screen.getByText("abox-my-box[bot]")).toBeInTheDocument();
    const token = row("Token");
    expect(within(token).getByText("sealed")).toBeInTheDocument();
    expect(token.textContent).toContain("Not tested yet.");
    expect(within(token).getByRole("button", { name: "Switch to the token" })).toBeInTheDocument();
    const app = row("GitHub App");
    expect(within(app).getByText("in use")).toBeInTheDocument();
    expect(app.textContent).toContain("App abox-my-box (id 123456)");
    expect(within(app).getByText("Installed on acme.")).toBeInTheDocument();
    expect(within(app).queryByRole("button", { name: /Switch/ })).not.toBeInTheDocument();
    // the other credentials are the core's Credentials tab's
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
  });

  it("says when the token expires, and a probe's failure in words", async () => {
    const failing = { ...STATUS_TOKEN, sealed: { github_token: true, github_app_key: true }, app: { ok: false, app_id: 7, error: "the App lacks the permissions issues" } };
    page({ "github.status": ok(failing) });
    await screen.findByText("The box works on GitHub with a token");
    expect(row("Token").textContent).toContain("expires in 9 days");
    expect(within(row("GitHub App")).getByText("failed")).toBeInTheDocument();
    expect(within(row("GitHub App")).getByText("The App lacks the permissions issues.")).toBeInTheDocument();
  });

  it("replaces the token once and keeps it nowhere", async () => {
    const secret = "ghp_tok1";
    const { writes, count } = page({ "github.status": ok(STATUS_APP), "github.set_token": ok({ sealed: "github_token", login: "charlie", mode: "app" }) });
    await click("Token", "Replace");
    const form = screen.getByRole("form", { name: "Replace the GitHub token" });
    const field = within(form).getByLabelText("Token");
    expect(field).toHaveAttribute("type", "password");
    expect(field).toHaveAttribute("autocomplete", "new-password");
    expect(field).toHaveValue("");
    fireEvent.change(field, { target: { value: ` ${secret} ` } });
    fireEvent.click(within(form).getByRole("button", { name: "Replace the token" }));
    await waitFor(() => expect(screen.queryByRole("form")).not.toBeInTheDocument());
    expect(writes()).toEqual([{ call: "op", name: "github.set_token", args: { token: secret } }]);
    await waitFor(() => expect(count("github.status")).toBe(2));
    expect(document.body.innerHTML).not.toContain(secret);
  });

  it("shows the op's refusal (its result.error), with the field already empty", async () => {
    const secret = "ghp_bad1";
    const { writes } = page({ "github.status": ok(STATUS_APP), "github.set_token": ok({ error: "the token was not sealed: GitHub rejected the token (HTTP 401)" }) });
    await click("Token", "Replace");
    const form = screen.getByRole("form", { name: "Replace the GitHub token" });
    fireEvent.change(within(form).getByLabelText("Token"), { target: { value: secret } });
    fireEvent.click(within(form).getByRole("button", { name: "Replace the token" }));
    expect(await within(form).findByText("The token was not sealed: GitHub rejected the token (HTTP 401).")).toBeInTheDocument();
    expect(within(form).getByLabelText("Token")).toHaveValue("");
    expect(within(form).getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(writes()).toHaveLength(1);
    expect(document.body.innerHTML).not.toContain(secret);
  });

  it("says how to get a fresh login link when the box answers that the login is too old", async () => {
    page({ "github.status": ok(STATUS_APP), "github.set_token": () => Promise.reject(new KitError("fresh-login", "this needs a login of the last 10 minutes")) });
    await click("Token", "Replace");
    const form = screen.getByRole("form", { name: "Replace the GitHub token" });
    fireEvent.change(within(form).getByLabelText("Token"), { target: { value: "ghp_x" } });
    fireEvent.click(within(form).getByRole("button", { name: "Replace the token" }));
    expect(await within(form).findByText("This needs a fresh login link")).toBeInTheDocument();
    expect(within(form).getByText("This needs a login of the last 10 minutes.")).toBeInTheDocument();
    expect(within(form).queryByLabelText("Token")).not.toBeInTheDocument();
    fireEvent.click(within(form).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("form")).not.toBeInTheDocument();
  });

  it("seals the App's key from its .pem file", async () => {
    // assembled at run time: tests/secrets.test.sh refuses a committed PEM header
    const kind = "RSA";
    const pem = `-----BEGIN ${kind} PRIVATE KEY-----\nAAAA\n-----END ${kind} PRIVATE KEY-----\n`;
    const { writes } = page({ "github.status": ok(STATUS_APP), "github.set_app": ok({ sealed: "github_app_key", app_id: 123456, mode: "app" }) });
    await click("GitHub App", "Replace key");
    const form = screen.getByRole("form", { name: "Replace the GitHub App's key" });
    fireEvent.change(within(form).getByLabelText("App ID"), { target: { value: "123456" } });
    await userEvent.upload(within(form).getByLabelText("Private key (.pem)"), new File([pem], "abox.pem", { type: "application/x-pem-file" }));
    fireEvent.click(within(form).getByRole("button", { name: "Replace the key" }));
    await waitFor(() => expect(screen.queryByRole("form")).not.toBeInTheDocument());
    expect(writes()).toEqual([{ call: "op", name: "github.set_app", args: { app_id: "123456", key: pem } }]);
    expect(document.body.innerHTML).not.toContain("AAAA");
  });

  it("refuses a file larger than an App's key without sending it", async () => {
    const { writes } = page({ "github.status": ok(STATUS_APP), "github.set_app": ok({}) });
    await click("GitHub App", "Replace key");
    const form = screen.getByRole("form", { name: "Replace the GitHub App's key" });
    fireEvent.change(within(form).getByLabelText("App ID"), { target: { value: "123456" } });
    await userEvent.upload(within(form).getByLabelText("Private key (.pem)"), new File(["x".repeat(16 * 1024 + 1)], "big.pem"));
    fireEvent.click(within(form).getByRole("button", { name: "Replace the key" }));
    expect(await within(form).findByText("That file is larger than an App's private key (16 KiB at most).")).toBeInTheDocument();
    expect(writes()).toEqual([]);
  });

  it("tests the token now, shows its probe, then reads the credentials again", async () => {
    const { writes, count } = page({ "github.status": ok(STATUS_APP), "github.test": ok({ token: { ok: true, login: "charlie", scopes: ["repo"], expires: null } }) });
    await click("Token", "Test now");
    await waitFor(() => expect(writes()).toEqual([{ call: "op", name: "github.test", args: { which: "token" } }]));
    await waitFor(() => expect(count("github.status")).toBe(2));
    expect(await screen.findByText("Tested: GitHub accepts it.")).toBeInTheDocument();
    await waitFor(() => expect(row("Token").textContent).toContain("as charlie"));
  });

  it("switches to the token once confirmed, reading the credentials again once", async () => {
    const { writes, count } = page({ "github.status": ok(STATUS_APP), "github.use": ok({ mode: "token" }) });
    await click("Token", "Switch to the token");
    const form = screen.getByRole("form", { name: "Work on GitHub with the token?" });
    expect(writes()).toEqual([]);
    fireEvent.click(within(form).getByRole("button", { name: "Switch to the token" }));
    await waitFor(() => expect(screen.queryByRole("form")).not.toBeInTheDocument());
    expect(writes()).toEqual([{ call: "op", name: "github.use", args: { mode: "token" } }]);
    await waitFor(() => expect(count("github.status")).toBe(2));
  });
});

describe("the GitHub page: an App from the browser", () => {
  const CONVERTED = { app_id: 42, slug: "abox-test", owner: "acme", login: "abox-test[bot]", install_url: "https://github.com/apps/abox-test/installations/new", mode: "app" };
  const APP_STATUS = (repos: string[], missing: string[] = []) => ({
    app_id: 42,
    slug: "abox-test",
    install_url: CONVERTED.install_url,
    installations: repos.length === 0 ? [] : [{ id: 9, account: "acme", type: "Organization", missing, repos, truncated: false }],
    truncated: false,
  });

  it("is offered on a token box, and in App mode only with no sealed key or one that GitHub rejects", async () => {
    page({ "github.status": ok(STATUS_APP) });
    await screen.findByText("The box works on GitHub as a GitHub App");
    expect(screen.queryByRole("button", { name: "Create an App" })).not.toBeInTheDocument();
    document.body.innerHTML = "";
    const fresh = { mode: "app", sealed: { github_token: false, github_app_key: false }, login: null };
    page({ "github.status": ok(fresh) });
    await screen.findByText("The box works on GitHub as a GitHub App");
    expect(within(row("GitHub App")).getByRole("button", { name: "Create an App" })).toBeInTheDocument();
    document.body.innerHTML = "";
    const rejected = { ...STATUS_APP, app: { ok: false, app_id: 123456, error: "key-rejected: GitHub rejected the App's key (401)", rejected: true }, login: null };
    page({ "github.status": ok(rejected) });
    await screen.findByText("The box works on GitHub as a GitHub App");
    expect(within(row("GitHub App")).getByRole("button", { name: "Create an App" })).toBeInTheDocument();
    document.body.innerHTML = "";
    const late = { ...STATUS_APP, app: { ok: false, app_id: 123456, error: "The box's clock is off by more than a minute" }, login: null };
    page({ "github.status": ok(late) });
    await screen.findByText("The box works on GitHub as a GitHub App");
    expect(within(row("GitHub App")).queryByRole("button", { name: "Create an App" })).toBeNull();
  });

  it("shows use's refusal of a credential GitHub rejects, with its hint", async () => {
    const hint = "GitHub rejected the box's token. It may have expired or been revoked. Run sudo abox github token to replace it.";
    page({ "github.status": ok(STATUS_APP), "github.use": () => refused(`the box was not switched to the token: bad credentials. ${hint}`) });
    await click("Token", "Switch to the token");
    const form = screen.getByRole("form", { name: "Work on GitHub with the token?" });
    fireEvent.click(within(form).getByRole("button", { name: "Switch to the token" }));
    expect(await within(form).findByText(`The box was not switched to the token: bad credentials. ${hint}`)).toBeInTheDocument();
  });

  it("begins the hand-off once, through the kit, with the repositories' owner, and stays pending while the window leaves", async () => {
    const { writes } = page({ "github.status": ok(STATUS_TOKEN), "repos.list": ok(REPOS), "github.app_begin": ok({ flow: "fedcba9876543210" }) });
    await click("GitHub App", "Create an App");
    const form = screen.getByRole("form", { name: "Create the box's GitHub App" });
    await userEvent.type(within(form).getByLabelText("Name (optional)"), " abox-test ");
    await userEvent.click(within(form).getByLabelText(/push changes to/));
    fireEvent.click(within(form).getByRole("button", { name: "Continue to GitHub" }));
    await waitFor(() => expect(writes()).toEqual([{ call: "handoff", name: "github.app_begin", args: { name: "abox-test", owner: "acme", workflows: true } }]));
    expect(within(form).getByRole("button", { name: "Continue to GitHub" })).toBeInTheDocument();
  });

  it("asks for the owner when the repositories have several, then begins with the organisation named", async () => {
    const { writes } = page({
      "github.status": ok(STATUS_TOKEN),
      "repos.list": ok({ repos: [{ slug: "acme/api" }, { slug: "bob/web" }] }),
      "github.app_begin": ok({ flow: "fedcba9876543210" }),
    });
    await click("GitHub App", "Create an App");
    const form = screen.getByRole("form", { name: "Create the box's GitHub App" });
    const owner = within(form).getByLabelText("Owner of the repositories");
    await waitFor(() => expect(writes()).toEqual([]));
    expect(owner).toHaveValue("");
    fireEvent.click(within(form).getByRole("button", { name: "Continue to GitHub" }));
    expect(await within(form).findByText("Name the owner of the repositories. A private App installs only on its owner.")).toBeInTheDocument();
    expect(writes()).toEqual([]);
    await userEvent.type(within(form).getByLabelText("Owner of the repositories"), "acme");
    await userEvent.click(within(form).getByLabelText("This is an organisation"));
    fireEvent.click(within(form).getByRole("button", { name: "Continue to GitHub" }));
    await waitFor(() => expect(writes()).toEqual([{ call: "handoff", name: "github.app_begin", args: { org: "acme", workflows: false } }]));
  });

  it("creates the App of a fresh box with no repository: a personal account, or an organisation", async () => {
    for (const [isOrg, args] of [
      [false, { owner: "charlie", workflows: false }],
      [true, { org: "charlie", workflows: false }],
    ] as const) {
      document.body.innerHTML = "";
      const { writes } = page({ "github.status": ok({ ...STATUS_TOKEN, sealed: { github_token: false, github_app_key: false }, token: undefined, login: null }), "repos.list": ok({ repos: [] }), "github.app_begin": ok({ flow: "fedcba9876543210" }) });
      await click("GitHub App", "Create an App");
      const form = screen.getByRole("form", { name: "Create the box's GitHub App" });
      await userEvent.type(within(form).getByLabelText("Owner of the repositories"), "charlie");
      if (isOrg) await userEvent.click(within(form).getByLabelText("This is an organisation"));
      fireEvent.click(within(form).getByRole("button", { name: "Continue to GitHub" }));
      await waitFor(() => expect(writes()).toEqual([{ call: "handoff", name: "github.app_begin", args }]));
    }
  });

  it("keeps a refusal in the form", async () => {
    page({ "github.status": ok(STATUS_TOKEN), "repos.list": ok(REPOS), "github.app_begin": () => refused("the box already acts as a GitHub App") });
    await click("GitHub App", "Create an App");
    const form = screen.getByRole("form", { name: "Create the box's GitHub App" });
    await waitFor(() => expect(within(form).getByLabelText("Owner of the repositories")).toHaveValue("acme"));
    fireEvent.click(within(form).getByRole("button", { name: "Continue to GitHub" }));
    expect(await within(form).findByText("The box already acts as a GitHub App.")).toBeInTheDocument();
    expect(within(form).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("back from GitHub: the key sealed, the install link opened through the kit, the repositories compared", async () => {
    let installed: string[] = ["acme/api"];
    const { calls, count } = page(
      { "github.status": ok(STATUS_APP), "repos.list": ok(REPOS), "github.app_status": () => Promise.resolve(APP_STATUS(installed)) },
      { returned: OP, poll: () => Promise.resolve(CONVERTED) },
    );
    const created = screen.getByRole("region", { name: "The new GitHub App" });
    expect(await within(created).findByText("abox-test")).toBeInTheDocument();
    expect(calls.filter((c) => c.call === "poll")).toEqual([{ call: "poll", name: OP, args: {} }]);
    expect(created.textContent).toMatch(/its key is sealed on the box/i);
    // a page opens nothing itself: the kit asks the UI, which names the host to the admin
    expect(within(created).queryByRole("link")).not.toBeInTheDocument();
    fireEvent.click(within(created).getByRole("button", { name: "Install it on GitHub" }));
    expect(calls.filter((c) => c.call === "openLink")).toEqual([{ call: "openLink", name: CONVERTED.install_url, args: {} }]);
    const list = await within(created).findByRole("list", { name: "The App's installation" });
    expect(within(list).getByText("acme/api").closest("li")?.textContent).toContain("installed");
    expect(within(list).getByText("acme/web").closest("li")?.textContent).toContain("not installed yet");
    await waitFor(() => expect(count("github.status")).toBe(2));
    installed = ["acme/api", "ACME/web"];
    fireEvent.click(within(created).getByRole("button", { name: "Check now" }));
    expect(await within(created).findByText("The App reaches every repository of the box.")).toBeInTheDocument();
    expect(count("repos.list")).toBe(1);
    fireEvent.click(within(created).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("region", { name: "The new GitHub App" })).not.toBeInTheDocument();
  });

  it("back from GitHub: an installation whose permissions are not accepted says so", async () => {
    page(
      { "github.status": ok(STATUS_APP), "repos.list": ok({ repos: [{ slug: "acme/api" }] }), "github.app_status": ok(APP_STATUS(["acme/api"], ["contents"])) },
      { returned: OP, poll: () => Promise.resolve(CONVERTED) },
    );
    const created = screen.getByRole("region", { name: "The new GitHub App" });
    expect(await within(created).findByText("installed, its permissions not accepted yet")).toBeInTheDocument();
  });

  it("back from GitHub: a conversion the op refused says why", async () => {
    page(
      { "github.status": ok(STATUS_TOKEN) },
      { returned: OP, poll: () => Promise.resolve({ error: "the App abox-test was created under mallory, but the box's repositories belong to acme" }) },
    );
    const created = screen.getByRole("region", { name: "The new GitHub App" });
    expect(await within(created).findByText(/created under mallory/)).toBeInTheDocument();
    expect(within(created).getByText("The App was not added")).toBeInTheDocument();
  });

  it("follows nothing when it came back with no operation", async () => {
    const { calls } = page({ "github.status": ok(STATUS_TOKEN) });
    await screen.findByText("The box works on GitHub with a token");
    expect(screen.queryByRole("region", { name: "The new GitHub App" })).not.toBeInTheDocument();
    expect(calls.map((c) => c.name)).toEqual(["repos.host", "github.status"]);
  });

  it("asks only its own ops and abox's reads, as its manifest declares", () => {
    const manifest = JSON.parse(readFileSync(join(WEB, "..", "extension.json"), "utf8")) as { web: { ops: string[] } };
    const asked = new Set([...(read("app.js") + read("repos.js")).matchAll(/(?:ask|abox\.op|abox\.handoff)\("([a-z_.]+)"/g)].map((m) => m[1]));
    for (const name of asked) expect(manifest.web.ops).toContain(name);
    expect(asked).toContain("repos.host");
    expect(manifest.web.ops.filter((name) => !name.startsWith("github."))).toEqual(["auth.status", "repos.list", "repos.host"]);
  });
});

describe("the GitHub page: the Repositories table", () => {
  const INSTALL = "https://github.com/apps/abox-my-box/installations/new";
  const HOST = {
    host: "github",
    title: "GitHub",
    connected: true,
    mode: "app",
    login: "abox-my-box[bot]",
    credential: { name: "github_app_key", state: "sealed" },
    repos: [
      { slug: "acme/api", level: "ok", text: "can push and open pull requests as abox-my-box[bot]" },
      { slug: "acme/web", level: "fail", text: `the GitHub App is not installed on acme/web. Install it: ${INSTALL}` },
    ],
  };
  const table = () => screen.findByRole("list", { name: "The box's repositories" });

  it("shows the rows abox github shows, each problem with its link opened through the kit", async () => {
    const { calls } = page({ "github.status": ok(STATUS_APP), "repos.host": ok(HOST) });
    const list = await table();
    const api = await within(list).findByRole("listitem", { name: "acme/api" });
    expect(api).toHaveTextContent("Can push and open pull requests as abox-my-box[bot].");
    expect(within(api).getByText("ok")).toBeInTheDocument();
    expect(within(api).queryByRole("button")).not.toBeInTheDocument();
    const web = within(list).getByRole("listitem", { name: "acme/web" });
    expect(within(web).getByText("failed")).toBeInTheDocument();
    fireEvent.click(within(web).getByRole("button", { name: "Open on GitHub" }));
    expect(calls.filter((c) => c.call === "openLink")).toEqual([{ call: "openLink", name: INSTALL, args: {} }]);
  });

  it("says when the box is not connected yet, as a state with its fix", async () => {
    page({ "github.status": ok(STATUS_TOKEN), "repos.host": ok({ host: "github", title: "GitHub", connected: false, repos: [], setup: "sudo abox github setup" }) });
    await table();
    expect(await screen.findByText("The box is not connected to GitHub yet. Add a token or create an App above to connect it.")).not.toHaveClass("error");
  });

  it("says when the box has no repository yet", async () => {
    page({ "github.status": ok(STATUS_APP), "repos.host": ok({ ...HOST, repos: [] }) });
    expect(await screen.findByText("The box has no repository yet. Run sudo abox repos add OWNER/REPO to add one.")).toBeInTheDocument();
  });
});
