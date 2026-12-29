import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpProjects, OpRepos } from "@api/types";

import { renderView } from "@/test-render";
import { applied, CANDIDATES, DIGEST, NOTICE, planned, planOp, PROJECTS, READS, REPOS } from "@/test-config";
import { clickIn, dialogReady, done, menuIn, opsBox, refused, row } from "@/test-ops";

import { ConfigProjectsPage } from "./config-projects";
import { ConfigReposPage } from "./config-repos";

/** acme/api in shop (its own limit of 4 unused), acme/web in tools. */
const MEMBERS: OpRepos = {
  ...REPOS,
  repos: [
    { ...REPOS.repos[0]!, entry: { ...REPOS.repos[0]!.entry, max_parallel_runs: 4, timeout_min: 20 } },
    { ...REPOS.repos[1]!, project: "tools" },
  ],
};
const TWO: OpProjects = { ...PROJECTS, projects: [...PROJECTS.projects, { name: "tools", repos: ["acme/web"], deployed: true }] };

describe("Configuration: projects", () => {
  it("lists each project's members, its numbers as written or the timeout its repositories give, and whether it is applied", async () => {
    const view = { ...PROJECTS, projects: [...PROJECTS.projects, { name: "docs", repos: ["acme/web"], timeout_min: 30, deployed: false }] };
    opsBox({ "projects.list": () => done(view) }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await screen.findByRole("list", { name: "Projects" });
    const shop = row("Projects", "shop");
    expect(within(shop).getByText("acme/api")).toBeInTheDocument();
    expect(within(shop).getByText("parallel runs 2")).toBeInTheDocument();
    expect(within(shop).getByText("timeout 45 minutes (its repositories' largest)")).toBeInTheDocument();
    expect(within(shop).queryByText("not applied yet")).not.toBeInTheDocument();
    const docs = row("Projects", "docs");
    expect(within(docs).getByText("timeout 30 minutes")).toBeInTheDocument();
    expect(within(docs).getByText("not applied yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Projects" })).toHaveAttribute("aria-current", "page");
  });

  it("says what a project is when there is none, with the button that adds one", async () => {
    opsBox({ "projects.list": () => done({ ...PROJECTS, projects: [] }) }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    expect(await screen.findByText("No project yet")).toBeInTheDocument();
    expect(screen.getByText(/A project groups configured repositories under one name/)).toHaveTextContent(
      "Each thread on any of them starts one task for the project. Each repository the task changes gets its own draft change.",
    );
    expect(screen.getAllByRole("button", { name: "Add a project" })).toHaveLength(1);
  });

  it("adds a project: its members from the configured repositories, one in another project not offered, then the plan applied with its digest", async () => {
    const { writes } = opsBox({ "projects.list": () => done(PROJECTS), "repos.list": () => done(REPOS), "projects.add": planOp() }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    fireEvent.click(await screen.findByRole("button", { name: "Add a project" }));
    const add = await screen.findByRole("dialog", { name: "Add a project" });
    const api = await within(add).findByRole("checkbox", { name: /acme\/api/ });
    expect(api).toBeDisabled();
    expect(within(add).getByText("in the project shop")).toBeInTheDocument();
    expect(within(add).getByRole("button", { name: "Plan" })).toBeDisabled();
    fireEvent.change(within(add).getByLabelText("Name (lowercase letters, digits and hyphens)"), { target: { value: "docs" } });
    fireEvent.click(within(add).getByRole("checkbox", { name: /acme\/web/ }));
    fireEvent.change(within(add).getByLabelText("Timeout (minutes)"), { target: { value: "30" } });
    fireEvent.click(within(add).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Add the project docs?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`The project docs is added. ${NOTICE}`)).toBeInTheDocument();
    const args = { name: "docs", repos: ["acme/web"], timeout_min: 30 };
    expect(writes()).toEqual([
      { name: "projects.add", body: { ...args, step: "plan" } },
      { name: "projects.add", body: { ...args, step: "apply", digest: DIGEST } },
    ]);
  });

  it("edits a project: the members added and removed, a number emptied as 0, planned then applied", async () => {
    const { writes } = opsBox({ "projects.list": () => done(PROJECTS), "repos.list": () => done(REPOS), "projects.set": planOp() }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await clickIn("Projects", "shop", "Edit");
    const edit = await screen.findByRole("dialog", { name: "Edit the project shop" });
    const api = await within(edit).findByRole("checkbox", { name: /acme\/api/ });
    expect(api).toBeChecked();
    expect(api).toBeEnabled();
    expect(within(edit).getByRole("button", { name: "Plan" })).toBeDisabled();
    fireEvent.click(within(edit).getByRole("checkbox", { name: /acme\/web/ }));
    fireEvent.click(api);
    fireEvent.change(within(edit).getByLabelText("Parallel runs (1 to 4)"), { target: { value: "" } });
    fireEvent.click(within(edit).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Change the project shop?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`The project shop is changed. ${NOTICE}`)).toBeInTheDocument();
    const args = { name: "shop", add: ["acme/web"], remove: ["acme/api"], max_parallel_runs: 0 };
    expect(writes()).toEqual([
      { name: "projects.set", body: { ...args, step: "plan" } },
      { name: "projects.set", body: { ...args, step: "apply", digest: DIGEST } },
    ]);
  });

  it("removes a project from its row's menu, through the plan", async () => {
    const { writes } = opsBox({ "projects.list": () => done(PROJECTS), "projects.remove": planOp() }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await menuIn("Projects", "shop", "Remove");
    const dialog = await dialogReady("Remove the project shop?", "Remove");
    expect(within(dialog).getByText("Its repositories stay configured. Only the project is removed.")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText(`The project shop is removed. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "projects.remove", body: { name: "shop", step: "plan" } },
      { name: "projects.remove", body: { name: "shop", step: "apply", digest: DIGEST } },
    ]);
  });

  it("shows the box's refusal and a plan's problems as the box words them, with nothing to apply", async () => {
    const answers = [
      done(planned({ valid: false, problems: [{ path: "projects[1].name", message: "docs is the name of a configured repository (acme/docs)" }] })),
      refused(400, "repos names one or more repositories (OWNER/REPO)", "bad_request"),
    ];
    let asked = 0;
    opsBox({ "projects.list": () => done(PROJECTS), "repos.list": () => done(REPOS), "projects.add": () => answers[asked++] ?? done(planned()) }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    fireEvent.click(await screen.findByRole("button", { name: "Add a project" }));
    const add = await screen.findByRole("dialog", { name: "Add a project" });
    fireEvent.change(within(add).getByLabelText("Name (lowercase letters, digits and hyphens)"), { target: { value: "docs" } });
    fireEvent.click(await within(add).findByRole("checkbox", { name: /acme\/web/ }));
    fireEvent.click(within(add).getByRole("button", { name: "Plan" }));
    let dialog = await screen.findByRole("dialog", { name: "Add the project docs?" });
    expect(await within(dialog).findByText("projects[1].name")).toBeInTheDocument();
    expect(within(dialog).getByText(/docs is the name of a configured repository \(acme\/docs\)/)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Apply" })).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    fireEvent.click(await within(await screen.findByRole("dialog", { name: "Add a project" })).findByRole("button", { name: "Plan" }));
    dialog = await screen.findByRole("dialog", { name: "Add the project docs?" });
    expect(await within(dialog).findByText(/epos names one or more repositories \(OWNER\/REPO\)/)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Apply" })).toBeDisabled();
  });

  it("names a repository's project in its row on the repositories page", async () => {
    opsBox({ "repos.list": () => done(REPOS) }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await screen.findByRole("list", { name: "Repositories" });
    expect(within(row("Repositories", "acme/api")).getByText("shop")).toBeInTheDocument();
    expect(within(row("Repositories", "acme/web")).queryByText(/^project/)).not.toBeInTheDocument();
  });
});

describe("Configuration: projects and repositories, joined up", () => {
  it("offers a repository of another project in the project dialog, and the apply moves it", async () => {
    const { writes } = opsBox({ "projects.list": () => done(TWO), "repos.list": () => done(MEMBERS), "projects.set": planOp() }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await clickIn("Projects", "shop", "Edit");
    const edit = await screen.findByRole("dialog", { name: "Edit the project shop" });
    const web = await within(edit).findByRole("checkbox", { name: /acme\/web/ });
    expect(web).toBeEnabled();
    expect(within(edit).getByText("in tools: choosing it moves it here")).toBeInTheDocument();
    fireEvent.click(web);
    fireEvent.click(within(edit).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Change the project shop?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`The project shop is changed. ${NOTICE}`)).toBeInTheDocument();
    const args = { name: "shop", add: ["acme/web"], move: true };
    expect(writes()).toEqual([
      { name: "projects.set", body: { ...args, step: "plan" } },
      { name: "projects.set", body: { ...args, step: "apply", digest: DIGEST } },
    ]);
  });

  it("shows the box's refusal of a move in its own words, with nothing to apply", async () => {
    const words = "acme/web is the only repository of tools. Run abox project remove tools first.";
    opsBox({ "projects.list": () => done(TWO), "repos.list": () => done(MEMBERS), "projects.set": () => refused(409, words) }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await clickIn("Projects", "shop", "Edit");
    const edit = await screen.findByRole("dialog", { name: "Edit the project shop" });
    fireEvent.click(await within(edit).findByRole("checkbox", { name: /acme\/web/ }));
    fireEvent.click(within(edit).getByRole("button", { name: "Plan" }));
    const dialog = await screen.findByRole("dialog", { name: "Change the project shop?" });
    // the alert capitalizes the box's sentence
    expect(await within(dialog).findByText(/^Acme\/web is the only repository of tools\. Run abox project remove tools first\.$/)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Apply" })).toBeDisabled();
  });

  it("moves a repository from its menu on the Repositories tab: the project chosen, its dialog with the repository ticked", async () => {
    const { writes } = opsBox({ "projects.list": () => done(TWO), "repos.list": () => done(MEMBERS), "projects.set": planOp() }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await menuIn("Repositories", "acme/web", "Move to a project…");
    const move = await screen.findByRole("dialog", { name: "Move acme/web to a project" });
    expect(await within(move).findByText("It is in the project tools now. Choosing another project moves it there.")).toBeInTheDocument();
    expect(within(move).getByLabelText("Project")).toHaveValue("shop");
    fireEvent.click(within(move).getByRole("button", { name: "Next" }));
    const edit = await screen.findByRole("dialog", { name: "Edit the project shop" });
    expect(await within(edit).findByRole("checkbox", { name: /acme\/web/ })).toBeChecked();
    fireEvent.click(within(edit).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Change the project shop?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`The project shop is changed. ${NOTICE}`)).toBeInTheDocument();
    expect(writes().map((write) => write.body)).toEqual([
      { name: "shop", add: ["acme/web"], move: true, step: "plan" },
      { name: "shop", add: ["acme/web"], move: true, step: "apply", digest: DIGEST },
    ]);
  });

  it("names a member's limits as its project's, and says where to take it out of its project before Remove", async () => {
    const { writes } = opsBox({ "repos.list": () => done(MEMBERS) }, READS);
    renderView(<ConfigReposPage />, "/config/repos");
    await screen.findByRole("list", { name: "Repositories" });
    const api = row("Repositories", "acme/api");
    expect(within(api).getByText("limits: the project's (shop)")).toBeInTheDocument();
    expect(within(api).queryByText(/parallel runs/)).not.toBeInTheDocument();
    expect(within(api).queryByText(/timeout/)).not.toBeInTheDocument();
    await menuIn("Repositories", "acme/api", "Remove");
    const dialog = await screen.findByRole("dialog", { name: "Remove acme/api?" });
    expect(dialog).toHaveTextContent("acme/api is in the project shop. Remove it from the project shop on the Projects tab first.");
    expect(within(dialog).getByRole("link", { name: "Projects" })).toHaveAttribute("href", "/config/projects");
    expect(dialog).not.toHaveTextContent(/abox/);
    expect(writes()).toEqual([]);
  });

  it("renames a project from its menu, through the plan", async () => {
    const { writes } = opsBox({ "projects.list": () => done(PROJECTS), "projects.rename": planOp() }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await menuIn("Projects", "shop", "Rename");
    const rename = await screen.findByRole("dialog", { name: "Rename the project shop" });
    expect(within(rename).getByRole("button", { name: "Plan" })).toBeDisabled();
    fireEvent.change(within(rename).getByLabelText("New name (lowercase letters, digits and hyphens)"), { target: { value: "store" } });
    fireEvent.click(within(rename).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Rename the project shop to store?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`The project shop is now store. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "projects.rename", body: { name: "shop", new: "store", step: "plan" } },
      { name: "projects.rename", body: { name: "shop", new: "store", step: "apply", digest: DIGEST } },
    ]);
  });

  it("offers Apply on a project not applied yet: the project as configured, through the plan", async () => {
    const view = { ...PROJECTS, projects: [{ ...PROJECTS.projects[0]!, deployed: false }] };
    const { writes } = opsBox({ "projects.list": () => done(view), "projects.set": planOp() }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await clickIn("Projects", "shop", "Apply");
    const dialog = await dialogReady("Apply the project shop?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`The project shop is applied as configured. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "projects.set", body: { name: "shop", step: "plan" } },
      { name: "projects.set", body: { name: "shop", step: "apply", digest: DIGEST } },
    ]);
  });

  it("says the web's own next step when a change is written but not applied, and no CLI command", async () => {
    opsBox({ "projects.list": () => done({ ...PROJECTS, projects: [] }), "repos.list": () => done(REPOS), "projects.add": planOp(applied({ applied: false, restarted: [] })) }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    fireEvent.click(await screen.findByRole("button", { name: "Add a project" }));
    const add = await screen.findByRole("dialog", { name: "Add a project" });
    fireEvent.change(within(add).getByLabelText("Name (lowercase letters, digits and hyphens)"), { target: { value: "docs" } });
    fireEvent.click(await within(add).findByRole("checkbox", { name: /acme\/web/ }));
    fireEvent.click(within(add).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Add the project docs?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText("The project docs is added. The box has not applied the change yet. Plan it again here to apply it.")).toBeInTheDocument();
  });

  it("adds a repository from inside the project dialog, and comes back to it", async () => {
    opsBox({ "projects.list": () => done(PROJECTS), "repos.list": () => done(MEMBERS), "repos.candidates": () => done(CANDIDATES) }, READS);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await clickIn("Projects", "shop", "Edit");
    const edit = await screen.findByRole("dialog", { name: "Edit the project shop" });
    fireEvent.click(await within(edit).findByRole("button", { name: "Add a repository" }));
    expect(await screen.findByRole("heading", { name: "Add a repository" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: "Edit the project shop" })).not.toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));
    expect(await screen.findByRole("dialog", { name: "Edit the project shop" })).toBeInTheDocument();
  });
});

const HARNESSES = {
  default: "opencode",
  harnesses: [
    { id: "opencode", name: "OpenCode", installed: true, default: true, model: "deepseek/deepseek-flash" },
    { id: "claude-code", name: "Claude", installed: true, default: false, model: "anthropic/claude-sonnet-5-5" },
  ],
};
const ONE = { ...HARNESSES, harnesses: [HARNESSES.harnesses[0]!, { ...HARNESSES.harnesses[1]!, installed: false, model: undefined }] };

describe("Configuration: a repository's and a project's harness", () => {
  const reads = [...READS, "harness.show"];

  it("shows a project's harness on its row", async () => {
    const named: OpProjects = { ...PROJECTS, projects: [{ ...PROJECTS.projects[0]!, harness: "claude-code" }] };
    opsBox({ "projects.list": () => done(named), "repos.list": () => done(MEMBERS), "harness.show": () => done(HARNESSES) }, reads);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await screen.findByRole("list", { name: "Projects" });
    expect(within(row("Projects", "shop")).getByText("claude-code")).toBeInTheDocument();
  });

  it("chooses a project's harness when the box has two, through the plan", async () => {
    const { writes } = opsBox({ "projects.list": () => done(TWO), "repos.list": () => done(MEMBERS), "projects.set": planOp(), "harness.show": () => done(HARNESSES) }, reads);
    renderView(<ConfigProjectsPage />, "/config/projects");
    await clickIn("Projects", "shop", "Edit");
    const edit = await screen.findByRole("dialog", { name: "Edit the project shop" });
    const field = await within(edit).findByRole("combobox", { name: "Harness" });
    expect(within(field).getByRole("option", { name: "None of its own: OpenCode" })).toBeInTheDocument();
    fireEvent.change(field, { target: { value: "claude-code" } });
    fireEvent.click(within(edit).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Change the project shop?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`The project shop is changed. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "projects.set", body: { name: "shop", harness: "claude-code", step: "plan" } },
      { name: "projects.set", body: { name: "shop", harness: "claude-code", step: "apply", digest: DIGEST } },
    ]);
  });

  it("takes a repository's harness away, and offers none on a box with one harness", async () => {
    const named: OpRepos = { ...MEMBERS, repos: [{ ...MEMBERS.repos[0]!, entry: { ...MEMBERS.repos[0]!.entry, harness: "claude-code" } }, MEMBERS.repos[1]!] };
    const { writes } = opsBox({ "projects.list": () => done(TWO), "repos.list": () => done(named), "repos.set": planOp(), "harness.show": () => done(ONE) }, reads);
    renderView(<ConfigReposPage />, "/config/repos");
    await clickIn("Repositories", "acme/web", "Edit");
    const web = await screen.findByRole("dialog", { name: "Edit acme/web" });
    await screen.findByRole("list", { name: "Repositories" });
    expect(within(web).queryByRole("combobox", { name: "Harness" })).not.toBeInTheDocument();
    fireEvent.click(within(web).getByRole("button", { name: "Cancel" }));
    await clickIn("Repositories", "acme/api", "Edit");
    const api = await screen.findByRole("dialog", { name: "Edit acme/api" });
    const field = await within(api).findByRole("combobox", { name: "Harness" });
    expect(within(field).getByRole("option", { name: "claude-code (not installed)" })).toBeInTheDocument();
    fireEvent.change(field, { target: { value: "" } });
    fireEvent.click(within(api).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady("Change acme/api?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    await screen.findByText(/acme\/api is changed/);
    expect(writes()[0]).toEqual({ name: "repos.set", body: { slug: "acme/api", fields: { harness: "" }, step: "plan" } });
  });
});
