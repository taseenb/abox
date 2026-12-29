import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { BoxInfoContext, NO_BOX, type BoxContext } from "@/lib/box";
import { RouterProvider } from "@/lib/router";

import { ConfigBoxesPage } from "./config-boxes";

const TOKEN = "t".repeat(43);
const BOXES: BoxContext = {
  box: "my-box",
  boxes: ["attic", "my-box", "vm"].map((name, n) => ({ name, port: 49381 + n })),
  switch: { port: 50123, token: TOKEN },
  seen: 1798223000,
  off: ["attic"],
  kept: ["attic", "lab", "my-box"],
};
const show = (context: BoxContext) =>
  render(
    <RouterProvider>
      <BoxInfoContext.Provider value={{ ...context, name: context.box }}>
        <ConfigBoxesPage />
      </BoxInfoContext.Provider>
    </RouterProvider>,
  );
const href = (name: string) => screen.getByRole("link", { name }).getAttribute("href");

describe("Configuration › Boxes", () => {
  it("lists the boxes with their states, and links each action to the client's service, which asks first", () => {
    show(BOXES);
    const rows = within(screen.getByRole("list", { name: "Your boxes" })).getAllByRole("listitem");
    expect(rows.map((row) => /connected|disconnected/.exec(row.textContent)?.[0])).toEqual(["connected", "connected", "disconnected"]);
    expect(href("Check again")).toBe(`http://127.0.0.1:50123/boxes/${TOKEN}/my-box`);
    expect(href("Remove attic")).toBe(`http://127.0.0.1:50123/remove/${TOKEN}/my-box/attic`);
    expect(href("Delete the data kept for attic")).toBe(`http://127.0.0.1:50123/purge/${TOKEN}/my-box/attic`);
    // this page's own box stays in the list, and a box with no data has none to delete
    expect(screen.queryByRole("link", { name: "Remove my-box" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Delete the data kept for vm" })).not.toBeInTheDocument();
  });

  it("offers the data of a box that is no longer in the list", () => {
    show(BOXES);
    const left = screen.getByRole("list", { name: "Data of boxes no longer in the list" });
    expect(within(left).getAllByRole("listitem")).toHaveLength(1);
    expect(href("Delete the data kept for lab")).toBe(`http://127.0.0.1:50123/purge/${TOKEN}/my-box/lab`);
  });

  it("names the commands where the service does not run", () => {
    show({ ...BOXES, switch: null });
    expect(screen.getByText("abox remove NAME")).toBeInTheDocument();
    expect(screen.getByText("abox purge NAME")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Remove|Delete|Check/ })).not.toBeInTheDocument();
  });

  it("says so when the page does not know the boxes", () => {
    show(NO_BOX);
    expect(screen.getByText("This page does not know your boxes")).toBeInTheDocument();
  });
});
