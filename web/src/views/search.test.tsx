import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { SearchHit } from "@api/types";

import { fakeApi, json } from "@/test-server";
import { askedFor, renderView } from "@/test-render";

import { SearchPage } from "./search";

const hit = (patch: Partial<SearchHit> = {}): SearchHit => ({
  run_id: "run-1",
  ts: "2026-11-10T10:00:20Z",
  session: "ses_lead",
  kind: "tool",
  name: "shell",
  n: 12,
  snippet: "npm test failed with exit 1",
  ...patch,
});

describe("SearchPage", () => {
  it("asks nothing and explains what is searched when there are no words", async () => {
    const asked = fakeApi({});
    renderView(<SearchPage />, "/search");
    expect(await screen.findByText("Search what the agents did")).toBeInTheDocument();
    expect(screen.getByText(/cut to 500/)).toBeInTheDocument();
    expect(await screen.findByText(/100 records are searchable/)).toBeInTheDocument();
    expect(askedFor(asked.urls, "/api/search")).toHaveLength(0);
  });

  it("shows each hit with its run, kind, tool, record number, the snippet with the words marked, and a link to the record", async () => {
    const asked = fakeApi({ "/api/search": () => json(200, { hits: [hit(), hit({ run_id: "run 2/x", n: 3, kind: "user", name: null, snippet: "Please FAILED tests" })], next: null }) });
    renderView(<SearchPage />, "/search?q=failed&repo=acme%2Fapi&kind=tool");
    const list = await screen.findByRole("list", { name: "Search results" });
    const rows = within(list).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    expect(within(rows[0] as HTMLElement).getByRole("link")).toHaveAttribute("href", "/runs/run-1?n=12");
    expect(within(rows[1] as HTMLElement).getByRole("link")).toHaveAttribute("href", "/runs/run%202%2Fx?n=3");
    expect(rows[0]).toHaveTextContent("record 12");
    expect(within(rows[0] as HTMLElement).getByText("failed", { selector: "mark" })).toBeInTheDocument();
    expect(within(rows[1] as HTMLElement).getByText("FAILED", { selector: "mark" })).toBeInTheDocument(); // the case of the text is kept
    expect(Object.fromEntries((askedFor(asked.urls, "/api/search")[0] as URL).searchParams)).toEqual({ q: "failed", repo: "acme/api", kind: "tool", limit: "50" });
    expect(screen.getByLabelText("Words")).toHaveValue("failed");
    expect(screen.getByLabelText("Kind")).toHaveValue("tool");
  });

  it("writes the words to the URL when the form is submitted", async () => {
    fakeApi({ "/api/search": () => json(200, { hits: [], next: null }) });
    renderView(<SearchPage />, "/search");
    await screen.findByText("Search what the agents did");
    fireEvent.change(screen.getByLabelText("Words"), { target: { value: "  auth & more " } });
    fireEvent.change(screen.getByLabelText("Repository"), { target: { value: "acme/web" } });
    expect(window.location.search).toBe("");
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    expect(window.location.search).toBe("?q=auth+%26+more&repo=acme%2Fweb");
  });

  it("keeps the words when the kind changes", async () => {
    fakeApi({ "/api/search": () => json(200, { hits: [hit()], next: null }) });
    renderView(<SearchPage />, "/search?q=failed");
    await screen.findByRole("list", { name: "Search results" });
    fireEvent.change(screen.getByLabelText("Kind"), { target: { value: "user" } });
    expect(window.location.search).toBe("?q=failed&kind=user");
  });

  it("a kind chosen from the list replaces the history entry, a submitted search adds one", async () => {
    fakeApi({ "/api/search": () => json(200, { hits: [hit()], next: null }) });
    renderView(<SearchPage />, "/search?q=failed");
    await screen.findByRole("list", { name: "Search results" });
    const push = vi.spyOn(window.history, "pushState");
    fireEvent.change(screen.getByLabelText("Kind"), { target: { value: "user" } });
    fireEvent.change(screen.getByLabelText("Kind"), { target: { value: "tool" } });
    expect(push).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("Words"), { target: { value: "other" } });
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    expect(push).toHaveBeenCalledTimes(1);
    push.mockRestore();
  });

  it("loads more by cursor and says the order", async () => {
    const asked = fakeApi({
      "/api/search": (url) =>
        url.searchParams.get("cursor") === null ? json(200, { hits: [hit()], next: "c" }) : json(200, { hits: [hit({ run_id: "run-9", n: 1 })], next: null }),
    });
    renderView(<SearchPage />, "/search?q=failed");
    await screen.findByRole("list", { name: "Search results" });
    expect(screen.getByText("1 result so far, newest first")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(() => expect(screen.getAllByRole("listitem")).toHaveLength(2));
    expect(askedFor(asked.urls, "/api/search").map((url) => url.searchParams.get("cursor"))).toEqual([null, "c"]);
    expect(screen.getByText("2 results, newest first")).toBeInTheDocument();
  });

  it("says nothing was found, and how the search matches", async () => {
    fakeApi({ "/api/search": () => json(200, { hits: [], next: null }) });
    renderView(<SearchPage />, "/search?q=zzzz");
    expect(await screen.findByText(/Nothing found for/)).toBeInTheDocument();
    expect(screen.getByText(/searched as a phrase/)).toBeInTheDocument();
  });

  it("shows the server's message for a refused search", async () => {
    fakeApi({ "/api/search": () => json(400, { error: "q is too long" }) });
    renderView(<SearchPage />, "/search?q=x");
    expect(await screen.findByText("Could not search")).toBeInTheDocument();
    expect(screen.getByText("q is too long")).toBeInTheDocument();
  });

  it("renders a hostile snippet as text", async () => {
    fakeApi({ "/api/search": () => json(200, { hits: [hit({ snippet: "<script>alert(1)</script> failed" })], next: null }) });
    const { container } = renderView(<SearchPage />, "/search?q=failed");
    expect(await screen.findByText(/<script>alert\(1\)<\/script>/)).toBeInTheDocument();
    expect(container.querySelector("script")).toBeNull();
  });
});
