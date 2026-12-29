import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpImportPlan, OpRepos } from "@api/types";
import PLAN_JSON from "@golden/ops/secret-import-plan.json";

import { renderView } from "@/test-render";
import { CANDIDATES, DIGEST, INSPECTED, NOTICE, planOp, READS, REPOS, VALUES } from "@/test-config";
import { clickIn, dialogReady, done, FRESH_LOGIN, menuIn, opsBox, refused, row, STALE } from "@/test-ops";

import { ConfigReposPage, fieldsOf, type RepoForm } from "./config-repos";

const IMPORT_PLAN = PLAN_JSON as OpImportPlan;

describe("Configuration: repositories and their values", () => {
  it("lists each repository's entry, values and state", async () => {
    opsBox({ "repos.list": () => done(REPOS) }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await screen.findByRole("list", { name: "Repositories" });
    const api = row("Repositories", "acme/api");
    expect(within(api).getByText("enabled")).toBeInTheDocument();
    expect(within(api).getByText("npm ci")).toBeInTheDocument();
    expect(within(api).getByRole("button", { name: "Values (2)" })).toBeInTheDocument();
    const web = row("Repositories", "acme/web");
    expect(within(web).getByText("disabled")).toBeInTheDocument();
    expect(within(web).getByText("not applied yet")).toBeInTheDocument();
  });

  it("edits a repository's fields: only what changed, planned then applied", async () => {
    const { writes } = opsBox({ "repos.list": () => done(REPOS), "repos.set": planOp() }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Edit");
    const edit = await screen.findByRole("dialog", { name: "Edit acme/api" }); // once the login is known to be fresh
    expect(within(edit).getByRole("button", { name: "Plan" })).toBeDisabled();
    fireEvent.change(within(edit).getByLabelText("Test commands (one per line)"), { target: { value: "npm test\n\nnpm run lint\n" } });
    fireEvent.change(within(edit).getByLabelText("Parallel runs (1 to 4)"), { target: { value: "2" } });
    expect(within(edit).queryByLabelText(/settings/i)).not.toBeInTheDocument();
    fireEvent.click(within(edit).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Change acme/api?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`acme/api is changed. ${NOTICE}`)).toBeInTheDocument();
    const fields = { test: ["npm test", "npm run lint"], max_parallel_runs: 2 };
    expect(writes()).toEqual([
      { name: "repos.set", body: { slug: "acme/api", fields, step: "plan" } },
      { name: "repos.set", body: { slug: "acme/api", fields, step: "apply", digest: DIGEST } },
    ]);
  });

  it("sends agentd's five keys only when changed: on or off as set, emptied or default as null", () => {
    const entry = { slug: "acme/api", plan_first: true, keep_plan: false, plan_folder: "docs/plans", handoff_tokens: 500_000 };
    const form: RepoForm = { base: "", setup: "", test: "", enabled: "true", timeout: "", parallel: "", hint: "", planFirst: "true", keepPlan: "false", planFolder: "docs/plans", handoff: "500,000" };
    expect(fieldsOf(entry, form)).toEqual({ fields: {}, problems: [] });
    const on = { ...form, hint: "false", planFirst: "false", keepPlan: "true", planFolder: " notes/plans ", handoff: "1_000_000" };
    expect(fieldsOf(entry, on).fields).toEqual({ new_thread_hint: false, plan_first: false, keep_plan: true, plan_folder: "notes/plans", handoff_tokens: 1_000_000 });
    const back = { ...form, planFirst: "", keepPlan: "", planFolder: "", handoff: "" };
    expect(fieldsOf(entry, back)).toEqual({ fields: { plan_first: null, keep_plan: null, plan_folder: null, handoff_tokens: null }, problems: [] });
    expect(fieldsOf(entry, { ...form, parallel: "0" }).problems).toEqual(["Parallel runs must be a whole number of 1 or more, or empty for one run at a time."]);
    for (const planFolder of ["../up", "a/.git", "/abs", "a b"]) expect(fieldsOf(entry, { ...form, planFolder }).problems).toHaveLength(1);
    for (const handoff of ["19,999", "2,000,001", "1e6", "300000.5"]) expect(fieldsOf(entry, { ...form, handoff }).problems).toHaveLength(1);
  });

  it("shows agentd's five keys in the dialog, each at its default when not set, and plans the changed ones", async () => {
    const { writes } = opsBox({ "repos.list": () => done(REPOS), "repos.set": planOp() }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Edit");
    const edit = await screen.findByRole("dialog", { name: "Edit acme/api" });
    const chosen = (label: string) => within(edit).getByLabelText<HTMLSelectElement>(label).selectedOptions[0]?.textContent;
    expect([chosen("Hint on new issues"), chosen("Plan first"), chosen("Keep the plan")]).toEqual(["default (on)", "default (off)", "default (on)"]);
    expect(within(edit).getByLabelText("Plan folder")).toHaveAttribute("placeholder", "default (plans)");
    expect(within(edit).getByLabelText("Hand off at (tokens)")).toHaveAttribute("placeholder", "default (300,000)");
    expect(within(edit).getByLabelText("Plan first")).toHaveAccessibleDescription("Its project's value wins on the project's tasks, when it has one."); // acme/api is in shop
    fireEvent.change(within(edit).getByLabelText("Plan first"), { target: { value: "true" } });
    fireEvent.change(within(edit).getByLabelText("Hand off at (tokens)"), { target: { value: "10" } });
    expect(within(edit).getByText(/The handoff must be a whole number of tokens/)).toBeInTheDocument();
    expect(within(edit).getByRole("button", { name: "Plan" })).toBeDisabled();
    fireEvent.change(within(edit).getByLabelText("Hand off at (tokens)"), { target: { value: "400,000" } });
    fireEvent.change(within(edit).getByLabelText("Plan folder"), { target: { value: "docs/plans" } });
    fireEvent.click(within(edit).getByRole("button", { name: "Plan" }));
    await dialogReady("Change acme/api?", "Apply");
    expect(writes()[0]).toEqual({ name: "repos.set", body: { slug: "acme/api", fields: { plan_first: true, plan_folder: "docs/plans", handoff_tokens: 400_000 }, step: "plan" } });
  });

  it("says nothing of a project under Plan first for a repository in none; a row shows the keys that are set", async () => {
    const [api, web] = REPOS.repos;
    const keyed: OpRepos = {
      ...REPOS,
      repos: [api!, { ...web!, entry: { ...web!.entry, new_thread_hint: false, plan_first: true, keep_plan: false, plan_folder: "docs/plans", handoff_tokens: 500_000 } }],
    };
    opsBox({ "repos.list": () => done(keyed) }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await screen.findByRole("list", { name: "Repositories" });
    expect(within(row("Repositories", "acme/api")).queryByText(/plan first|hand off/)).not.toBeInTheDocument();
    const shown = row("Repositories", "acme/web");
    for (const text of ["hint on new issues off", "plan first on", "keep the plan off", "hand off at 500,000 tokens"]) expect(within(shown).getByText(text)).toBeInTheDocument();
    expect(within(shown).getByText("docs/plans")).toBeInTheDocument();
    await clickIn("Repositories", "acme/web", "Edit");
    const edit = await screen.findByRole("dialog", { name: "Edit acme/web" });
    expect(within(edit).queryByText(/Its project's value wins/)).not.toBeInTheDocument();
    expect(within(edit).getByLabelText<HTMLSelectElement>("Plan first").value).toBe("true");
    expect(within(edit).getByLabelText<HTMLInputElement>("Hand off at (tokens)").value).toBe("500,000");
    fireEvent.change(within(edit).getByLabelText("Plan first"), { target: { value: "" } });
    fireEvent.change(within(edit).getByLabelText("Plan folder"), { target: { value: "" } });
    expect(within(edit).getByRole("button", { name: "Plan" })).toBeEnabled();
  });

  it("offers a fresh link before a repository's settings open, when the login is too old", async () => {
    const { writes } = opsBox({ "repos.list": () => done(REPOS) }, READS, STALE);
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Edit");
    const fresh = await screen.findByRole("dialog", { name: /This needs a fresh login link/ });
    expect(screen.queryByRole("dialog", { name: "Edit acme/api" })).not.toBeInTheDocument();
    fireEvent.click(within(fresh).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(writes()).toEqual([]);
  });

  it("adds a secret with its hosts, at once, and clears the value from the form", async () => {
    const secret = "sk_live_1";
    const put = { repo: "acme/api", put: [{ name: "STRIPE_LIVE", class: "secret", hosts: ["api.stripe.com"], replaced: false, masked: true }], skipped: [], warnings: [], proxy_restarted: true };
    const { writes } = opsBox({ "repos.list": () => done(REPOS), "secret.list": () => done(VALUES), "secret.put": () => done(put) }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Values (2)");
    const values = await screen.findByRole("list", { name: "acme/api's values" });
    expect(within(row("acme/api's values", "STRIPE_KEY")).getByText(/Sent to api\.stripe\.com/)).toBeInTheDocument();
    expect(within(values).getByText("plain")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add a secret" }));
    const dialog = await dialogReady("Add a secret to acme/api", "Add");
    expect(within(dialog).getByText(/This takes effect at once, outside the configuration's plan/)).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "STRIPE_LIVE" } });
    fireEvent.change(within(dialog).getByLabelText("Value"), { target: { value: secret } });
    fireEvent.change(within(dialog).getByLabelText("Hosts it is sent to"), { target: { value: "api.stripe.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add" }));
    expect(await screen.findByText("STRIPE_LIVE set. The secrets proxy now uses the new secret. Values take effect at once, without an apply.")).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "secret.put", body: { repo: "acme/api", values: [{ name: "STRIPE_LIVE", class: "secret", value: secret, hosts: ["api.stripe.com"] }] } },
    ]);
    expect(document.body.innerHTML).not.toContain(secret);
  });

  it("clears a value's field when the box refuses it, and says why", async () => {
    opsBox(
      {
        "repos.list": () => done(REPOS),
        "secret.list": () => done(VALUES),
        "secret.put": () => refused(400, "NODE_ENV: a plain value is one line. Nothing was changed"),
      },
      READS,
    );
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Values (2)");
    await clickIn("acme/api's values", "NODE_ENV", "Replace");
    const dialog = await dialogReady("Replace NODE_ENV", "Replace");
    fireEvent.change(within(dialog).getByLabelText("Value"), { target: { value: "production" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Replace" }));
    expect(await within(dialog).findByText("NODE_ENV: a plain value is one line. Nothing was changed.")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Value")).toHaveValue("");
  });

  it("removes a value from its row's menu, after asking", async () => {
    const { writes } = opsBox(
      { "repos.list": () => done(REPOS), "secret.list": () => done(VALUES), "secret.remove": () => done({ repo: "acme/api", removed: ["NODE_ENV"], proxy_restarted: false }) },
      READS,
    );
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Values (2)");
    await menuIn("acme/api's values", "NODE_ENV", "Remove");
    const dialog = await dialogReady("Remove NODE_ENV?", "Remove the value");
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove the value" }));
    expect(await screen.findByText("NODE_ENV removed.")).toBeInTheDocument();
    expect(writes().map((op) => [op.name, op.body])).toEqual([["secret.remove", { repo: "acme/api", name: "NODE_ENV" }]]);
  });

  it("imports a pasted .env: a preview of its names and suggestions, never a value, then the admin's choices", async () => {
    const text = "STRIPE_SECRET_KEY=sk_test_imported1\nSTRIPE_PUBLISHABLE_KEY=pk_test_imported2\nNODE_ENV=staging-imported3\nnot a line\nOPENCODE_PORT=4096\n";
    const put = {
      repo: "acme/api",
      put: [
        { name: "STRIPE_SECRET_KEY", class: "secret", hosts: ["api.stripe.com", "files.stripe.com"], replaced: false, masked: true },
        { name: "NODE_ENV", class: "plain", replaced: true, masked: true },
      ],
      skipped: [],
      warnings: [],
      proxy_restarted: true,
    };
    const { writes } = opsBox(
      { "repos.list": () => done(REPOS), "secret.list": () => done(VALUES), "secret.import": (body) => done(body["step"] === "plan" ? IMPORT_PLAN : put) },
      READS,
    );
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Values (2)");
    fireEvent.click(await screen.findByRole("button", { name: "Import a .env file" }));
    let dialog = await dialogReady("Import a .env file into acme/api", "Preview");
    fireEvent.change(within(dialog).getByLabelText("Or paste its text"), { target: { value: text } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Preview" }));
    dialog = await dialogReady("Import a .env file into acme/api", "Import");
    expect(within(dialog).getByLabelText("STRIPE_SECRET_KEY's class")).toHaveValue("secret");
    expect(within(dialog).getByLabelText("STRIPE_SECRET_KEY's hosts")).toHaveValue("api.stripe.com");
    expect(within(dialog).getByLabelText("STRIPE_PUBLISHABLE_KEY's class")).toHaveValue("plain");
    expect(within(dialog).queryByLabelText("STRIPE_PUBLISHABLE_KEY's hosts")).not.toBeInTheDocument();
    const node = row("The file's variables", "NODE_ENV");
    expect(within(node).getByLabelText("NODE_ENV's class")).toHaveValue("skip");
    expect(within(node).getByText("replaces its value")).toBeInTheDocument();
    expect(within(node).getByText(/abox does not know it: choose plain/)).toBeInTheDocument();
    const port = row("The file's variables", "OPENCODE_PORT");
    expect(within(port).queryByRole("combobox")).not.toBeInTheDocument();
    expect(within(port).getByText("Skipped: OPENCODE_PORT is reserved: abox and the agents' tools rely on it.")).toBeInTheDocument();
    expect(within(dialog).getByText("Line 5: not a NAME=value line.")).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("STRIPE_SECRET_KEY's hosts"), { target: { value: "api.stripe.com, files.stripe.com" } });
    fireEvent.change(within(dialog).getByLabelText("STRIPE_PUBLISHABLE_KEY's class"), { target: { value: "skip" } });
    fireEvent.change(within(node).getByLabelText("NODE_ENV's class"), { target: { value: "plain" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Import" }));
    expect(await screen.findByText("STRIPE_SECRET_KEY set; NODE_ENV replaced. The secrets proxy now uses the new secret. Values take effect at once, without an apply.")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "secret.import", body: { repo: "acme/api", step: "plan", text } },
      {
        name: "secret.import",
        body: {
          repo: "acme/api",
          step: "apply",
          text,
          digest: IMPORT_PLAN.digest,
          choices: [
            { name: "STRIPE_SECRET_KEY", class: "secret", hosts: ["api.stripe.com", "files.stripe.com"] },
            { name: "NODE_ENV", class: "plain" },
          ],
        },
      },
    ]);
    for (const value of ["sk_test_imported1", "pk_test_imported2", "staging-imported3"]) expect(document.body.innerHTML).not.toContain(value);
  });

  it("previews a picked file, and checks the choices and the text's size before sending them", async () => {
    const text = "STRIPE_SECRET_KEY=sk_test_picked1\n";
    const { writes } = opsBox({ "repos.list": () => done(REPOS), "secret.list": () => done(VALUES), "secret.import": () => done(IMPORT_PLAN) }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Values (2)");
    fireEvent.click(await screen.findByRole("button", { name: "Import a .env file" }));
    let dialog = await dialogReady("Import a .env file into acme/api", "Preview");
    fireEvent.change(within(dialog).getByLabelText("Or paste its text"), { target: { value: "A=1\n".repeat(70_000) } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Preview" }));
    expect(await within(dialog).findByText("The text is larger than 256 KiB: import it with abox secret import on your computer.")).toBeInTheDocument();
    expect(writes()).toEqual([]);
    fireEvent.change(within(dialog).getByLabelText("A .env file"), { target: { files: [new File([text], ".env", { type: "text/plain" })] } });
    dialog = await dialogReady("Import a .env file into acme/api", "Import");
    expect(writes()).toEqual([{ name: "secret.import", body: { repo: "acme/api", step: "plan", text } }]);
    fireEvent.change(within(dialog).getByLabelText("STRIPE_SECRET_KEY's hosts"), { target: { value: " " } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Import" }));
    expect(await within(dialog).findByText("STRIPE_SECRET_KEY needs at least one host to send its value to.")).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("STRIPE_SECRET_KEY's class"), { target: { value: "skip" } });
    fireEvent.change(within(dialog).getByLabelText("STRIPE_PUBLISHABLE_KEY's class"), { target: { value: "skip" } });
    expect(within(dialog).getByRole("button", { name: "Import" })).toBeDisabled();
    expect(writes()).toHaveLength(1);
  });

  it("tries a picked file again after its preview failed, until a text is pasted (the 0.8 close's second pass, P10)", async () => {
    const picked = "STRIPE_SECRET_KEY=sk_test_retried1\n";
    const typed = "STRIPE_SECRET_KEY=sk_test_retried2\n";
    let plans = 0;
    const { writes } = opsBox(
      {
        "repos.list": () => done(REPOS),
        "secret.list": () => done(VALUES),
        "secret.import": () => (++plans < 3 ? refused(502, "the admin helper cannot be reached", "failed") : done(IMPORT_PLAN)),
      },
      READS,
    );
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Values (2)");
    fireEvent.click(await screen.findByRole("button", { name: "Import a .env file" }));
    let dialog = await dialogReady("Import a .env file into acme/api", "Preview");
    fireEvent.change(within(dialog).getByLabelText("A .env file"), { target: { files: [new File([picked], ".env", { type: "text/plain" })] } });
    dialog = await dialogReady("Import a .env file into acme/api", "Try again");
    fireEvent.click(within(dialog).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(writes()).toHaveLength(2));
    dialog = await dialogReady("Import a .env file into acme/api", "Try again");
    fireEvent.change(within(dialog).getByLabelText("Or paste its text"), { target: { value: typed } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Try again" }));
    await dialogReady("Import a .env file into acme/api", "Import");
    const plan = (text: string) => ({ name: "secret.import", body: { repo: "acme/api", step: "plan", text } });
    expect(writes()).toEqual([plan(picked), plan(picked), plan(typed)]);
  });

  it("says the box's refusal, and forgets the text once the dialog closes", async () => {
    opsBox(
      {
        "repos.list": () => done(REPOS),
        "secret.list": () => done(VALUES),
        "secret.import": (body) =>
          body["step"] === "plan" ? done(IMPORT_PLAN) : refused(400, "STRIPE_SECRET_KEY: *.co.uk is a public suffix. Nothing was changed"),
      },
      READS,
    );
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Values (2)");
    fireEvent.click(await screen.findByRole("button", { name: "Import a .env file" }));
    let dialog = await dialogReady("Import a .env file into acme/api", "Preview");
    fireEvent.change(within(dialog).getByLabelText("Or paste its text"), { target: { value: "STRIPE_SECRET_KEY=sk_test_refused1\n" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Preview" }));
    dialog = await dialogReady("Import a .env file into acme/api", "Import");
    fireEvent.click(within(dialog).getByRole("button", { name: "Import" }));
    expect(await within(dialog).findByText("STRIPE_SECRET_KEY: *.co.uk is a public suffix. Nothing was changed.")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Import a .env file" }));
    dialog = await dialogReady("Import a .env file into acme/api", "Preview");
    expect(within(dialog).getByLabelText("Or paste its text")).toHaveValue("");
  });

  it("offers a fresh link before an import is pasted, when the login is too old", async () => {
    const { writes } = opsBox({ "repos.list": () => done(REPOS), "secret.list": () => done(VALUES) }, READS, STALE);
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/api", "Values (2)");
    fireEvent.click(await screen.findByRole("button", { name: "Import a .env file" }));
    expect(await screen.findByRole("dialog", { name: /This needs a fresh login link/ })).toBeInTheDocument();
    expect(screen.queryByLabelText("Or paste its text")).not.toBeInTheDocument();
    expect(writes()).toEqual([]);
  });

  it("walks the wizard: a repository the box reaches, its proposed commands, its values, then the plan", async () => {
    const { writes, count } = opsBox(
      {
        "repos.list": () => done(REPOS),
        "repos.candidates": () => done(CANDIDATES),
        "repos.inspect": () => done({ ...INSPECTED, proposal: { ...INSPECTED.proposal, pins: true }, preparer: "rt" }),
        "secret.list": () => done({ values: [] }),
        "repos.add": planOp(),
      },
      READS,
    );
    renderView(<ConfigReposPage />, "/config/repos");
    fireEvent.click(await screen.findByRole("button", { name: "Add a repository" }));
    const list = await screen.findByRole("list", { name: "Repositories the box reaches" });
    expect(within(row("Repositories the box reaches", "acme/api")).getByText("configured")).toBeInTheDocument();
    expect(within(row("Repositories the box reaches", "acme/docs")).getByText("public")).toBeInTheDocument();
    fireEvent.change(screen.getByRole("searchbox", { name: "Search the repositories" }), { target: { value: "MOB" } });
    await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(1));
    fireEvent.click(within(list).getByRole("button", { name: /acme\/mobile/ }));
    expect(screen.getByLabelText("Repository (OWNER/REPO)")).toHaveValue("acme/mobile");
    fireEvent.click(screen.getByRole("button", { name: /Next/ }));

    expect(await screen.findByLabelText("Base branch")).toHaveValue("develop");
    expect(screen.getByLabelText("Setup commands (one per line)")).toHaveValue("pnpm install --frozen-lockfile");
    expect(screen.getByText("Its commands need pnpm, which this box may not have.")).toBeInTheDocument();
    // the extension that prepares repositories, named by the box (repo.prepare), not a literal
    expect(screen.getByText("It pins its runtimes: the rt extension installs them (Extensions).")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Test commands (one per line)"), { target: { value: "pnpm test\npnpm lint" } });
    fireEvent.click(screen.getByRole("button", { name: /Next/ }));

    expect(await screen.findByText(/Values are optional, and put now/)).toBeInTheDocument();
    expect(await screen.findByText("No value yet.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Next/ }));
    fireEvent.click(screen.getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Add acme/mobile?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`acme/mobile is added. ${NOTICE}`)).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Repositories the box reaches" })).not.toBeInTheDocument();
    const args = { slug: "acme/mobile", base: "develop", setup: ["pnpm install --frozen-lockfile"], test: ["pnpm test", "pnpm lint"] };
    expect(writes()).toEqual([
      { name: "repos.add", body: { ...args, step: "plan" } },
      { name: "repos.add", body: { ...args, step: "apply", digest: DIGEST } },
    ]);
    expect(count("repos.candidates")).toBe(1);
    expect(count("repos.inspect")).toBe(1);
  });

  it("offers a fresh link when removing a repository needs a newer login", async () => {
    opsBox({ "repos.list": () => done(REPOS), "repos.remove": FRESH_LOGIN }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await menuIn("Repositories", "acme/web", "Remove");
    expect(await screen.findByRole("dialog", { name: "This needs a fresh login link" })).toBeInTheDocument();
  });
});
