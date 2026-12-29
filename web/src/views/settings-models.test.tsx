import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpModelCatalog } from "@api/types";

import { renderView } from "@/test-render";
import { fakeApi, json, type Routes } from "@/test-server";
import { catalogAnswer, MODELS } from "@/test-settings";
import { applied, DIGEST, DIGEST2, plan, planned } from "@/test-config";

import { SettingsModelsPage } from "./settings-models";

const FRESH = {
  "/api/session": () =>
    json(200, { authenticated: true, expires_at: "2099-01-01T00:00:00Z", login_at: "2099-01-01T00:00:00Z", fresh_until: "2099-01-01T00:10:00Z" }),
};
const STALE = {
  "/api/session": () =>
    json(200, { authenticated: true, expires_at: "2099-01-01T00:00:00Z", login_at: "2026-11-10T12:00:00Z", fresh_until: "2026-11-10T12:10:00Z" }),
};

const done = (result: unknown) => json(200, { id: "a".repeat(16), ok: true, result });
const refused = (status: number, error: string, more: object = {}) => json(status, { id: "a".repeat(16), error, kind: "refused", ...more });

const setResult = (body: Record<string, unknown>) => ({
  target: body["target"],
  ...(body["role"] !== undefined ? { role: body["role"] } : {}),
  ref: body["clear"] === true ? "" : body["ref"],
  found: true,
  price: "",
  key_sealed: true,
  applied: true,
});
/** model.set as the box answers it: a plan, then the apply of that plan's digest. */
const modelSet = (body: Record<string, unknown>) => (body["step"] === "plan" ? done(planned()) : done(setResult(body)));

const READS = ["model.show", "catalog.models", "harness.show"];

/** harness.show: OpenCode for runs that name none; Claude installed (with no model, or claude), or not. */
const harnesses = ({ installed = true, claude = undefined as string | undefined } = {}) => ({
  default: "opencode",
  harnesses: [
    { id: "opencode", name: "OpenCode", installed: true, default: true, model: "deepseek/deepseek-flash#max" },
    { id: "claude-code", name: "Claude", installed, default: false, ...(claude !== undefined ? { model: claude } : {}) },
  ],
});

interface Sent {
  name: string;
  body: Record<string, unknown>;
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
    bodies: (name: string) => sent.filter((op) => op.name === name).map((op) => op.body),
  };
}

const reads = (more: Record<string, (body: Record<string, unknown>) => Response> = {}) => ({
  "model.show": () => done(MODELS),
  "catalog.models": (body: Record<string, unknown>) => done(catalogAnswer(body)),
  "model.set": modelSet,
  "harness.show": () => done(harnesses()),
  ...more,
});

const roles = () => screen.getByRole("grid", { name: "Roles" });
const models = () => screen.getByRole("grid", { name: "Models" });

/** The cells' text of the roles table's row for `slot`. */
function roleRow(slot: string): string[] {
  const row = within(roles())
    .getAllByRole("row")
    .find((tr) => tr.querySelector("td")?.textContent === slot);
  if (row === undefined) throw new Error(`no row for ${slot}`);
  return [...row.querySelectorAll("td")].map((td) => td.textContent ?? "");
}

/** The references the search's table lists, in order (each model's reference is its first cell's code). */
const listed = () =>
  within(models())
    .queryAllByRole("row")
    .flatMap((tr) => tr.querySelector("td code")?.textContent ?? []);

const cursorOf = (grid: HTMLElement) => {
  const id = grid.getAttribute("aria-activedescendant");
  return id === null ? null : (document.getElementById(id)?.querySelector("td")?.textContent ?? null);
};

const press = (target: Element, key: string) => fireEvent.keyDown(target, { key });

/** Opens the search for a row with a click, and waits for the catalog's first answer. */
async function search(slot: string, title: string): Promise<HTMLElement> {
  await screen.findByRole("grid", { name: "Roles" });
  const row = within(roles())
    .getAllByRole("row")
    .find((tr) => tr.querySelector("td")?.textContent === slot);
  fireEvent.click(row!.querySelector("td")!);
  const panel = await screen.findByRole("region", { name: title });
  await waitFor(() => expect(listed().length).toBeGreaterThan(0));
  return panel;
}

const chooseModel = (ref: string) => {
  const row = within(models())
    .getAllByRole("row")
    .find((tr) => tr.querySelector("td code")?.textContent === ref);
  fireEvent.click(row!.querySelector("td")!);
};

/** The review's changes, in the order they are written: each one's role, then its models (was → now), then its progress. */
const changes = (dialog: HTMLElement) => within(within(dialog).getByRole("list", { name: "The changes" })).getAllByRole("listitem");

async function reviewReady(save: RegExp | string = /^Save/): Promise<HTMLElement> {
  fireEvent.click(screen.getByRole("button", { name: "Review and save" }));
  const dialog = await screen.findByRole("dialog", { name: "Review and save" });
  await waitFor(() => expect(within(dialog).getByRole("button", { name: save })).toBeEnabled());
  return dialog;
}

describe("Settings: models, the roles table", () => {
  it("opens on every row's model, variant, price and key, the harness named, without asking for the catalog", async () => {
    const { asked } = box(reads({ "model.show": () => done({ ...MODELS, harness: "OpenCode" }) }));
    renderView(<SettingsModelsPage />, "/settings/models");
    await screen.findByRole("grid", { name: "Roles" });
    expect(within(roles()).getAllByRole("row").slice(1).map((tr) => tr.querySelector("td")?.textContent)).toEqual(["default", "small", "abox", "triage", "lead", "builder", "reviewer", "explorer"]);
    expect(roleRow("default").slice(0, 5)).toEqual(["default", "deepseek/deepseek-flash", "max", "0.15/0.6", "sealed"]);
    expect(roleRow("small").slice(0, 5)).toEqual(["small", "none", "", "", ""]);
    expect(roleRow("abox").slice(0, 5)).toEqual(["abox", "= default", "", "", ""]);
    expect(roleRow("triage").slice(0, 5)).toEqual(["triage", "= default", "", "", ""]);
    expect(roleRow("reviewer").slice(0, 5)).toEqual(["reviewer", "anthropic/claude-haiku-5-5", "", "1/5", "no key"]);
    expect(screen.getByRole("heading", { name: /Models/ })).toHaveTextContent("OpenCode");
    // only a row with a model of its own can be cleared, and never the default
    expect(screen.getByRole("button", { name: "Clear the reviewer role" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Clear the (default|small|abox|triage)/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Review and save" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Discard" })).toBeDisabled();
    expect(asked).not.toContain("/api/ops/catalog.models");
  });

  it("is driven from the keyboard as the terminal is: the search, a choice, Esc, c to clear, s to review", async () => {
    box(reads());
    renderView(<SettingsModelsPage />, "/settings/models");
    await screen.findByRole("grid", { name: "Roles" });
    roles().focus();
    press(roles(), "ArrowDown");
    press(roles(), "ArrowDown");
    expect(cursorOf(roles())).toBe("abox");
    expect(screen.getByText(/Answers abox ask: questions about abox and this box/)).toBeInTheDocument();
    press(roles(), "ArrowDown");
    press(roles(), "ArrowDown");
    expect(cursorOf(roles())).toBe("lead");
    expect(screen.getByText(/Leads a run\. It gives the edits/)).toBeInTheDocument();
    press(roles(), "Enter");
    const panel = await screen.findByRole("region", { name: "Choose a model for the lead role" });
    const field = within(panel).getByRole("searchbox", { name: "Search the models" });
    expect(field).toHaveFocus();
    await waitFor(() => expect(listed()).toHaveLength(5));
    // the role uses the default's model: the cursor starts there, the arrows from the field move it
    expect(cursorOf(models())).toMatch(/^deepseek\/deepseek-flash/);
    press(field, "ArrowDown");
    expect(cursorOf(models())).toMatch(/^deepseek\/deepseek-v4-pro/);
    press(field, "Enter"); // no variants: staged at once, back to the roles
    await waitFor(() => expect(screen.queryByRole("region", { name: /Choose/ })).not.toBeInTheDocument());
    expect(roles()).toHaveFocus();
    expect(roleRow("lead")[1]).toContain("deepseek/deepseek-v4-pro");
    expect(roleRow("lead")[1]).toContain("unsaved");
    expect(screen.getByText("1 unsaved")).toBeInTheDocument();

    press(roles(), "ArrowUp");
    press(roles(), "Enter");
    const triage = await screen.findByRole("searchbox", { name: "Search the models" });
    press(triage, "Escape"); // an empty field: back to the roles
    await waitFor(() => expect(screen.queryByRole("region", { name: /Choose/ })).not.toBeInTheDocument());
    expect(roles()).toHaveFocus();

    press(roles(), "End");
    expect(cursorOf(roles())).toBe("explorer");
    press(roles(), "ArrowUp");
    expect(cursorOf(roles())).toBe("reviewer");
    press(roles(), "c");
    expect(roleRow("reviewer")[1]).toContain("= default");
    expect(screen.getByText("2 unsaved")).toBeInTheDocument();
    press(roles(), "s");
    const dialog = await screen.findByRole("dialog", { name: "Review and save" });
    expect(changes(dialog).map((item) => item.textContent)).toEqual(["lead= default → deepseek/deepseek-v4-pro", "revieweranthropic/claude-haiku-5-5 → = default"]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(roleRow("lead")[1]).toBe("= default");
    expect(roleRow("reviewer")[1]).toBe("anthropic/claude-haiku-5-5");
    expect(screen.queryByText(/unsaved/)).not.toBeInTheDocument();
  });

  it("undoes one row's change, and drops a change back to what the box has", async () => {
    box(reads());
    renderView(<SettingsModelsPage />, "/settings/models");
    await search("builder", "Choose a model for the builder role");
    chooseModel("deepseek/deepseek-v4-pro");
    await waitFor(() => expect(screen.getByText("1 unsaved")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Undo the change to the builder role" }));
    expect(roleRow("builder")[1]).toBe("= default");
    // the default's own model again, its own variant: nothing to save
    await search("default", "Choose the default model");
    chooseModel("deepseek/deepseek-flash");
    expect(within(screen.getByRole("radiogroup", { name: "Variant" })).getByRole("radio", { name: "max" })).toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "Choose" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: /Choose/ })).not.toBeInTheDocument());
    expect(screen.queryByText(/unsaved/)).not.toBeInTheDocument();
  });
});

describe("Settings: models, the search", () => {
  it("searches the harness's catalog, filters its answer, and stages a model's variant, saved with its plan", async () => {
    const { writes, count, asked } = box(reads());
    renderView(<SettingsModelsPage />, "/settings/models");
    const panel = await search("builder", "Choose a model for the builder role");
    expect(count("catalog.models")).toBe(1);
    expect(within(panel).getByText("5 models")).toBeInTheDocument();
    expect(listed()).toEqual(["deepseek/deepseek-flash", "deepseek/deepseek-v4-pro", "bedrock/claude-x", "groq/allam-2-7b", "groq/openai/gpt-oss-20b"]);
    const field = within(panel).getByRole("searchbox", { name: "Search the models" });
    // the harness searches: the typed text is its query, asked after a pause
    fireEvent.change(field, { target: { value: "gp" } });
    fireEvent.change(field, { target: { value: "GPT" } });
    await waitFor(() => expect(listed()).toEqual(["groq/openai/gpt-oss-20b"]));
    expect(asked.filter((path) => path === "/api/ops/catalog.models")).toHaveLength(2);
    expect(within(models()).getByText("no key")).toBeInTheDocument();
    expect(within(models()).getByText("aliases: oss-small")).toBeInTheDocument();
    fireEvent.change(field, { target: { value: "zzz" } });
    expect(await within(panel).findByText("No model matches.")).toBeInTheDocument();
    fireEvent.change(field, { target: { value: "" } });
    await waitFor(() => expect(listed()).toHaveLength(5));
    fireEvent.click(within(panel).getByRole("checkbox", { name: "Uses tools" }));
    expect(listed()).toEqual(["deepseek/deepseek-flash", "deepseek/deepseek-v4-pro", "groq/openai/gpt-oss-20b"]);
    fireEvent.change(within(panel).getByRole("combobox", { name: "Price per million input tokens" }), { target: { value: "0.5" } });
    expect(listed()).toEqual(["deepseek/deepseek-flash", "groq/openai/gpt-oss-20b"]);
    fireEvent.click(within(panel).getByRole("checkbox", { name: "Key on the box" }));
    expect(listed()).toEqual(["deepseek/deepseek-flash"]);
    expect(within(models()).getByText("current")).toBeInTheDocument();
    chooseModel("deepseek/deepseek-flash");

    // the variants, "No variant" first, the row's current one chosen
    const variants = within(panel).getByRole("radiogroup", { name: "Variant" });
    expect(within(variants).getAllByRole("radio").map((radio) => radio.getAttribute("aria-labelledby") && document.getElementById(radio.getAttribute("aria-labelledby")!)?.textContent)).toEqual([
      "No variant",
      "none",
      "low",
      "high",
      "max",
    ]);
    expect(within(variants).getByRole("radio", { name: "max" })).toHaveFocus();
    fireEvent.click(within(variants).getByRole("radio", { name: "high" }));
    fireEvent.click(within(panel).getByRole("button", { name: "Choose" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: /Choose/ })).not.toBeInTheDocument());
    expect(roleRow("builder").slice(1, 5)).toEqual(["●unsaved:deepseek/deepseek-flash", "high", "0.15/0.6", "sealed"]);
    expect(screen.getByText("1 unsaved")).toBeInTheDocument();
    expect(writes()).toEqual([]);

    const dialog = await reviewReady("Save 1 change");
    expect(within(dialog).getByLabelText("The configuration's differences")).toHaveTextContent(/\+ "max_fix_loops": 3,/);
    expect(writes()).toEqual([{ name: "model.set", body: { target: "role", role: "builder", ref: "deepseek/deepseek-flash#high", step: "plan" } }]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Save 1 change" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(writes()[1]).toEqual({ name: "model.set", body: { target: "role", role: "builder", ref: "deepseek/deepseek-flash#high", step: "apply", digest: DIGEST } });
    expect(writes()).toHaveLength(2);
    expect(screen.getByText("The builder role is now deepseek/deepseek-flash#high.")).toBeInTheDocument();
    expect(screen.queryByText(/unsaved/)).not.toBeInTheDocument();
    await waitFor(() => expect(count("model.show")).toBe(2));
  });

  it("says the first catalog read takes a while, and when the catalog cannot be read", async () => {
    let answer: (response: Response) => void = () => undefined;
    box(reads({ "catalog.models": () => new Promise<Response>((resolve) => (answer = resolve)) as unknown as Response }));
    renderView(<SettingsModelsPage />, "/settings/models");
    await screen.findByRole("grid", { name: "Roles" });
    fireEvent.click(within(roles()).getAllByRole("row")[1]!.querySelector("td")!);
    expect(await screen.findByText(/Reading the harness's model catalog… The first read after a harness update takes a few seconds\./)).toBeInTheDocument();
    answer(refused(502, "the harness did not answer"));
    expect(await screen.findByText("Could not read the model catalog")).toBeInTheDocument();
    expect(screen.getByText("the harness did not answer")).toBeInTheDocument();
  });

  it("says more models match than one answer holds", async () => {
    const more = (body: Record<string, unknown>): OpModelCatalog => ({ ...catalogAnswer(body), next: "50" });
    box(reads({ "catalog.models": (body) => done(more(body)) }));
    renderView(<SettingsModelsPage />, "/settings/models");
    const panel = await search("triage", "Choose a model for the triage role");
    expect(within(panel).getByText("5 models · more models match. Type to narrow the list.")).toBeInTheDocument();
  });

  it("stages nothing for a provider that needs more than one key, and goes back to the models", async () => {
    box(reads());
    renderView(<SettingsModelsPage />, "/settings/models");
    const panel = await search("lead", "Choose a model for the lead role");
    chooseModel("bedrock/claude-x");
    expect(within(panel).getByText("abox cannot run bedrock with one key")).toBeInTheDocument();
    expect(screen.queryByLabelText(/API key/)).not.toBeInTheDocument();
    fireEvent.click(within(panel).getByRole("button", { name: "Back" }));
    expect(within(panel).getByRole("grid", { name: "Models" })).toBeInTheDocument();
    expect(screen.queryByText(/unsaved/)).not.toBeInTheDocument();
  });
});

describe("Settings: models, review and save", () => {
  it("asks for the key of a provider the box has none of, and seals it before setting the model", async () => {
    const secret = "gsk_1";
    const { writes } = box(reads({ "provider.login": () => done({ sealed: true, applied: true, restarted: [] }) }));
    renderView(<SettingsModelsPage />, "/settings/models");
    await search("default", "Choose the default model");
    chooseModel("groq/openai/gpt-oss-20b");
    await waitFor(() => expect(roleRow("default")[4]).toBe("no key"));
    const dialog = await reviewReady("Save 1 change");
    expect(within(dialog).getByText("The box has no key for groq")).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("groq API key"), { target: { value: secret } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save 1 change" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    // the reviewed plan was made before the key was sealed: the change is planned again after it
    expect(writes()).toEqual([
      { name: "model.set", body: { target: "default", ref: "groq/openai/gpt-oss-20b", step: "plan" } },
      { name: "provider.login", body: { id: "groq", key: secret, test: true } },
      { name: "model.set", body: { target: "default", ref: "groq/openai/gpt-oss-20b", step: "plan" } },
      { name: "model.set", body: { target: "default", ref: "groq/openai/gpt-oss-20b", step: "apply", digest: DIGEST } },
    ]);
    expect(screen.getByText("The default model is now groq/openai/gpt-oss-20b.")).toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain(secret);
  });

  it("does not set the model when its provider's key is refused, and keeps the change", async () => {
    const { writes } = box(reads({ "provider.login": () => refused(400, "groq refused the key (401): it was not sealed") }));
    renderView(<SettingsModelsPage />, "/settings/models");
    await search("default", "Choose the default model");
    chooseModel("groq/allam-2-7b");
    fireEvent.click(screen.getByRole("radio", { name: "high" }));
    fireEvent.click(screen.getByRole("button", { name: "Choose" }));
    const dialog = await reviewReady("Save 1 change");
    expect(within(dialog).getByText(/reports no tool use/)).toBeInTheDocument();
    expect(within(dialog).getByText(/has no price/)).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("groq API key"), { target: { value: "gsk_bad" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save 1 change" }));
    expect(await within(dialog).findByText("Groq refused the key (401): it was not sealed.")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("groq API key")).toHaveValue("");
    expect(within(dialog).getByText("not saved")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Try again" })).toBeEnabled();
    expect(writes().map((op) => `${op.name} ${String(op.body["step"] ?? "")}`.trim())).toEqual(["model.set plan", "provider.login"]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(roleRow("default")[1]).toContain("groq/allam-2-7b");
    expect(roleRow("default")[2]).toBe("high");
    expect(screen.getByText("1 unsaved")).toBeInTheDocument();
  });

  it("offers a fresh link instead of a key field when the session is too old, asking nothing of the box", async () => {
    const { writes } = box(reads(), STALE);
    renderView(<SettingsModelsPage />, "/settings/models");
    await search("default", "Choose the default model");
    chooseModel("groq/openai/gpt-oss-20b");
    await waitFor(() => expect(screen.getByText("1 unsaved")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Review and save" }));
    expect(await screen.findByRole("dialog", { name: "This needs a fresh login link" })).toBeInTheDocument();
    expect(screen.getByText(/Adding groq's key: this needs a login of the last 10 minutes/)).toBeInTheDocument();
    expect(screen.queryByLabelText("groq API key")).not.toBeInTheDocument();
    expect(writes()).toEqual([]);
  });

  it("clears a role's model: the role uses the default again", async () => {
    const { writes, count } = box(reads());
    renderView(<SettingsModelsPage />, "/settings/models");
    await screen.findByRole("grid", { name: "Roles" });
    fireEvent.click(screen.getByRole("button", { name: "Clear the reviewer role" }));
    expect(roleRow("reviewer")[1]).toContain("= default");
    const dialog = await reviewReady("Save 1 change");
    fireEvent.click(within(dialog).getByRole("button", { name: "Save 1 change" }));
    expect(await screen.findByText("The reviewer role uses the default model again.")).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "model.set", body: { target: "role", role: "reviewer", clear: true, step: "plan" } },
      { name: "model.set", body: { target: "role", role: "reviewer", clear: true, step: "apply", digest: DIGEST } },
    ]);
    await waitFor(() => expect(count("model.show")).toBe(2));
  });

  it("writes the changes in the page's order, plans again after a write, stops at a failure and goes on from it", async () => {
    let leadApplies = 0;
    const { writes } = box(
      reads({
        "model.set": (body) => {
          if (body["step"] === "plan") return done(planned());
          if (body["role"] === "lead" && ++leadApplies === 1) return refused(400, "the harness refused the model");
          return done(setResult(body));
        },
      }),
    );
    renderView(<SettingsModelsPage />, "/settings/models");
    fireEvent.click(await screen.findByRole("button", { name: "Clear the reviewer role" }));
    await search("lead", "Choose a model for the lead role");
    chooseModel("deepseek/deepseek-v4-pro");
    await search("small", "Choose the small model");
    chooseModel("deepseek/deepseek-v4-pro");
    await waitFor(() => expect(screen.getByText("3 unsaved")).toBeInTheDocument());
    const dialog = await reviewReady("Save 3 changes");
    fireEvent.click(within(dialog).getByRole("button", { name: "Save 3 changes" }));
    expect(await within(dialog).findByText("The harness refused the model.")).toBeInTheDocument();
    const marks = () => changes(dialog).map((item) => within(item).queryByText(/saved$/)?.textContent ?? "");
    expect(marks()).toEqual(["saved", "not saved", ""]);
    const steps = () => writes().map((op) => `${String(op.body["role"] ?? op.body["target"])} ${String(op.body["step"])}${op.body["digest"] !== undefined ? " digest" : ""}`);
    expect(steps()).toEqual(["small plan", "lead plan", "reviewer plan", "small apply digest", "lead plan", "lead apply digest"]);
    expect(screen.getByText("2 unsaved")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    // lead's new plan still stands (the box wrote nothing since); reviewer's is made again after lead's write
    expect(steps().slice(6)).toEqual(["lead apply digest", "reviewer plan", "reviewer apply digest"]);
    expect(screen.getByText("The small model is now deepseek/deepseek-v4-pro.")).toBeInTheDocument();
    expect(screen.getByText("The lead role is now deepseek/deepseek-v4-pro.")).toBeInTheDocument();
    expect(screen.getByText("The reviewer role uses the default model again.")).toBeInTheDocument();
    expect(screen.queryByText(/unsaved/)).not.toBeInTheDocument();
  });

  it("shows the plan as it is now when the configuration changed under it, and applies that one when asked again", async () => {
    let applies = 0;
    const now = plan({ diff: ['+  "max_fix_loops": 4,'], digest: DIGEST2 });
    const { writes } = box(
      reads({
        "model.set": (body) =>
          body["step"] === "plan"
            ? done(planned())
            : ++applies === 1
              ? refused(409, "the configuration changed since its plan. Plan it again", { plan: now, digest: DIGEST2 })
              : done(setResult(body)),
      }),
    );
    renderView(<SettingsModelsPage />, "/settings/models");
    fireEvent.click(await screen.findByRole("button", { name: "Clear the reviewer role" }));
    const dialog = await reviewReady("Save 1 change");
    fireEvent.click(within(dialog).getByRole("button", { name: "Save 1 change" }));
    expect(await within(dialog).findByText(/The configuration changed after the earlier plan was made\. This is the new plan\./)).toBeInTheDocument();
    expect(within(dialog).getByText("plan changed")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("The configuration's differences")).toHaveTextContent(/\+ "max_fix_loops": 4,/);
    fireEvent.click(within(dialog).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(writes().at(-1)?.body).toEqual({ target: "role", role: "reviewer", clear: true, step: "apply", digest: DIGEST2 });
  });

  it("says when a saved model's provider has no key, or the box's configuration was not applied", async () => {
    box(
      reads({
        "model.set": (body) =>
          body["step"] === "plan" ? done(planned()) : done({ ...setResult(body), ...(body["target"] === "small" ? { applied: false } : { key_sealed: false }) }),
      }),
    );
    renderView(<SettingsModelsPage />, "/settings/models");
    await search("small", "Choose the small model");
    chooseModel("deepseek/deepseek-v4-pro");
    await search("triage", "Choose a model for the triage role");
    chooseModel("deepseek/deepseek-v4-pro");
    const dialog = await reviewReady("Save 2 changes");
    fireEvent.click(within(dialog).getByRole("button", { name: "Save 2 changes" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The small model is now deepseek/deepseek-v4-pro, but the box's configuration was not applied. Run sudo abox config sync on the box.");
    expect(alert).toHaveTextContent("The triage role is now deepseek/deepseek-v4-pro, but its provider has no key yet. Add the key under Providers.");
  });
});

describe("Settings: models, the harness", () => {
  it("names the harness runs that name none use, and offers to choose another installed one", async () => {
    box(reads());
    renderView(<SettingsModelsPage />, "/settings/models");
    const list = await screen.findByRole("list", { name: "The harnesses" });
    expect(screen.getByRole("heading", { name: "Harness" }).closest("section")).toHaveTextContent("Runs that name no harness use OpenCode (opencode). Your own sessions use the one you open.");
    const rows = within(list).getAllByRole("listitem");
    expect(rows.map((li) => li.textContent)).toEqual([
      "OpenCode (opencode)runs that name none",
      "Claude (claude-code)No model, so it runs nothing. Choose its default model above.Use for runs",
    ]);
    expect(within(list).getByRole("button", { name: "Use for runs: Claude (claude-code)" })).toBeEnabled();
  });

  it("names the ext add of a harness the box does not hold, offering nothing else", async () => {
    box(reads({ "harness.show": () => done(harnesses({ installed: false })) }));
    renderView(<SettingsModelsPage />, "/settings/models");
    const list = await screen.findByRole("list", { name: "The harnesses" });
    expect(within(list).queryByRole("button", { name: /^Use for runs: / })).not.toBeInTheDocument();
    expect(list).toHaveTextContent("Not installed. Run sudo abox ext add claude-code on the box.");
  });

  it("chooses an installed harness for runs that name none through its plan, and says so", async () => {
    const { writes, count } = box(reads({ "harness.default": (body) => (body["step"] === "plan" ? done(planned()) : done(applied({ restarted: [] }))) }));
    renderView(<SettingsModelsPage />, "/settings/models");
    fireEvent.click(await screen.findByRole("button", { name: "Use for runs: Claude (claude-code)" }));
    const dialog = await screen.findByRole("dialog", { name: "Use Claude (claude-code) for runs that name no harness?" });
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "Use for runs" })).toBeEnabled());
    expect(within(dialog).getByText("Runs that name no harness use it from now on. The other harnesses stay installed.")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Use for runs" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(writes()).toEqual([
      { name: "harness.default", body: { id: "claude-code", step: "plan" } },
      { name: "harness.default", body: { id: "claude-code", step: "apply", digest: DIGEST } },
    ]);
    expect(screen.getByText("Runs that name no harness now use Claude (claude-code).")).toBeInTheDocument();
    // the page reads the harnesses and the models again: the models are the new default's
    await waitFor(() => expect(count("harness.show")).toBe(2));
    await waitFor(() => expect(count("model.show")).toBe(2));
  });
});

describe("Settings: models, per harness", () => {
  const claude = { ...MODELS, models: [], has_default: false, harness: "Claude", harness_id: "claude-code", default: false };
  const perHarness = (body: Record<string, unknown>) => done(body["harness"] === "claude-code" ? claude : { ...MODELS, harness: "OpenCode", harness_id: "opencode", default: true });

  it("switches to another harness: its models, its catalog and its saves name it", async () => {
    const { writes, bodies } = box(reads({ "model.show": perHarness }));
    renderView(<SettingsModelsPage />, "/settings/models");
    const group = await screen.findByRole("radiogroup", { name: "The models of" });
    expect(within(group).getByRole("radio", { name: "OpenCode (opencode)" })).toBeChecked();
    expect(bodies("model.show")).toEqual([{}]);
    fireEvent.click(within(group).getByRole("radio", { name: "Claude (claude-code)" }));
    expect(await screen.findByText("Claude has no default model")).toBeInTheDocument();
    expect(screen.getByText("It runs nothing until it has one. Choose it below.")).toBeInTheDocument();
    expect(screen.queryByText("The box has no default model")).not.toBeInTheDocument();
    expect(bodies("model.show")).toEqual([{}, { harness: "claude-code" }]);
    expect(screen.getByRole("heading", { name: /Models/ })).toHaveTextContent("Claude");

    await search("default", "Choose the default model");
    expect(bodies("catalog.models")).toEqual([{ query: "", limit: 50, harness: "claude-code" }]);
    chooseModel("deepseek/deepseek-v4-pro");
    await waitFor(() => expect(screen.queryByRole("region", { name: /Choose/ })).not.toBeInTheDocument());
    // with a change staged, the switch waits for it to be saved or discarded
    expect(within(group).getByRole("radio", { name: "OpenCode (opencode)" })).toBeDisabled();
    expect(screen.getByText("Save or discard the changes to see another harness's models.")).toBeInTheDocument();

    const dialog = await reviewReady("Save 1 change");
    fireEvent.click(within(dialog).getByRole("button", { name: "Save 1 change" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(writes()).toEqual([
      { name: "model.set", body: { harness: "claude-code", target: "default", ref: "deepseek/deepseek-v4-pro", step: "plan" } },
      { name: "model.set", body: { harness: "claude-code", target: "default", ref: "deepseek/deepseek-v4-pro", step: "apply", digest: DIGEST } },
    ]);
    await waitFor(() => expect(within(group).getByRole("radio", { name: "OpenCode (opencode)" })).toBeEnabled());
    fireEvent.click(within(group).getByRole("radio", { name: "OpenCode (opencode)" }));
    await waitFor(() => expect(screen.getByRole("heading", { name: /Models/ })).toHaveTextContent("OpenCode"));
  });

  it("offers no switch with one harness installed", async () => {
    box(reads({ "harness.show": () => done(harnesses({ installed: false })) }));
    renderView(<SettingsModelsPage />, "/settings/models");
    await screen.findByRole("list", { name: "The harnesses" });
    await screen.findByRole("grid", { name: "Roles" });
    expect(screen.queryByRole("radiogroup", { name: "The models of" })).not.toBeInTheDocument();
  });

  it("lists a harness with a model as one that can be chosen for runs that name none", async () => {
    box(reads({ "harness.show": () => done(harnesses({ claude: "anthropic/claude-sonnet-5-5" })) }));
    renderView(<SettingsModelsPage />, "/settings/models");
    const list = await screen.findByRole("list", { name: "The harnesses" });
    expect(within(list).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["OpenCode (opencode)runs that name none", "Claude (claude-code)Use for runs"]);
  });
});
