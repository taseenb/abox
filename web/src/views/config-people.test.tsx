import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpPeopleList } from "@api/types";

import { renderView } from "@/test-render";
import { HEALTH, json } from "@/test-server";
import { applied, DIGEST, NOTICE, PEOPLE, planned, PROJECTS } from "@/test-config";
import { refusal } from "@/test-data";
import { clickIn, dialogReady, done, opsBox, row } from "@/test-ops";

import { ConfigPeoplePage } from "./config-people";

const READS = ["people.list", "projects.list"];

const REFUSED = { "/api/health": () => json(200, { ...HEALTH, refusals: [refusal()] }) };

const planOp = (note?: string) => (body: Record<string, unknown>) =>
  body["step"] === "plan" ? done({ ...planned(), ...(note !== undefined ? { note } : {}) }) : done(applied());

const box = (over: Partial<OpPeopleList> = {}) => opsBox({ "people.list": () => done({ ...PEOPLE, ...over }), "projects.list": () => done(PROJECTS), "people.add": planOp(), "people.remove": planOp() }, READS, REFUSED);

describe("Configuration: people", () => {
  it("shows each list as a table: the box's, then a project's own, with its ids and whether it is applied", async () => {
    box();
    renderView(<ConfigPeoplePage />, "/config/people");
    await screen.findByRole("list", { name: "The box's list" });
    expect(row("The box's list", "alice")).toHaveTextContent("github:alice");
    expect(row("The box's list", "alice")).toHaveTextContent("github:alice account 583231");
    expect(row("The box's list", "alice")).toHaveTextContent("slack:U1 no account number");
    expect(row("The project shop", "bob")).toHaveTextContent("github:bob");
    const shop = screen.getByRole("heading", { name: "The project shop" }).closest("section") as HTMLElement;
    expect(within(shop).getByText("not applied yet")).toBeInTheDocument();
    const own = screen.getByRole("heading", { name: "The box's list" }).closest("section") as HTMLElement;
    expect(within(own).queryByText("not applied yet")).toBeNull();
  });

  it("adds a person: the plan first, then the apply, to the list chosen", async () => {
    const { writes } = box();
    renderView(<ConfigPeoplePage />, "/config/people");
    await screen.findByRole("list", { name: "The box's list" });
    const own = screen.getByRole("heading", { name: "The box's list" }).closest("section") as HTMLElement;
    fireEvent.click(within(own).getByRole("button", { name: "Add a person" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a person" });
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "dave" } });
    fireEvent.change(within(dialog).getByLabelText(/^Ids, one per line/), { target: { value: "github:dave\n\n slack:U9 \n" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan" }));
    const plan = await dialogReady("Add dave to the box's list?", "Apply");
    fireEvent.click(within(plan).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`dave is added to the box's list. ${NOTICE}`)).toBeInTheDocument();
    const args = { name: "dave", ids: ["github:dave", "slack:U9"] };
    expect(writes()).toEqual([
      { name: "people.add", body: { ...args, step: "plan" } },
      { name: "people.add", body: { ...args, step: "apply", digest: DIGEST } },
    ]);
  });

  it("shows the plan's note when a project gets its own list", async () => {
    const note = "The project shop gets its own list. It replaces the box's list there.";
    opsBox({ "people.list": () => done(PEOPLE), "projects.list": () => done(PROJECTS), "people.add": planOp(note) }, READS, REFUSED);
    renderView(<ConfigPeoplePage />, "/config/people");
    await screen.findByRole("list", { name: "The box's list" });
    const own = screen.getByRole("heading", { name: "The box's list" }).closest("section") as HTMLElement;
    fireEvent.click(within(own).getByRole("button", { name: "Add a person" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a person" });
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "dave" } });
    fireEvent.change(within(dialog).getByLabelText(/^Ids, one per line/), { target: { value: "github:dave" } });
    await within(dialog).findByRole("option", { name: "The project shop" });
    fireEvent.change(within(dialog).getByLabelText("List"), { target: { value: "shop" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Plan" }));
    const plan = await dialogReady("Add dave to the list of the project shop?", "Apply");
    expect(within(plan).getByText(note)).toBeInTheDocument();
  });

  it("removes one id of a person, and a person, each through its plan", async () => {
    const { writes } = box();
    renderView(<ConfigPeoplePage />, "/config/people");
    await clickIn("The box's list", "alice", "More for alice");
    fireEvent.click(screen.getByRole("menuitem", { name: "Remove slack:U1" }));
    const one = await dialogReady("Remove slack:U1 from alice?", "Remove");
    fireEvent.click(within(one).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText(`slack:U1 is removed from alice. ${NOTICE}`)).toBeInTheDocument();

    await clickIn("The project shop", "bob", "More for bob");
    expect(screen.queryByRole("menuitem", { name: "Remove github:bob" })).toBeNull();
    fireEvent.click(screen.getByRole("menuitem", { name: "Remove person" }));
    const person = await dialogReady("Remove bob from the list of the project shop?", "Remove");
    fireEvent.click(within(person).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText(`bob is removed from the list of the project shop. ${NOTICE}`)).toBeInTheDocument();
    expect(writes().map((op) => op.body)).toEqual([
      { id: "slack:U1", step: "plan" },
      { id: "slack:U1", step: "apply", digest: DIGEST },
      { name: "bob", project: "shop", step: "plan" },
      { name: "bob", project: "shop", step: "apply", digest: DIGEST },
    ]);
  });

  it("lists the recent refusals; a refusal's Add opens the dialog with the name and the id filled in", async () => {
    box();
    renderView(<ConfigPeoplePage />, "/config/people");
    await screen.findByRole("list", { name: "Recent refusals" });
    const refused = row("Recent refusals", "github:Carol");
    expect(refused).toHaveTextContent("carol");
    expect(refused).toHaveTextContent("acme/api#9");
    expect(within(refused).queryByRole("link")).toBeNull();
    fireEvent.click(within(refused).getByRole("button", { name: "Add" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a person" });
    expect(within(dialog).getByLabelText("Name")).toHaveValue("carol");
    expect(within(dialog).getByLabelText(/^Ids, one per line/)).toHaveValue("github:Carol");
    expect(within(dialog).getByLabelText("List")).toHaveValue("");
    expect(within(dialog).getByRole("button", { name: "Plan" })).toBeEnabled();
  });

  it("a refusal of GitHub's ghost (a deleted account) has no Add", async () => {
    opsBox({ "people.list": () => done(PEOPLE), "projects.list": () => done(PROJECTS) }, READS, {
      "/api/health": () => json(200, { ...HEALTH, refusals: [refusal({ person: "github:ghost", name: "ghost" }), refusal()] }),
    });
    renderView(<ConfigPeoplePage />, "/config/people");
    await screen.findByRole("list", { name: "Recent refusals" });
    expect(within(row("Recent refusals", "github:ghost")).queryByRole("button", { name: "Add" })).toBeNull();
    expect(within(row("Recent refusals", "github:Carol")).getByRole("button", { name: "Add" })).toBeInTheDocument();
  });

  it("an empty box list says nobody can start a run, and offers the Add button", async () => {
    opsBox({ "people.list": () => done({ ...PEOPLE, lists: [{ people: [], deployed: true }] }), "projects.list": () => done(PROJECTS) }, READS);
    renderView(<ConfigPeoplePage />, "/config/people");
    expect(await screen.findByText("The people list is empty")).toBeInTheDocument();
    expect(screen.getByText(/Nobody can start a run\. Add a person here, or run/)).toBeInTheDocument();
    expect(screen.getByText("sudo abox people add NAME github:LOGIN")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add a person" })).toBeInTheDocument();
    expect(await screen.findByText("Nobody was refused recently.")).toBeInTheDocument();
  });
});
