import { screen } from "@testing-library/react";
import { createElement } from "react";
import { describe, expect, it } from "vitest";

import type { OpConfigSyncState } from "@api/types";

import { renderView } from "@/test-render";
import { CONFIG } from "@/test-config";
import { done, opsBox } from "@/test-ops";
import { ConfigEditorPage } from "@/views/config-editor";

import { syncNote } from "./config";

const SYNCED: OpConfigSyncState = {
  digest: "d2",
  files: { "config.json": "b", "prompts/run/build.md": "c" },
  synced: { "config.json": "a", "prompts/run/build.md": "c" },
  changed: ["config.json"],
};

describe("the configuration's sync state", () => {
  it("says what changed on the box since the last sync, nothing before the first or when nothing did", () => {
    expect(syncNote(SYNCED)).toBe("Changed on the box since the last sync: config.json. Run abox config sync on your computer to bring the changes to your copy.");
    expect(syncNote({ ...SYNCED, synced: null, changed: [] })).toBeNull();
    expect(syncNote({ ...SYNCED, changed: [] })).toBeNull();
    expect(syncNote({ ...SYNCED, changed: ["a", "b", "c", "d", "e"] })).toContain("a, b, c and 2 more");
  });

  it("shows it on the configuration editor, from config.state, and writes nothing", async () => {
    const box = opsBox({ "config.read": () => done(CONFIG), "config.state": () => done(SYNCED) }, ["config.read", "config.state", "config.deployed"]);
    renderView(createElement(ConfigEditorPage), "/config/editor");
    expect(await screen.findByText(/Changed on the box since the last sync: config\.json/)).toBeTruthy();
    expect(box.writes()).toEqual([]);
  });
});
