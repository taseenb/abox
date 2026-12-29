import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpConfigDeployed } from "@api/types";
import DEPLOYED_JSON from "@golden/ops/config-deployed.json";

import { renderView } from "@/test-render";
import { CONFIG, CONFIG_TEXT, DIGEST, NOTICE, planOp, READS } from "@/test-config";
import { clickIn, dialogReady, done, opsBox, refused, STALE } from "@/test-ops";

import { ConfigEditorPage } from "./config-editor";

const DEPLOYED = DEPLOYED_JSON as OpConfigDeployed;

describe("Configuration: the editor", () => {
  it("validates the text as it is typed, shows the problems by path, then plans and applies it against the digest it was read at", async () => {
    const broken = CONFIG_TEXT.replace(/"limits": \{[^}]*\}/, '"limits": 3');
    expect(broken).not.toBe(CONFIG_TEXT);
    const fixed = CONFIG_TEXT.replace('"max_fix_loops": 2', '"max_fix_loops": 3');
    const { writes, sent } = opsBox(
      {
        "config.read": () => done(CONFIG),
        "config.validate": (body) =>
          done(body["text"] === broken ? { valid: false, problems: [{ path: "limits", message: "must be an object" }], rendered: false } : { valid: true, problems: [], rendered: true }),
        "config.replace": planOp(),
      },
      READS,
    );
    renderView(<ConfigEditorPage />, "/config/editor");
    const area = await screen.findByRole("textbox", { name: "The configuration file" });
    expect(area).toHaveValue(CONFIG_TEXT);
    const apply = screen.getByRole("button", { name: "Plan and apply" });
    expect(apply).toBeDisabled();

    fireEvent.change(area, { target: { value: broken } });
    expect(await screen.findByText("The configuration is not valid")).toBeInTheDocument();
    expect(screen.getByText("limits", { selector: "code" })).toBeInTheDocument();
    expect(apply).toBeDisabled();

    fireEvent.change(area, { target: { value: fixed } });
    expect(await screen.findByText("Valid. The harness configuration it renders also passes its schema.")).toBeInTheDocument();
    expect(sent.filter((op) => op.name === "config.validate").map((op) => op.body["text"])).toEqual([broken, fixed]);

    fireEvent.click(apply);
    const dialog = await dialogReady("Apply this configuration?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(`The configuration is applied. ${NOTICE}`)).toBeInTheDocument();
    expect(writes()).toEqual([
      { name: "config.replace", body: { text: fixed, base: CONFIG.digest, step: "plan" } },
      { name: "config.replace", body: { text: fixed, base: CONFIG.digest, step: "apply", digest: DIGEST } },
    ]);
  });

  it("asks at the first edit whether the login is fresh: a stale one gets the fresh link once, before more is typed", async () => {
    const { writes, sent } = opsBox({ "config.read": () => done(CONFIG), "config.validate": () => done({ valid: true, problems: [], rendered: true }) }, READS, STALE);
    renderView(<ConfigEditorPage />, "/config/editor");
    const area = await screen.findByRole("textbox", { name: "The configuration file" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    fireEvent.change(area, { target: { value: `${CONFIG_TEXT} ` } });
    const fresh = await screen.findByRole("dialog", { name: /This needs a fresh login link/ });
    expect(fresh).toHaveTextContent("Applying an edit: this needs a login of the last 10 minutes. A new link reloads the page, so log in again before you edit.");
    fireEvent.click(within(fresh).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(area).toHaveValue(`${CONFIG_TEXT} `);
    fireEvent.change(area, { target: { value: `${CONFIG_TEXT}  ` } });
    await screen.findByText(/^Valid/);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(writes()).toEqual([]);
    expect(sent.filter((op) => op.name !== "config.validate").every((op) => READS.includes(op.name))).toBe(true);
  });

  it("asks nothing more at the first edit when the login is fresh", async () => {
    opsBox({ "config.read": () => done(CONFIG), "config.validate": () => done({ valid: true, problems: [], rendered: true }) }, READS);
    renderView(<ConfigEditorPage />, "/config/editor");
    const area = await screen.findByRole("textbox", { name: "The configuration file" });
    fireEvent.change(area, { target: { value: `${CONFIG_TEXT} ` } });
    await screen.findByText(/^Valid/);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("shows the deployed configuration beside yours: how they differ, its text read-only, read again after an apply", async () => {
    let applied = false;
    const { count } = opsBox(
      {
        "config.read": () => done(CONFIG),
        "config.deployed": () => done(applied ? { ...DEPLOYED, state: "identical", diff: [] } : DEPLOYED),
        "config.validate": () => done({ valid: true, problems: [], rendered: true }),
        "config.replace": (body) => {
          if (body["step"] === "apply") applied = true;
          return planOp()(body);
        },
      },
      READS,
    );
    renderView(<ConfigEditorPage />, "/config/editor");
    expect(await screen.findByText("changed, not applied yet")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Yours" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("tab", { name: "Deployed" }));
    expect(screen.getByRole("tab", { name: "Deployed" })).toHaveAttribute("aria-selected", "true");
    const text = screen.getByRole("textbox", { name: "The deployed configuration" });
    expect(text).toHaveValue(DEPLOYED.text);
    expect(text).toHaveAttribute("readonly");
    expect(screen.queryByRole("textbox", { name: "The configuration file" })).not.toBeInTheDocument();
    expect(screen.getByText("/etc/abox/config.json")).toBeInTheDocument();
    const diff = screen.getByLabelText("What applying your file changes");
    expect(within(diff).getByText(/^-\s+"max_fix_loops": 2$/)).toBeInTheDocument();
    expect(within(diff).getByText(/^\+\s+"max_fix_loops": 3$/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Yours" }));
    const area = screen.getByRole("textbox", { name: "The configuration file" });
    fireEvent.change(area, { target: { value: CONFIG_TEXT.replace('"max_fix_loops": 2', '"max_fix_loops": 3') } });
    fireEvent.click(await screen.findByRole("button", { name: "Plan and apply" }));
    const dialog = await dialogReady("Apply this configuration?", "Apply");
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(await screen.findByText("identical")).toBeInTheDocument();
    expect(count("config.deployed")).toBeGreaterThanOrEqual(2);
  });

  it("says a box never applied, and why the deployed configuration cannot be shown", async () => {
    opsBox({ "config.read": () => done(CONFIG), "config.deployed": () => done({ text: "", digest: "", file: "/etc/abox/config.json", mtime: "", state: "new", diff: [] }) }, READS);
    const first = renderView(<ConfigEditorPage />, "/config/editor");
    expect(await screen.findByText("not applied yet")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Deployed" }));
    expect(screen.getByText(/The box runs no configuration yet/)).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "The deployed configuration" })).not.toBeInTheDocument();
    first.unmount();

    const tooLong = "/etc/abox/config.json is longer than 524288 bytes: sudo abox config show --deployed prints it";
    opsBox({ "config.read": () => done(CONFIG), "config.deployed": () => refused(409, tooLong) }, READS);
    renderView(<ConfigEditorPage />, "/config/editor");
    fireEvent.click(await screen.findByRole("tab", { name: "Deployed" }));
    expect(await screen.findByText("Could not read the deployed configuration")).toBeInTheDocument();
    expect(screen.getByText(new RegExp(tooLong.replace(/\./g, "\\.")))).toBeInTheDocument();
  });

  it("says in an empty state that there is no backup yet", async () => {
    opsBox({ "config.read": () => done(CONFIG), "config.backups": () => done([]) }, READS);
    renderView(<ConfigEditorPage />, "/config/editor");
    fireEvent.click(await screen.findByRole("button", { name: "Show the backups" }));
    expect((await screen.findByText("No backups yet")).closest(".border-dashed")).not.toBeNull();
  });

  it("restores a backup through its plan", async () => {
    const stamp = "20261117T090000.000Z";
    const { writes } = opsBox(
      { "config.read": () => done(CONFIG), "config.backups": () => done([{ stamp, bytes: 210, digest: "a".repeat(64) }]), "config.restore": planOp() },
      READS,
    );
    renderView(<ConfigEditorPage />, "/config/editor");
    fireEvent.click(await screen.findByRole("button", { name: "Show the backups" }));
    await clickIn("Backups", "210 B", "Restore");
    const dialog = await dialogReady(/^Restore the backup of/, "Restore");
    fireEvent.click(within(dialog).getByRole("button", { name: "Restore" }));
    expect(await screen.findByText(`The backup is restored. ${NOTICE}`)).toBeInTheDocument();
    expect(writes().map((op) => op.body)).toEqual([
      { stamp, step: "plan" },
      { stamp, step: "apply", digest: DIGEST },
    ]);
  });
});
