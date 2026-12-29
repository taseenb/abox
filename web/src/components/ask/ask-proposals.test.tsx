import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpExtStagePlan, OpProposal, OpSkillsPlanned } from "@api/types";
import STAGE_JSON from "@golden/ops/ext-stage-plan.json";

import { AskPage } from "@/views/ask";
import { applied, DIGEST, EXTENSIONS, planned } from "@/test-config";
import { dialogReady, done, opsBox } from "@/test-ops";
import { renderView } from "@/test-render";
import { fakeBodyStreams } from "@/test-stream";

import { AskLauncher } from "./ask-launcher";
import { NOT_FROM_AN_ANSWER, NOTHING_TO_CHANGE } from "./proposal-review";
import { AskProvider } from "./ask-state";

/**
 * An answer's proposals: drawn under it, each reviewed in its operation's own dialog (the plan first,
 * marked via "ask"), applied only by that dialog's Apply. The box is faked: `api.stream` for the ask, fetch for the ops.
 */

const HARNESS: OpProposal = {
  kind: "harness",
  command: "sudo abox harness default opencode",
  op: "harness.default",
  args: { id: "opencode" },
  summary: "Make opencode the harness of runs that name none",
};

const SKILL_TEXT = "---\nname: rehearsal-note\ndescription: Notes a rehearsal.\n---\nWrite one line about the rehearsal.\n";
const SKILL: OpProposal = {
  kind: "skill",
  command: "abox skills add rehearsal-note",
  op: "skills.write",
  args: { put: [{ name: "rehearsal-note", source: "ask", files: { "SKILL.md": btoa(SKILL_TEXT) } }] },
  summary: "Add the skill rehearsal-note",
};
const SKILL_PLAN: OpSkillsPlanned = { digest: DIGEST, skills: [{ name: "rehearsal-note", action: "add", files: [{ path: "SKILL.md", text: SKILL_TEXT }] }] };

const MEMORY: OpProposal = { kind: "extension", command: "sudo abox ext add hindsight", op: "ext.add", args: { id: "hindsight" }, summary: "Add the Memory extension" };
const DOCKER: OpProposal = { kind: "extension", command: "sudo abox ext add docker", op: "ext.add", args: { id: "docker" }, summary: "Add the Docker extension" };
const STAGE = STAGE_JSON as OpExtStagePlan;

const answer = (proposals: unknown) => ({ text: "Run `sudo abox harness default opencode`.", model: "acme/model-large", costUSD: 0.0123, unpriced: false, proposals });

/** The Ask page with one question answered with `proposals`. */
async function answered(proposals: unknown) {
  const calls = fakeBodyStreams();
  renderView(
    <AskProvider>
      <AskPage />
    </AskProvider>,
    "/ask",
  );
  await screen.findByRole("heading", { level: 1, name: "Ask abox" });
  fireEvent.change(screen.getByRole("textbox", { name: "Question" }), { target: { value: "Which harness do runs use?" } });
  fireEvent.click(screen.getByRole("button", { name: "Ask" }));
  await act(async () => calls[0]?.resolve(answer(proposals)));
  await screen.findByText("model acme/model-large · $0.0123");
  return screen.queryByRole("region", { name: "Proposed changes" });
}

/** The answer's proposals, drawn. */
async function proposing(proposals: unknown): Promise<HTMLElement> {
  const section = await answered(proposals);
  if (section === null) throw new Error("no proposals drawn");
  return section;
}

const rows = (section: HTMLElement) => within(section).getAllByRole("listitem");

describe("an answer's proposals", () => {
  it("draws each under the answer, its summary as text, its command, and Review; a proposal not drawable is left out", async () => {
    opsBox({}, []);
    const section = await proposing([
      HARNESS,
      { op: 7, command: "x", summary: "not a proposal" },
      { kind: "future", command: "abox future <b>thing</b>", op: "future.op", args: {}, summary: "Do a <i>future</i> thing" },
    ]);
    expect(section).toHaveTextContent("The answer proposes 2 changes. Each is applied only after you review its plan and apply it.");
    const [harness, future] = rows(section);
    expect(harness).toHaveTextContent("Make opencode the harness of runs that name none");
    expect(within(harness!).getByText("sudo abox harness default opencode").tagName).toBe("CODE");
    expect(within(harness!).getByRole("button", { name: "Review: Make opencode the harness of runs that name none" })).toBeEnabled();
    // a newer box's operation: its command only; the model's words drawn as text, never markup
    expect(future).toHaveTextContent("Do a <i>future</i> thing");
    expect(future).toHaveTextContent("abox future <b>thing</b>");
    expect(future).toHaveTextContent("Run it from a terminal.");
    expect(within(future!).queryByRole("button")).toBeNull();
    expect(section.querySelector("i, b")).toBeNull();
    expect(screen.queryByText("not a proposal")).toBeNull();
  });

  it.each([["none", undefined], ["an empty list", []], ["not a list", "harness.default"], ["none drawable", [{ op: "harness.default" }]]])(
    "draws nothing for an answer whose proposals are %s",
    async (_, proposals) => {
      opsBox({}, []);
      expect(await answered(proposals)).toBeNull();
    },
  );

  it("reviews one through its plan, marked via ask: Cancel applies nothing; Apply applies the plan's digest and the row says so", async () => {
    const { writes } = opsBox({ "harness.default": (body) => (body["step"] === "plan" ? done(planned()) : done(applied({ restarted: [] }))) }, []);
    const section = await proposing([HARNESS]);
    const review = () => fireEvent.click(within(section).getByRole("button", { name: "Review: Make opencode the harness of runs that name none" }));

    review();
    let dialog = await dialogReady(HARNESS.summary, "Apply");
    expect(within(dialog).getByRole("list", { name: "What the apply does to each service" })).toBeInTheDocument(); // the plan, drawn
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(writes()).toEqual([{ name: "harness.default", body: { id: "opencode", step: "plan" }, via: "ask" }]);

    review();
    dialog = await dialogReady(HARNESS.summary, "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(writes()).toEqual([
      { name: "harness.default", body: { id: "opencode", step: "plan" }, via: "ask" },
      { name: "harness.default", body: { id: "opencode", step: "plan" }, via: "ask" },
      { name: "harness.default", body: { id: "opencode", step: "apply", digest: DIGEST }, via: "ask" },
    ]);
    const [row] = rows(section);
    expect(row).toHaveTextContent("Applied.");
    expect(within(row!).queryByRole("button")).toBeNull();
    // the row's word is a status that takes the focus the gone Review button had
    const said = within(row!).getByRole("status");
    expect(said).toHaveTextContent("Applied.");
    await waitFor(() => expect(document.activeElement).toBe(said));
  });

  it("reviews a skill by its files' whole text, and saves it with the plan's digest", async () => {
    const { writes } = opsBox({ "skills.write": (body) => (body["step"] === "plan" ? done(SKILL_PLAN) : done({ written: ["rehearsal-note"] })) }, []);
    const section = await proposing([SKILL]);
    fireEvent.click(within(section).getByRole("button", { name: "Review: Add the skill rehearsal-note" }));
    const dialog = await dialogReady(SKILL.summary, "Save");
    expect(within(dialog).getByText("The skill rehearsal-note is new. Its files:")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("rehearsal-note/SKILL.md").textContent).toBe(SKILL_TEXT);
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(writes()).toEqual([
      { name: "skills.write", body: { ...SKILL.args, step: "plan" }, via: "ask" },
      { name: "skills.write", body: { ...SKILL.args, step: "apply", digest: DIGEST }, via: "ask" },
    ]);
    expect(rows(section)[0]).toHaveTextContent("Saved.");
  });

  it("shows an extension's consent, and gives a root-equivalent one, or one refused, no Apply (the CLI's rule)", async () => {
    const root = { ...STAGE.consent!, ok: true, risk: { level: "root-equivalent" as const, reasons: [] } };
    const refusal = { ok: false, problems: ["extension.json: hooks.up is empty"] };
    let consent: object = root;
    const { writes } = opsBox({ "ext.add": () => done({ ...planned(), consent }) }, []);
    const section = await proposing([DOCKER]);
    const review = () => fireEvent.click(within(section).getByRole("button", { name: "Review: Add the Docker extension" }));

    review();
    let dialog = await screen.findByRole("dialog", { name: DOCKER.summary });
    expect(await within(dialog).findByText(NOT_FROM_AN_ANSWER)).toBeInTheDocument();
    expect(within(dialog).getByText("root-equivalent")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Apply" })).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));

    consent = refusal;
    review();
    dialog = await screen.findByRole("dialog", { name: DOCKER.summary });
    expect(await within(dialog).findByText(NOT_FROM_AN_ANSWER)).toBeInTheDocument();
    expect(within(dialog).getByText("extension.json: hooks.up is empty")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Apply" })).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(writes().map((w) => [w.body["step"], w.via])).toEqual([
      ["plan", "ask"],
      ["plan", "ask"],
    ]);
  });

  it("says a plan that changes nothing, and offers no Apply or Save", async () => {
    const same: OpSkillsPlanned = { digest: DIGEST, skills: [{ name: "rehearsal-note", action: "replace", files: [] }], unchanged: true };
    const { writes } = opsBox({ "harness.default": () => done({ ...planned(), unchanged: true }), "skills.write": () => done(same) }, []);
    const section = await proposing([HARNESS, SKILL]);
    fireEvent.click(within(section).getByRole("button", { name: "Review: Make opencode the harness of runs that name none" }));
    let dialog = await screen.findByRole("dialog", { name: HARNESS.summary });
    expect(await within(dialog).findByText(NOTHING_TO_CHANGE)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Apply" })).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    fireEvent.click(within(section).getByRole("button", { name: "Review: Add the skill rehearsal-note" }));
    dialog = await screen.findByRole("dialog", { name: SKILL.summary });
    expect(await within(dialog).findByText(NOTHING_TO_CHANGE)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Save" })).toBeDisabled();
    expect(writes().map((w) => w.body["step"])).toEqual(["plan", "plan"]);
  });

  it("asks an extension's options before its plan, as the Extensions page does, and draws the plan's warnings", async () => {
    const warning = "model acme/nope was not found for provider acme. It is set anyway";
    const { writes } = opsBox(
      { "ext.list": () => done(EXTENSIONS), "ext.add": (body) => (body["step"] === "plan" ? done({ ...planned(), warnings: [warning] }) : done(applied({ restarted: [] }))) },
      ["ext.list"],
    );
    const section = await proposing([MEMORY]);
    fireEvent.click(within(section).getByRole("button", { name: "Review: Add the Memory extension" }));
    await screen.findByLabelText("llm.provider");
    const options = screen.getByRole("dialog", { name: "Add Memory" });
    fireEvent.change(within(options).getByLabelText("llm.provider"), { target: { value: "deepseek" } });
    fireEvent.change(within(options).getByLabelText("llm.model"), { target: { value: "deepseek-flash" } });
    fireEvent.click(within(options).getByRole("button", { name: "Plan" }));
    const dialog = await dialogReady(MEMORY.summary, "Apply");
    expect(within(dialog).getByText(warning)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const args = { id: "hindsight", options: { llm: { provider: "deepseek", model: "deepseek-flash" } } };
    expect(writes()).toEqual([
      { name: "ext.add", body: { ...args, step: "plan" }, via: "ask" },
      { name: "ext.add", body: { ...args, step: "apply", digest: DIGEST }, via: "ask" },
    ]);
  });

  it("shows a harness proposal's model in its options form, and plans the model typed there, not the proposal's", async () => {
    const OPENCODE: OpProposal = {
      kind: "extension",
      command: "sudo abox ext add opencode --model deepseek/deepseek-flash",
      op: "ext.add",
      args: { id: "opencode", model: "deepseek/deepseek-flash" },
      summary: "Add the extension opencode",
    };
    const models = { type: "object", description: "The harness's models.", properties: { default: { type: "string", description: "Runs' model." } } };
    const opencode = { id: "opencode", name: "OpenCode", description: "OpenCode.", version: "1.4.0", configured: false, origin: "abox", options: { models }, config: {} };
    const list = { ...EXTENSIONS, extensions: [...EXTENSIONS.extensions, opencode] };
    const { writes } = opsBox({ "ext.list": () => done(list), "ext.add": () => done(planned()) }, ["ext.list"]);
    const section = await proposing([OPENCODE]);
    fireEvent.click(within(section).getByRole("button", { name: "Review: Add the extension opencode" }));
    const field = await screen.findByLabelText("models.default");
    expect(field).toHaveValue("deepseek/deepseek-flash");
    fireEvent.change(field, { target: { value: "deepseek/deepseek-pro" } });
    fireEvent.click(within(screen.getByRole("dialog", { name: "Add OpenCode" })).getByRole("button", { name: "Plan" }));
    await dialogReady(OPENCODE.summary, "Apply");
    expect(writes()).toEqual([{ name: "ext.add", body: { id: "opencode", options: { models: { default: "deepseek/deepseek-pro" } }, step: "plan" }, via: "ask" }]);
  });

  it("opens Review over the ask panel: its Escape closes the Review, and the panel stays", async () => {
    opsBox({ "harness.default": () => done(planned()) }, []);
    const calls = fakeBodyStreams();
    renderView(
      <AskProvider>
        <AskLauncher />
      </AskProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Ask abox" }));
    const sheet = await screen.findByRole("dialog", { name: "Ask abox" });
    fireEvent.change(within(sheet).getByRole("textbox", { name: "Question" }), { target: { value: "Which harness do runs use?" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    await act(async () => calls[0]?.resolve(answer([HARNESS])));
    fireEvent.click(within(sheet).getByRole("button", { name: "Review: Make opencode the harness of runs that name none" }));
    await dialogReady(HARNESS.summary, "Apply");
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: HARNESS.summary })).toBeNull());
    expect(screen.getByRole("dialog", { name: "Ask abox" })).toBeInTheDocument();
  });
});
