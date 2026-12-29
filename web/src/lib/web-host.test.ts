import { expect, it } from "vitest";

import { webHost } from "./web-host";

it("names the host of an https page, and of nothing else", () => {
  expect(webHost("https://github.com/owner/repo/pull/12")).toBe("github.com");
  for (const value of ["", "javascript:alert(1)", "http://github.com/x", "https://github.com", " https://github.com/x", "https:///x"]) {
    expect(webHost(value), value).toBeNull();
  }
});
