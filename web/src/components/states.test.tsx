import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { ApiFailure } from "@/lib/api";
import { renderView } from "@/test-render";
import { fakeApi, json, META } from "@/test-server";

import { ApiUnreachable, Dimmed, EmptyBox, Loading, LoadFailed, LoginFailed, NoTrail, NotLoggedIn, SessionExpired, Splash, StaleNotice, TrailsDisabled } from "./states";
import { absoluteTime } from "@/lib/format";

describe("the gate screens", () => {
  it("tell a visitor with no session how to get a link: the client's command first, the box's for a computer without abox", () => {
    renderView(<NotLoggedIn />);
    expect(screen.getByRole("heading", { name: "You are not logged in" })).toBeInTheDocument();
    const commands = screen.getAllByText(/abox web$/, { selector: "code" }).map((code) => code.textContent);
    expect(commands.slice(0, 2)).toEqual(["abox web", "sudo abox web"]);
    expect(screen.getByText(/opens the tunnel and logs you in/)).toBeInTheDocument();
    expect(screen.getByText(/5 minutes/)).toBeInTheDocument();
  });

  it("share one frame: abox's mark above a card in the frame's shape, the first load's line too", () => {
    const screens = [<NotLoggedIn key="a" />, <SessionExpired key="b" />, <LoginFailed key="c" reason="invalid" />, <ApiUnreachable key="d" onRetry={() => undefined} />];
    for (const gate of screens) {
      const { unmount } = renderView(gate);
      expect(screen.getByRole("img", { name: "abox" })).toBeInTheDocument(); // the wordmark
      expect(document.querySelector("svg.abox-badge")).not.toBeNull();
      expect(document.querySelector("[data-figure]")).toHaveAttribute("aria-hidden", "true"); // the dormant box
      expect(screen.getByRole("heading", { level: 1 }).closest(".rounded-2xl")).not.toBeNull();
      unmount();
    }
    render(<Splash />);
    expect(screen.getByRole("img", { name: "abox" })).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Loading…");
  });

  it("explain an ended login, and that what was asked before it still stands", () => {
    renderView(<SessionExpired />);
    expect(screen.getByRole("heading", { name: "Your login ended" })).toBeInTheDocument();
    expect(screen.getByText(/8 hours/)).toBeInTheDocument();
    expect(screen.getByText(/still stands/)).toBeInTheDocument();
  });

  it("say why a login failed, per reason", () => {
    const { rerender } = render(<LoginFailed reason="invalid" />);
    expect(screen.getByRole("heading", { name: "That login link did not work" })).toBeInTheDocument();
    rerender(<LoginFailed reason="rate-limited" retryAfter={42} />);
    expect(screen.getByRole("heading", { name: "Too many failed logins" })).toBeInTheDocument();
    expect(screen.getByText(/42 seconds/)).toBeInTheDocument();
    rerender(<LoginFailed reason="unavailable" />);
    expect(screen.getByText(/abox doctor/)).toBeInTheDocument();
  });

  it("name the tunnel when the box does not answer, and retry on request", () => {
    const retry = vi.fn();
    renderView(<ApiUnreachable onRetry={retry} />);
    expect(screen.getByRole("heading", { name: "The box does not answer" })).toBeInTheDocument();
    expect(screen.getByText(/opens it again/)).toHaveTextContent("On your computer, abox web opens it again");
    expect(screen.getByText("ssh -N -L 49390:127.0.0.1:49381 you@your-box")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(retry).toHaveBeenCalledTimes(1);
  });
});

describe("the inline notices", () => {
  it("explain an empty box", () => {
    renderView(<EmptyBox />);
    expect(screen.getByText("No runs yet")).toBeInTheDocument();
    expect(screen.getByText(/within a few seconds/)).toBeInTheDocument();
  });

  it("tell a run removed by retention from one that never had a trail", () => {
    const { rerender } = render(<NoTrail reason="retention" retentionDays={30} />);
    expect(screen.getByText("This run's trail was removed")).toBeInTheDocument();
    expect(screen.getByText(/30 days/)).toBeInTheDocument();
    rerender(<NoTrail reason="missing" />);
    expect(screen.getByText("This run has no trail")).toBeInTheDocument();
    expect(screen.getByText(/before trails existed/)).toBeInTheDocument();
  });

  it("warn, and count, when the trail writer fails (as an alert)", () => {
    render(<TrailsDisabled errors={3} />);
    expect(screen.getByRole("alert")).toHaveTextContent("3 errors");
    expect(screen.getByRole("alert")).toHaveTextContent("Runs are not affected");
  });
});

describe("the notices of a view that loads", () => {
  it("Loading is a status, with its own words when given", () => {
    const { rerender } = render(<Loading />);
    expect(screen.getByRole("status")).toHaveTextContent("Loading…");
    rerender(<Loading>Searching…</Loading>);
    expect(screen.getByRole("status")).toHaveTextContent("Searching…");
  });

  it("LoadFailed gives the server's own message under the page's title", () => {
    render(<LoadFailed title="Could not read the runs" error={new ApiFailure("http", "q is too long", 400)} />);
    expect(screen.getByRole("alert")).toHaveTextContent("Could not read the runs");
    expect(screen.getByRole("alert")).toHaveTextContent("q is too long");
  });

  it("LoadFailed names the tunnel when the box does not answer, whatever the page's title", () => {
    render(<LoadFailed title="Could not read the runs" error={new ApiFailure("unreachable", "the web service did not answer")} />);
    expect(screen.getByRole("alert")).toHaveTextContent("The box does not answer");
    expect(screen.getByRole("alert")).toHaveTextContent("Check the SSH tunnel");
    expect(screen.queryByText("Could not read the runs")).toBeNull();
  });

  it("StaleNotice says the last answer is on screen, why, and from when", () => {
    const { rerender } = render(<StaleNotice error={new Error("index busy")} />);
    expect(screen.getByRole("alert")).toHaveTextContent("Showing the last answer");
    expect(screen.getByRole("alert")).toHaveTextContent("index busy");
    expect(screen.getByRole("alert")).not.toHaveTextContent("The data below is from");
    rerender(<StaleNotice error={new Error("index busy")} updatedAt={Date.parse("2026-11-10T12:00:00Z")} />);
    expect(screen.getByRole("alert")).toHaveTextContent("The data below is from");
    expect(document.querySelector("time")).toHaveAttribute("datetime", "2026-11-10T12:00:00.000Z");
    // a fixed time, not "9 sec. ago": a text that changes every few seconds would be read out again by the alert
    expect(document.querySelector("time")?.textContent).toBe(absoluteTime("2026-11-10T12:00:00.000Z"));
  });

  it("Dimmed marks what is about to be replaced as busy", () => {
    const { container, rerender } = render(<Dimmed when={false}>content</Dimmed>);
    expect(container.firstElementChild).toHaveAttribute("aria-busy", "false");
    expect(container.firstElementChild).not.toHaveClass("opacity-60");
    rerender(<Dimmed when>content</Dimmed>);
    expect(container.firstElementChild).toHaveAttribute("aria-busy", "true");
    expect(container.firstElementChild).toHaveClass("opacity-60");
  });
});

describe("a page with no work to show", () => {
  const PAGES = [
    { id: "one-code", title: "One", ops: [], own_harness: true },
    { id: "two", title: "TwoCode", ops: [], own_harness: true },
    { id: "docker", title: "Docker", ops: [] },
  ];
  it("says how work starts in each mode, with a command for each installed harness and for nothing else", async () => {
    fakeApi({ "/api/meta": () => json(200, { ...META, pages: PAGES }) });
    renderView(<EmptyBox />);
    expect(await screen.findByText("abox twocode")).toBeInTheDocument();
    expect(screen.getAllByText(/^abox /, { selector: "code" }).map((code) => code.textContent)).toEqual(["abox one", "abox twocode"]);
    expect(screen.getByText(/^Autonomous mode: comment/)).toBeInTheDocument();
  });
  it("names no command while the box has not said its harnesses", () => {
    fakeApi({ "/api/meta": () => json(200, { ...META, pages: [] }) });
    renderView(<EmptyBox />);
    expect(screen.getByText(/open a session from your terminal/)).toBeInTheDocument();
  });
  it("derives a harness's command from its name, which is so for each of abox's own", () => {
    const root = join(process.cwd(), "..", "extensions");
    const aliases = readdirSync(root, { withFileTypes: true }).filter((entry) => entry.isDirectory()).flatMap(({ name: id }) => {
      const { name, provides = {} } = JSON.parse(readFileSync(join(root, id, "extension.json"), "utf8")) as { name: string; provides?: Record<string, { alias?: string } | null> };
      return Object.values(provides).flatMap((one) => (one?.alias ? [[name.toLowerCase(), one.alias]] : []));
    });
    expect(aliases.length).toBeGreaterThan(1);
    for (const [command, alias] of aliases) expect(command).toBe(alias);
  });
});
