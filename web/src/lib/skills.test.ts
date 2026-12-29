import { screen, within } from "@testing-library/react";
import { createElement } from "react";
import { describe, expect, it } from "vitest";

import type { OpSkillsState } from "@api/types";

import { renderView } from "@/test-render";
import { done, opsBox } from "@/test-ops";
import { ConfigSkillsPage } from "@/views/config-skills";

import { skillRows } from "./skills";

const STATE: OpSkillsState = {
  dir: "/home/abox-agent/.agents/skills",
  digest: "d1",
  skills: [
    { name: "lint", owner: "admin", source: "https://example.com/skills.git#pack@0123abcd", description: "Lint a change.", files: {}, in_sync: true },
    { name: "notes", owner: "ext:hindsight", source: "extensions/hindsight", description: "Keep notes.", files: {}, in_sync: true },
    { name: "review", owner: "admin", source: "/home/me/skills/review", description: "Review a change.", files: { "SKILL.md": "h" }, in_sync: false },
  ],
};

describe("the Skills view", () => {
  it("lists each skill's owner, source and whether it is in sync, from skills.state", async () => {
    const box = opsBox({ "skills.state": () => done(STATE) }, ["skills.state"]);
    renderView(createElement(ConfigSkillsPage), "/config/skills");
    const list = await screen.findByRole("list", { name: "Skills" });
    const lint = within(list).getByText("lint").closest("li") as HTMLElement;
    expect(within(lint).getByText("yours")).toBeTruthy();
    expect(within(lint).getByText("https://example.com/skills.git#pack@0123abcd")).toBeTruthy();
    expect(within(lint).getByText("in sync")).toBeTruthy();
    const notes = within(list).getByText("notes").closest("li") as HTMLElement;
    expect(within(notes).getByText("extension hindsight")).toBeTruthy();
    const review = within(list).getByText("review").closest("li") as HTMLElement;
    expect(within(review).getByText("changed on the box")).toBeTruthy();
    expect(screen.getByText(STATE.dir)).toBeTruthy();
    expect(box.writes()).toEqual([]);
  });

  it("says a recorded skill with no file on the box has no folder there, as abox skills list does", () => {
    const rows = skillRows({ ...STATE, skills: [{ ...STATE.skills[2]!, files: {} }, STATE.skills[2]!] });
    expect(rows.map((row) => row.sync)).toEqual(["no folder on the box", "changed on the box"]);
  });

  it("names an unrecorded source", () => {
    const rows = skillRows({ ...STATE, skills: [{ ...STATE.skills[0]!, source: "" }] });
    expect(rows[0]).toMatchObject({ owner: "yours", source: "unknown", sync: "in sync" });
  });
});
