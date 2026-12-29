import { describe, expect, it } from "vitest";

import { ellipsize, formatBytes, formatCount, formatDay, formatDuration, formatInt, formatOffset, formatUsd, parseDay, parseSystemdTime, plural, relativeTime, shortChange } from "./format";

const NOW = Date.parse("2026-11-10T12:00:00Z");
const ago = (seconds: number) => new Date(NOW - seconds * 1000).toISOString();

describe("relativeTime", () => {
  it("says now for the last few seconds and for small clock skew", () => {
    expect(relativeTime(ago(0), NOW)).toBe("now");
    expect(relativeTime(ago(-3), NOW)).toBe("now");
  });
  it("says how long to wait for a time ahead, not 'now' (a rate limit with 30 seconds left)", () => {
    expect(relativeTime(ago(-30), NOW, "en")).toBe("in 30 sec.");
    expect(relativeTime(ago(-59), NOW, "en")).toBe("in 59 sec.");
    expect(relativeTime(ago(-90), NOW, "en")).toBe("in 2 min.");
    expect(relativeTime(ago(-4), NOW)).toBe("now");
  });
  it("picks the unit by size", () => {
    expect(relativeTime(ago(9), NOW, "en")).toBe("9 sec. ago");
    expect(relativeTime(ago(180), NOW, "en")).toBe("3 min. ago");
    expect(relativeTime(ago(7200), NOW, "en")).toBe("2 hr. ago");
    expect(relativeTime(ago(3 * 86400), NOW, "en")).toBe("3 days ago");
    expect(relativeTime(ago(60 * 86400), NOW, "en")).toBe("2 mo. ago");
  });
  it("accepts a number and a Date, and refuses nonsense without throwing", () => {
    expect(relativeTime(NOW - 120_000, NOW, "en")).toBe("2 min. ago");
    expect(relativeTime(new Date(NOW - 120_000), NOW, "en")).toBe("2 min. ago");
    expect(relativeTime("not a time", NOW)).toBe("unknown");
    expect(relativeTime(null, NOW)).toBe("unknown");
  });
});

describe("formatUsd", () => {
  it("keeps four decimals under a cent-scale amount and two above", () => {
    expect(formatUsd(0.0066)).toBe("$0.0066");
    expect(formatUsd(0)).toBe("$0.00");
    expect(formatUsd(0.5)).toBe("$0.50");
    expect(formatUsd(12.3)).toBe("$12.30");
    expect(formatUsd(1234.5)).toBe("$1,234.50");
  });
  it("shows a dash for a missing cost", () => {
    expect(formatUsd(null)).toBe("—");
    expect(formatUsd(undefined)).toBe("—");
  });
});

describe("formatDuration", () => {
  it("reads like a clock a person would say", () => {
    expect(formatDuration(0)).toBe("0 s");
    expect(formatDuration(45)).toBe("45 s");
    expect(formatDuration(160)).toBe("2 m 40 s");
    expect(formatDuration(3900)).toBe("1 h 05 m");
    expect(formatDuration(null)).toBe("—");
  });
});

describe("formatBytes and formatCount", () => {
  it("scales bytes by 1024", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(5 * 1024 * 1024)).toBe("5.0 MB");
    expect(formatBytes(null)).toBe("—");
  });
  it("shortens big counts", () => {
    expect(formatCount(950, "en")).toBe("950");
    expect(formatCount(12_345, "en")).toBe("12K");
    expect(formatCount(1_250_000, "en")).toBe("1.3M");
  });
});

describe("parseSystemdTime", () => {
  it("reads what systemd prints in UTC or GMT and an ISO time", () => {
    expect(parseSystemdTime("Mon 2026-11-03 09:00:00 UTC")).toBe("2026-11-03T09:00:00Z");
    expect(parseSystemdTime("2026-11-03 09:00:00 GMT")).toBe("2026-11-03T09:00:00Z");
    expect(parseSystemdTime("2026-11-03T09:00:00Z")).toBe("2026-11-03T09:00:00Z");
  });
  it("does not guess a time zone abbreviation, and refuses nonsense", () => {
    expect(parseSystemdTime("Mon 2026-11-03 09:00:00 CET")).toBeNull();
    expect(parseSystemdTime("n/a")).toBeNull();
    expect(parseSystemdTime("")).toBeNull();
    expect(parseSystemdTime("2026-13-45T25:61:61Z")).toBeNull();
  });
});

describe("formatDay", () => {
  it("writes a UTC day as month and day", () => {
    expect(formatDay("2026-11-05", "en-US")).toBe("Nov 5");
    expect(formatDay("2026-01-31", "en-US")).toBe("Jan 31");
  });
  it("shows what it cannot read as written", () => {
    expect(formatDay("not a day", "en-US")).toBe("not a day");
    expect(formatDay("2026-13-45", "en-US")).toBe("2026-13-45");
  });
});

describe("formatOffset", () => {
  it("is the time since the run's start, never negative", () => {
    expect(formatOffset("2026-11-10T10:02:40Z", "2026-11-10T10:00:00Z")).toBe("+2 m 40 s");
    expect(formatOffset("2026-11-10T10:00:00Z", "2026-11-10T10:00:00Z")).toBe("+0 s");
    expect(formatOffset("2026-11-10T09:59:58Z", "2026-11-10T10:00:00Z")).toBe("+0 s");
    expect(formatOffset("garbage", "2026-11-10T10:00:00Z")).toBe("—");
  });
});

describe("parseDay", () => {
  it("is the start of a real UTC day, else null", () => {
    expect(parseDay("2026-11-05")).toBe(Date.parse("2026-11-05T00:00:00Z"));
    for (const bad of ["2026-13-45", "yesterday", "2026-11-5", "2026-11-05T00:00:00Z", ""]) expect(parseDay(bad)).toBeNull();
  });

  it("refuses a day that is not on the calendar (V8 alone reads 2026-02-31 as March 3), and accepts a leap day", () => {
    for (const bad of ["2026-02-31", "2026-04-31", "2026-02-29", "2026-00-10", "2026-11-00"]) expect(parseDay(bad)).toBeNull();
    expect(parseDay("2028-02-29")).toBe(Date.parse("2028-02-29T00:00:00Z"));
  });
});

describe("formatInt, plural and ellipsize", () => {
  it("writes an exact count, a dash for none, and the noun by the count", () => {
    expect(formatInt(1234567)).toBe("1,234,567");
    expect(formatInt(null)).toBe("—");
    expect(plural(1, "record")).toBe("1 record");
    expect(plural(0, "record")).toBe("0 records");
    expect(plural(1500, "record")).toBe("1,500 records");
    expect(plural(2, "match", "matches")).toBe("2 matches");
  });
  it("cuts long text and leaves short text", () => {
    expect(ellipsize("abcdef", 3)).toBe("abc…");
    expect(ellipsize("abc", 3)).toBe("abc");
  });
});

describe("the formatters are reused", () => {
  it("gives the same answer on every call (a cached formatter keeps no state)", () => {
    for (let i = 0; i < 3; i += 1) {
      expect(formatUsd(1.5)).toBe("$1.50");
      expect(formatCount(12_000, "en-US")).toBe("12K");
      expect(relativeTime(ago(9), NOW, "en")).toBe("9 sec. ago");
    }
  });
});

describe("shortChange", () => {
  it("shows a change of the run's repository as today's #N, and any other id as it is", () => {
    expect(shortChange("acme/api#12", "acme/api")).toBe("#12");
    expect(shortChange("acme/web#12", "acme/api")).toBe("acme/web#12");
    expect(shortChange("acme/api-v2#12", "acme/api")).toBe("acme/api-v2#12");
    expect(shortChange("MR-12", "acme/api")).toBe("MR-12");
  });
});
