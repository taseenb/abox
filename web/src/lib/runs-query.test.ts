import { describe, expect, it } from "vitest";

import { activeFilters, nextDay, NO_FILTERS, runRepos, runsQuery, RUN_FILTERS, sortOf, type RunFilters } from "./runs-query";

const filters = (patch: Partial<RunFilters> = {}): RunFilters => ({ ...RUN_FILTERS, ...patch });

describe("runsQuery", () => {
  it("asks only for the default sort when nothing is set", () => {
    expect(runsQuery(filters())).toEqual({ sort: "-started" });
  });

  it("passes the filters through, trimmed", () => {
    expect(runsQuery(filters({ repo: " acme/api ", project: " shop ", thread: " acme/api#42 ", outcome: "blocked", kind: "correction", q: " tests " }))).toEqual({
      sort: "-started",
      repo: "acme/api",
      project: "shop",
      thread: "acme/api#42",
      outcome: "blocked",
      kind: "correction",
      q: "tests",
    });
  });

  it("reads what the server would refuse as not set", () => {
    expect(runsQuery(filters({ sort: "name", kind: "other", from: "yesterday", to: "2026-13-45" }))).toEqual({ sort: "-started" });
  });

  it("sends a thread as it is, opaque: any source's, not only GitHub's", () => {
    expect(runsQuery(filters({ thread: "   " })).thread).toBeUndefined();
    expect(runsQuery(filters({ thread: "tracker:PROJ-12" })).thread).toBe("tracker:PROJ-12");
  });

  it("makes the page's `to` inclusive: the server's bound is the day after", () => {
    expect(runsQuery(filters({ from: "2026-11-01", to: "2026-11-10" }))).toMatchObject({ from: "2026-11-01", to: "2026-11-11" });
    expect(nextDay("2026-02-28")).toBe("2026-03-01");
    expect(nextDay("2026-12-31")).toBe("2027-01-01");
  });

  it("keeps every sort the server knows", () => {
    for (const sort of ["started", "-started", "cost", "-cost", "duration", "-duration"]) expect(sortOf(filters({ sort }))).toBe(sort);
    expect(sortOf(filters({ sort: "--cost" }))).toBe("-started");
  });
});

describe("activeFilters", () => {
  it("counts the filters and not the sort", () => {
    expect(activeFilters(filters({ sort: "cost" }))).toBe(0);
    expect(activeFilters(filters({ repo: "a", outcome: "blocked", from: "2026-11-01" }))).toBe(3);
  });
  it("does not count what the page does not send", () => {
    expect(activeFilters(filters({ kind: "bogus", thread: " ", from: "yesterday", repo: "   " }))).toBe(0);
  });
  it("is cleared by NO_FILTERS", () => {
    const set = filters({ repo: "a", project: "shop", thread: "a#1", outcome: "blocked", kind: "run", from: "2026-11-01", to: "2026-11-02", q: "x", sort: "cost" });
    expect(activeFilters(set)).toBe(8);
    expect(activeFilters({ ...set, ...NO_FILTERS })).toBe(0);
    expect({ ...set, ...NO_FILTERS }.sort).toBe("cost");
  });
});

describe("runRepos", () => {
  it("is a plain run's repository, a project run's members with its origin first", () => {
    expect(runRepos({ repo: "o/web" })).toEqual(["o/web"]);
    expect(runRepos({ repo: "o/web", repos: ["o/web", "o/api"] })).toEqual(["o/web", "o/api"]);
    expect(runRepos({ repo: "o/web", repos: ["o/api", "o/web"] })).toEqual(["o/web", "o/api"]);
  });
});
