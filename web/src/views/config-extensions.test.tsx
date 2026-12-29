import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpExtensions, OpExtStagePlan, OpExtUpdatePlan, OpPlanned } from "@api/types";
import EXT_LIST_JSON from "@golden/ops/ext-list.json";
import READD_JSON from "@golden/ops/ext-readd-plan.json";
import STAGE_JSON from "@golden/ops/ext-stage-plan.json";
import UPDATE_JSON from "@golden/ops/ext-update-plan.json";

import { renderView } from "@/test-render";
import { json, META } from "@/test-server";
import { applied, DIGEST, EXT_STATUS, EXTENSIONS, NOTICE, planned, READS } from "@/test-config";
import { clickIn, dialogReady, done, menuIn, opsBox, refused, row, STALE, toneOf } from "@/test-ops";

import { ConfigExtensionsPage } from "./config-extensions";

const EXT_LIST = EXT_LIST_JSON as OpExtensions;
const UPDATE_PLAN = UPDATE_JSON as OpExtUpdatePlan;

const READD_PLAN = READD_JSON as OpPlanned;
const STAGE_PLAN = STAGE_JSON as OpExtStagePlan;

const HELLO_URL = "https://github.com/acme/hello@v2.0.0";

/** A row's buttons by their names: the text, or the label of an icon-only one. */
const buttons = (item: HTMLElement) => within(item).getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent);

describe("Configuration: extensions", () => {
  it("offers the whole catalog on a box with no extension installed: each one available, with Add", async () => {
    const entry = (id: string, name: string): OpExtensions["extensions"][number] => ({ id, name, description: `${name}.`, version: "1.0.0", configured: false, origin: "abox", options: {} });
    const bare: OpExtensions = {
      file: "/home/charlie/.abox/config.json",
      extensions: [entry("claude-code", "Claude"), entry("docker", "Docker"), entry("github", "GitHub"), entry("hindsight", "Memory"), entry("mise", "mise"), entry("opencode", "OpenCode")],
    };
    opsBox({ "ext.list": () => done(bare), "ext.status": () => done({ extensions: [], ok: true }) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await screen.findByRole("list", { name: "Extensions" });
    for (const name of ["Claude", "Docker", "GitHub", "Memory", "mise", "OpenCode"]) {
      const found = row("Extensions", name);
      expect(within(found).getByText("available")).toBeInTheDocument();
      expect(within(found).queryByText("installed")).not.toBeInTheDocument();
      expect(within(found).getByRole("button", { name: "Add" })).toBeInTheDocument();
    }
  });

  it("lists the catalog with each one's state and health, and links one with a page to it", async () => {
    const meta = { ...META, pages: [{ id: "docker", title: "Docker", ops: [] }] };
    opsBox({ "ext.list": () => done(EXTENSIONS), "ext.status": () => done(EXT_STATUS) }, READS, { "/api/meta": () => json(200, meta) });
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await screen.findByRole("list", { name: "Extensions" });
    const docker = row("Extensions", "Docker");
    expect(within(docker).getByText("installed")).toBeInTheDocument();
    expect(docker).toHaveTextContent("Docker for the agents' runs. Version 1.0.0.");
    expect(await within(docker).findByText("healthy")).toBeInTheDocument();
    expect(await within(docker).findByRole("link", { name: "Docker" })).toHaveAttribute("href", "/settings/x/docker");
    fireEvent.click(within(docker).getByRole("button", { name: "More for Docker" }));
    expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual(["Remove"]);
    const memory = row("Extensions", "Memory");
    expect(within(memory).getByText("available")).toBeInTheDocument();
    expect(within(memory).queryByRole("link")).not.toBeInTheDocument();
    expect(within(memory).getByRole("button", { name: "Add" })).toBeInTheDocument();
  });

  it("says a harness at rest is idle (starts on use), its health not asked", async () => {
    const idle = { ...EXT_STATUS.extensions[0]!, units: [{ name: "docker.service", state: "inactive", idle: true }], health: { check: "docker info", ok: true, idle: true } };
    opsBox({ "ext.list": () => done(EXTENSIONS), "ext.status": () => done({ extensions: [idle], ok: true }) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await screen.findByRole("list", { name: "Extensions" });
    const docker = row("Extensions", "Docker");
    expect(await within(docker).findByText("not asked while idle")).toBeInTheDocument();
    expect(docker).toHaveTextContent("docker.service idle (starts on use)");
    expect(within(docker).queryByText("healthy")).not.toBeInTheDocument();
  });

  it("adds one with its options, typed by its manifest, through the plan, and draws the plan's warnings", async () => {
    const warning = "model deepseek/no-such was not found for provider deepseek. It is set anyway";
    const { writes } = opsBox(
      {
        "ext.list": () => done(EXTENSIONS),
        "ext.status": () => done(EXT_STATUS),
        "ext.add": (body) => (body["step"] === "plan" ? done({ ...planned(), warnings: [warning] }) : done(applied())),
      },
      READS,
    );
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await clickIn("Extensions", "Memory", "Add");
    await screen.findByLabelText("llm.provider"); // once the login is known to be fresh
    const options = screen.getByRole("dialog", { name: "Add Memory" });
    fireEvent.change(within(options).getByLabelText("llm.provider"), { target: { value: "deepseek" } });
    fireEvent.change(within(options).getByLabelText("llm.model"), { target: { value: "deepseek-flash" } });
    fireEvent.change(within(options).getByLabelText("llm.reasoning"), { target: { value: "low" } });
    fireEvent.change(within(options).getByLabelText("ports.ui"), { target: { value: "eighty" } });
    expect(within(options).getByText("ports.ui must be a number.")).toBeInTheDocument();
    expect(within(options).getByRole("button", { name: "Plan" })).toBeDisabled();
    fireEvent.change(within(options).getByLabelText("ports.ui"), { target: { value: "" } });
    fireEvent.click(within(options).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Add Memory?", "Apply");
    expect(within(dialog).getByText(warning)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`Memory is added. ${NOTICE}`)).toBeInTheDocument();
    const args = { id: "hindsight", options: { llm: { provider: "deepseek", model: "deepseek-flash", reasoning: "low" } } };
    expect(writes()).toEqual([
      { name: "ext.add", body: { ...args, step: "plan" } },
      { name: "ext.add", body: { ...args, step: "apply", digest: DIGEST } },
    ]);
  });

  it("marks an outside extension and says where it came from; a broken one shows its problem and only Remove", async () => {
    opsBox({ "ext.list": () => done(EXT_LIST), "ext.status": () => done(EXT_STATUS) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await screen.findByRole("list", { name: "Extensions" });
    const docker = row("Extensions", "Docker");
    expect(docker).not.toHaveTextContent("An outside extension");
    expect(within(docker).queryByRole("button", { name: "Update" })).not.toBeInTheDocument();

    const pgvector = row("Extensions", "pgvector");
    expect(pgvector).toHaveTextContent("An outside extension. From git github.com/acme/abox-pgvector @ v1.2.0, 3f9c2e1. Tree aaaaaaaaaaaa, added 2026-11-18 from the web.");
    expect(buttons(pgvector)).toEqual(["Operations", "Update", "More for pgvector"]);

    const notes = row("Extensions", "Notes");
    expect(notes).toHaveTextContent("From a zip: notes-main.zip. Tree bbbbbbbbbbbb, added 2026-11-17 from the CLI.");
    expect(buttons(notes)).toEqual(["Add", "More for Notes"]);
    fireEvent.click(within(notes).getByRole("button", { name: "More for Notes" }));
    expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual(["Remove", "Purge"]);

    const scratch = row("Extensions", "Scratch");
    expect(toneOf(within(scratch).getByText("broken"))).toBe("error");
    expect(scratch).toHaveTextContent(
      "its tree changed since it was approved (its digest is not source.json's) Repair it from your computer with abox ext update scratch --from SOURCE. Remove deletes its tree.",
    );
    expect(scratch).toHaveTextContent("From a folder: scratch. Tree");
    expect(buttons(scratch)).toEqual(["Remove"]);
  });

  it("updates one from its git repository: the ref, the diff and the plan, then the plan's digest", async () => {
    const { writes } = opsBox(
      { "ext.list": () => done(EXT_LIST), "ext.status": () => done(EXT_STATUS), "ext.update": (body) => (body["step"] === "plan" ? done(UPDATE_PLAN) : done(applied())) },
      READS,
    );
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await clickIn("Extensions", "pgvector", "Update");
    const ref = await screen.findByLabelText("Ref (a branch, a tag or a commit)");
    expect(ref).toHaveValue("v1.2.0");
    let dialog = screen.getByRole("dialog", { name: "Update pgvector" });
    expect(within(dialog).getByRole("button", { name: "Apply" })).toBeDisabled();
    fireEvent.change(ref, { target: { value: "v1.3.0" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan" }));

    dialog = await dialogReady("Update pgvector", "Apply");
    expect(within(dialog).getByLabelText("The extension")).toHaveTextContent("pgvector 1.2.0 → 1.3.0: pgvector");
    expect(within(dialog).getByLabelText("The extension")).toHaveTextContent("git github.com/acme/abox-pgvector @ v1.3.0, 9d8c7b6");
    expect(within(dialog).getByLabelText("The extension")).toHaveTextContent("eeeeeeeeeeee (6 files, 4.1 KB), was aaaaaaaaaaaa");
    expect(within(dialog).getByLabelText("The extension").querySelector("img")).toHaveAttribute("src", UPDATE_PLAN.consent?.icon?.data);
    expect(within(dialog).getByLabelText("extension.json's changes")).toHaveTextContent(/\+ "version": "1\.3\.0"/);
    expect(within(dialog).getByText("hooks/up (hook, changed)")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("hooks/up's changes")).toHaveTextContent("+psql vectors -c 'CREATE EXTENSION IF NOT EXISTS vector'");
    expect(within(dialog).getByText("systemd/abox-pgvector-backup.timer (unit, removed)")).toBeInTheDocument();
    expect(within(within(dialog).getByRole("list", { name: "The other files" })).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "~ README.md (812 B → 1.3 KB)",
      "+ docs/usage.md (2.0 KB)",
    ]);
    expect(within(dialog).getByText("The services' network: with the network → no network.")).toBeInTheDocument();
    // a contract the update adds is a change, as a capability is
    expect(within(within(dialog).getByRole("list", { name: "The contracts' changes" })).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "+ provides memory@1",
    ]);
    expect(within(dialog).getByLabelText("The extensions' changes")).toHaveTextContent("- unit abox-pgvector-backup.timer");
    expect(within(dialog).getByText(/This is root code from outside abox/)).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`pgvector is updated to 1.3.0. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "ext.update", body: { id: "pgvector", ref: "v1.3.0", step: "plan" } },
      { name: "ext.update", body: { id: "pgvector", ref: "v1.3.0", step: "apply", digest: UPDATE_PLAN.digest } },
    ]);
  });

  it("fetches the recorded ref again without naming it, and says what the box answered: pinned, unchanged, refused", async () => {
    const answers: OpExtUpdatePlan[] = [
      { digest: "", pinned: "v1.2.0" },
      { digest: "", consent: { ok: true, unchanged: true, source: { kind: "git", location: "https://github.com/acme/abox-pgvector", ref: "v1.2.0" }, digest: `sha256:${"a".repeat(64)}` } },
      { digest: "", consent: { ok: false, problems: ["extension.json: hooks.up is empty"] } },
    ];
    let asked = 0;
    const { writes } = opsBox({ "ext.list": () => done(EXT_LIST), "ext.status": () => done(EXT_STATUS), "ext.update": () => done(answers[asked++]) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await clickIn("Extensions", "pgvector", "Update");
    await screen.findByLabelText("Ref (a branch, a tag or a commit)");
    const dialog = () => screen.getByRole("dialog", { name: "Update pgvector" });
    fireEvent.click(within(dialog()).getByRole("button", { name: "Plan" }));
    expect(await within(dialog()).findByText(/is a commit. A commit cannot move, so there is nothing to update/)).toBeInTheDocument();
    expect(within(dialog()).getByRole("button", { name: "Apply" })).toBeDisabled();
    fireEvent.click(within(dialog()).getByRole("button", { name: "Plan again" }));
    expect(await within(dialog()).findByText(/Nothing to update\. The box already has the current tree from git github\.com\/acme\/abox-pgvector @ v1\.2\.0/)).toBeInTheDocument();
    fireEvent.click(within(dialog()).getByRole("button", { name: "Plan again" }));
    expect(await within(dialog()).findByText("The box refused this source")).toBeInTheDocument();
    expect(within(dialog()).getByText("extension.json: hooks.up is empty")).toBeInTheDocument();
    expect(within(dialog()).getByRole("button", { name: "Apply" })).toBeDisabled();
    expect(writes().map((op) => op.body)).toEqual([
      { id: "pgvector", step: "plan" },
      { id: "pgvector", step: "plan" },
      { id: "pgvector", step: "plan" },
    ]);
  });

  it("adds one from a git URL: the box clones and stages it, shows its consent and plan, then installs it with the plan's digest", async () => {
    const { writes } = opsBox(
      { "ext.list": () => done(EXT_LIST), "ext.status": () => done(EXT_STATUS), "ext.stage": (body) => (body["step"] === "plan" ? done(STAGE_PLAN) : done(applied())) },
      READS,
    );
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    fireEvent.click(await screen.findByRole("button", { name: "Add from a git URL" }));
    const url = await screen.findByLabelText("Git URL (https:// followed by HOST/OWNER/REPO, and optionally @REF)");
    let dialog = screen.getByRole("dialog", { name: "Add from a git URL" });
    expect(within(dialog).getByRole("button", { name: "Plan" })).toBeDisabled();
    expect(within(dialog).getByRole("button", { name: "Install" })).toBeDisabled();
    fireEvent.change(url, { target: { value: ` ${HELLO_URL} ` } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan" }));

    dialog = await dialogReady("Add from a git URL", "Install");
    const head = within(dialog).getByLabelText("The extension");
    expect(head).toHaveTextContent("outside-hello 2.0.0: Outside hello");
    expect(head).toHaveTextContent(`git ${STAGE_PLAN.consent?.source?.location?.replace("https://", "")} @ v2.0.0, 5a1e2d3`);
    expect(head).toHaveTextContent("777777777777 (5 files, 2.2 KB)");
    expect(within(within(dialog).getByRole("list", { name: "As root" })).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "units: abox-outside-hello.service (as a dynamic user); sandboxed, no network: no credentials, no abox state, writes nothing of the box but its own runtime folders",
      "hooks: up; sandboxed, no network",
    ]);
    expect(within(dialog).getByLabelText("hooks/up")).toHaveTextContent('echo "<i>hello</i>: up"');
    expect(dialog.querySelector("i")).toBeNull();
    expect(within(within(dialog).getByRole("list", { name: "The other files" })).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "README.md (1.3 KB)",
      "skills/hello/SKILL.md (512 B)",
    ]);
    expect(within(dialog).getByText("What sudo abox config sync would do with the extension")).toBeInTheDocument();
    expect(within(dialog).getByText(/This is root code from outside abox/)).toBeInTheDocument();
    fireEvent.change(url, { target: { value: `${HELLO_URL}x` } });
    expect(within(dialog).getByRole("button", { name: "Install" })).toBeDisabled();
    fireEvent.change(url, { target: { value: HELLO_URL } });

    fireEvent.click(within(dialog).getByRole("button", { name: "Install" }));
    expect(await screen.findByText(`Outside hello is added. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "ext.stage", body: { url: HELLO_URL, step: "plan" } },
      { name: "ext.stage", body: { id: "outside-hello", step: "apply", digest: STAGE_PLAN.digest } },
    ]);
  });

  it("adds one from a repository's folder: the folder goes with the plan, and the consent names it", async () => {
    const stage: OpExtStagePlan = { ...STAGE_PLAN, consent: { ...(STAGE_PLAN.consent ?? { ok: true }), source: { kind: "git", location: HELLO_URL, ref: "main", path: "hello-world" } } };
    const { writes } = opsBox({ "ext.list": () => done(EXT_LIST), "ext.status": () => done(EXT_STATUS), "ext.stage": (body) => (body["step"] === "plan" ? done(stage) : done(applied())) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    fireEvent.click(await screen.findByRole("button", { name: "Add from a git URL" }));
    fireEvent.change(await screen.findByLabelText("Git URL (https:// followed by HOST/OWNER/REPO, and optionally @REF)"), { target: { value: HELLO_URL } });
    const folder = screen.getByLabelText("Folder (the folder that holds the extension; if empty, the repository's root)");
    fireEvent.change(folder, { target: { value: " hello-world " } });
    let dialog = screen.getByRole("dialog", { name: "Add from a git URL" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan" }));
    dialog = await dialogReady("Add from a git URL", "Install");
    expect(within(dialog).getByLabelText("The extension")).toHaveTextContent("@ main, folder hello-world");
    fireEvent.change(folder, { target: { value: "other" } });
    expect(within(dialog).getByRole("button", { name: "Install" })).toBeDisabled();
    expect(writes()).toEqual([{ name: "ext.stage", body: { url: HELLO_URL, path: "hello-world", step: "plan" } }]);
  });

  it("shows each one's risk level, and installs a root-equivalent tree only once its id is entered (the gate)", async () => {
    const list: OpExtensions = { ...EXT_LIST, extensions: EXT_LIST.extensions.map((x) => (x.id === "docker" ? { ...x, risk: { level: "root-equivalent", reasons: [] } } : x)) };
    const reasons = [
      { level: "root-equivalent" as const, text: "Docker engine access: its hooks and services drive the root Docker daemon" },
      { level: "elevated" as const, text: "the network for its service hello" },
    ];
    const stage: OpExtStagePlan = { ...STAGE_PLAN, consent: { ...(STAGE_PLAN.consent ?? { ok: true }), risk: { level: "root-equivalent", reasons } } };
    const { writes } = opsBox({ "ext.list": () => done(list), "ext.status": () => done(EXT_STATUS), "ext.stage": (body) => (body["step"] === "plan" ? done(stage) : done(applied())) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await screen.findByRole("list", { name: "Extensions" });
    expect(toneOf(within(row("Extensions", "Docker")).getByText("risk: root-equivalent"))).toBe("error");
    fireEvent.click(screen.getByRole("button", { name: "Add from a git URL" }));
    fireEvent.change(await screen.findByLabelText("Git URL (https:// followed by HOST/OWNER/REPO, and optionally @REF)"), { target: { value: HELLO_URL } });
    const dialog = screen.getByRole("dialog", { name: "Add from a git URL" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan" }));
    const typed = await within(dialog).findByLabelText("Type the extension's id (outside-hello) to add it");
    const head = within(dialog).getByLabelText("The extension");
    expect(toneOf(within(head).getByText("root-equivalent"))).toBe("error");
    expect(within(within(head).getByRole("list", { name: "Why" })).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "Docker engine access: its hooks and services drive the root Docker daemon",
      "the network for its service hello (elevated)",
    ]);
    const install = within(dialog).getByRole("button", { name: "Install" });
    expect(install).toBeDisabled();
    fireEvent.change(typed, { target: { value: "outside-hell" } });
    expect(install).toBeDisabled();
    fireEvent.change(typed, { target: { value: "outside-hello" } });
    expect(install).toBeEnabled();
    fireEvent.click(install);
    expect(await screen.findByText(`Outside hello is added. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()[1]).toEqual({
      name: "ext.stage",
      body: { id: "outside-hello", allow_root_equivalent: true, step: "apply", digest: STAGE_PLAN.digest },
    });
  });

  it("says the box's refusal of a URL or of its tree in the box's words, with nothing to install", async () => {
    const answers = [
      refused(400, "the URL: only https URLs of public repositories (0.9 D2)", "bad_request"),
      done({ digest: "", consent: { ok: false, problems: ["outside-hello is already in the outside catalog: abox ext update outside-hello --from SOURCE replaces its tree"] } }),
    ];
    let asked = 0;
    const { writes } = opsBox({ "ext.list": () => done(EXT_LIST), "ext.status": () => done(EXT_STATUS), "ext.stage": () => answers[asked++] ?? done({ digest: "" }) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    fireEvent.click(await screen.findByRole("button", { name: "Add from a git URL" }));
    const url = await screen.findByLabelText("Git URL (https:// followed by HOST/OWNER/REPO, and optionally @REF)");
    const dialog = () => screen.getByRole("dialog", { name: "Add from a git URL" });
    fireEvent.change(url, { target: { value: "git@github.com:acme/hello" } });
    fireEvent.click(within(dialog()).getByRole("button", { name: "Plan" }));
    expect(await within(dialog()).findByText(/The URL: only https URLs of public repositories/)).toBeInTheDocument();
    expect(within(dialog()).getByRole("button", { name: "Install" })).toBeDisabled();

    fireEvent.change(url, { target: { value: "https://github.com/acme/hello" } });
    fireEvent.change(screen.getByLabelText(/^Ref \(a branch, a tag or a commit; if empty/), { target: { value: "main" } });
    fireEvent.click(within(dialog()).getByRole("button", { name: "Plan" }));
    expect(await within(dialog()).findByText("The box refused this source")).toBeInTheDocument();
    expect(within(dialog()).getByText(/is already in the outside catalog: abox ext update outside-hello --from SOURCE replaces its tree/)).toBeInTheDocument();
    expect(within(dialog()).getByRole("button", { name: "Install" })).toBeDisabled();
    expect(writes().map((op) => op.body)).toEqual([
      { url: "git@github.com:acme/hello", step: "plan" },
      { url: "https://github.com/acme/hello", ref: "main", step: "plan" },
    ]);
  });

  it("offers Update beside Remove for a broken one from git: the update repairs it from its repository", async () => {
    const list: OpExtensions = {
      ...EXT_LIST,
      extensions: EXT_LIST.extensions.map((x) =>
        x.id === "scratch" && x.source !== undefined ? { ...x, source: { ...x.source, kind: "git", location: "https://github.com/acme/scratch", ref: "main", via: "web" } } : x,
      ),
    };
    const { writes } = opsBox(
      { "ext.list": () => done(list), "ext.status": () => done(EXT_STATUS), "ext.update": (body) => (body["step"] === "plan" ? done(UPDATE_PLAN) : done(applied())) },
      READS,
    );
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await screen.findByRole("list", { name: "Extensions" });
    const scratch = row("Extensions", "Scratch");
    expect(scratch).toHaveTextContent("Update fetches its repository again and repairs it. Remove deletes its tree.");
    expect(within(scratch).getAllByRole("button").map((b) => b.textContent)).toEqual(["Update", "Remove"]);
    await clickIn("Extensions", "Scratch", "Update");
    expect(await screen.findByLabelText("Ref (a branch, a tag or a commit)")).toHaveValue("main");
    fireEvent.click(within(screen.getByRole("dialog", { name: "Update Scratch" })).getByRole("button", { name: "Plan" }));
    await dialogReady("Update Scratch", "Apply");
    expect(writes().map((op) => op.body)).toEqual([{ id: "scratch", step: "plan" }]);
  });

  it("shows the command for one from a zip or a folder instead: the page never takes a source", async () => {
    const list: OpExtensions = { ...EXT_LIST, extensions: EXT_LIST.extensions.map((x) => (x.id === "notes" ? { ...x, configured: true, installed: "0.3.0", status: "installed" } : x)) };
    const { writes } = opsBox({ "ext.list": () => done(list), "ext.status": () => done(EXT_STATUS) }, READS);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await clickIn("Extensions", "Notes", "Update");
    const dialog = screen.getByRole("dialog", { name: "Update Notes" });
    expect(dialog).toHaveTextContent("Notes came from a zip: notes-main.zip on your computer, so the box cannot fetch it again.");
    expect(within(dialog).getByText("abox ext update notes --from PATH")).toBeInTheDocument();
    expect(within(dialog).queryByRole("textbox")).not.toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(writes()).toEqual([]);
  });

  it("asks for a fresh login before Add, Update and Add from a git URL, before anything is asked of the box", async () => {
    const list: OpExtensions = { ...EXT_LIST, extensions: [...EXT_LIST.extensions, ...EXTENSIONS.extensions.filter((x) => x.id !== "docker")] };
    const { writes } = opsBox({ "ext.list": () => done(list), "ext.status": () => done(EXT_STATUS) }, READS, STALE);
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    for (const [name, button] of [
      ["pgvector", "Update"],
      ["Memory", "Add"],
      ["mise", "Add"],
      ["Notes", "Add"],
    ] as const) {
      await clickIn("Extensions", name, button);
      const fresh = await screen.findByRole("dialog", { name: /This needs a fresh login link/ });
      fireEvent.click(within(fresh).getByRole("button", { name: "Close" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    }
    fireEvent.click(screen.getByRole("button", { name: "Add from a git URL" }));
    const fresh = await screen.findByRole("dialog", { name: /This needs a fresh login link/ });
    expect(within(fresh).queryByRole("textbox")).not.toBeInTheDocument();
    fireEvent.click(within(fresh).getByRole("button", { name: "Close" }));
    expect(writes()).toEqual([]);
  });

  it("adds a kept outside tree again after its consent, shown read-only, every string as text", async () => {
    const { writes } = opsBox(
      { "ext.list": () => done(EXT_LIST), "ext.status": () => done(EXT_STATUS), "ext.add": (body) => (body["step"] === "plan" ? done(READD_PLAN) : done(applied())) },
      READS,
    );
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await clickIn("Extensions", "Notes", "Add");
    const dialog = await dialogReady("Add Notes again?", "Apply");
    expect(dialog).toHaveTextContent("Its tree is the one approved when it was added (2026-11-17): read what it does again before you add it.");
    expect(within(dialog).getByLabelText("The extension")).toHaveTextContent("a zip: notes-main.zip");
    expect(within(within(dialog).getByRole("list", { name: "As root" })).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "units: abox-notes.service (as a dynamic user); sandboxed, with the network: no credentials, no abox state, writes /var/lib/notes",
      "hooks: up, down; sandboxed, no network",
      "data: /var/lib/notes (kept on remove; purge deletes it)",
    ]);
    expect(within(within(dialog).getByRole("list", { name: "Agents" })).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "variables NOTES_URL=http://127.0.0.1:8700",
      "skills: notes",
    ]);
    expect(within(dialog).getByText(/^this box resolves names through 127\.0\.0\.1, on its loopback, which the sandbox closes/)).toBeInTheDocument();
    expect(within(dialog).getByLabelText("hooks/up")).toHaveTextContent('echo "<b>notes</b>: up"');
    expect(within(within(dialog).getByRole("list", { name: "The other files" })).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "lib/notes.min.js (47.3 KB, hard to review: a line of 48,211 characters)",
      "skills/notes/<b>SKILL</b>.md (1.3 KB)",
    ]);
    expect(dialog.querySelector("b")).toBeNull();
    expect(within(dialog).getByText(/This is root code from outside abox/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`Notes is added. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "ext.add", body: { id: "notes", options: {}, step: "plan" } },
      { name: "ext.add", body: { id: "notes", options: {}, step: "apply", digest: READD_PLAN.digest } },
    ]);
  });

  it("removes a broken one, saying the tree its apply deletes", async () => {
    const tree = "/var/lib/abox/extensions/scratch";
    const { writes } = opsBox(
      {
        "ext.list": () => done(EXT_LIST),
        "ext.status": () => done(EXT_STATUS),
        "ext.remove": (body) => (body["step"] === "plan" ? done({ ...planned(), deletes: [tree] }) : done(applied({ deleted: [tree] }))),
      },
      READS,
    );
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await clickIn("Extensions", "Scratch", "Remove");
    const dialog = await dialogReady("Remove Scratch?", "Remove");
    expect(dialog).toHaveTextContent("Nothing else of Scratch is on the box. This deletes the source tree that the outside catalog keeps.");
    expect(dialog).toHaveTextContent(`After the apply, the box deletes the extension's source tree: ${tree}`);
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText(`Scratch is removed and its source tree is deleted. Its data is kept until you purge it. ${NOTICE}`)).toBeInTheDocument();
    expect(writes().map((op) => op.body)).toEqual([
      { id: "scratch", step: "plan" },
      { id: "scratch", step: "apply", digest: DIGEST },
    ]);
  });

  it("purges one's data only once its id is typed, after saying what it deletes", async () => {
    const targets = ["/var/lib/abox/ext/mise"];
    const { writes } = opsBox(
      {
        "ext.list": () => done(EXTENSIONS),
        "ext.status": () => done(EXT_STATUS),
        "ext.purge": (body) => done(body["confirm"] === undefined ? { id: "mise", action: "purge", applied: false, targets } : { id: "mise", action: "purge", applied: true, deleted: targets }),
      },
      READS,
    );
    renderView(<ConfigExtensionsPage />, "/config/extensions");
    await menuIn("Extensions", "mise", "Purge");
    const dialog = await screen.findByRole("dialog", { name: "Purge mise's data?" });
    expect(await within(dialog).findByText("/var/lib/abox/ext/mise")).toBeInTheDocument();
    const purge = within(dialog).getByRole("button", { name: "Purge" });
    expect(purge).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText("Type mise to confirm"), { target: { value: "mis" } });
    expect(purge).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText("Type mise to confirm"), { target: { value: "mise" } });
    fireEvent.click(purge);
    expect(await screen.findByText("Deleted /var/lib/abox/ext/mise.")).toBeInTheDocument();
    expect(writes().map((op) => op.body)).toEqual([{ id: "mise" }, { id: "mise", confirm: "mise" }]);
  });
});
