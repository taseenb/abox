import { describe, expect, it } from "vitest";

import { boxesInOrder, manageUrl, NO_BOX, parseFragment, readBoxContext, saveBoxContext, switchUrl } from "./box";
import { opLinkOf, openPathOf } from "./open-to";
import { matchPath } from "./router";

const GRANT = "A".repeat(43);
const TOKEN = "t".repeat(43);

describe("parseFragment", () => {
  it("reads abox web --open's page as to: an extension's op form or its page, encoded as a URI component", () => {
    const form = "/config/extensions?op=github.app_begin&github.app_begin.owner=acme&github.app_begin.workflows=true";
    expect(parseFragment(`#grant=${GRANT}&box=my-box&boxes=my-box:49381&to=${encodeURIComponent(form)}`)).toEqual({
      grant: GRANT,
      context: { box: "my-box", boxes: [{ name: "my-box", port: 49381 }], switch: null },
      to: form,
    });
    expect(parseFragment(`#grant=${GRANT}&to=%2Fsettings%2Fx%2Fgithub`)).toEqual({ grant: GRANT, context: null, to: "/settings/x/github" });
    expect(parseFragment(`#box=my-box&to=%2Fsettings%2Fx%2Fgithub`)?.to).toBe("/settings/x/github");
    expect(parseFragment(`#box=my-box&to=%2Fconfig%2Fboxes`)?.to).toBe("/config/boxes");
  });

  it("reads a task's page, the start comment's follow command, and lands on its key (open_test.go holds the same vectors)", () => {
    // `abox web --open /tasks/github%3Aowner%2Frepo%2342` (followText) puts it in the link encoded once more (toPart)
    const fragment = `#grant=${GRANT}&to=%2Ftasks%2Fgithub%253Aowner%252Frepo%252342`;
    expect(parseFragment(fragment)).toEqual({ grant: GRANT, context: null, to: "/tasks/github%3Aowner%2Frepo%2342" });
    expect(matchPath("/tasks/:key", parseFragment(fragment)?.to ?? "")).toEqual({ key: "github:owner/repo#42" });
    expect(openPathOf("%2Ftasks%2Flinear%253AENG-12")).toBe("/tasks/linear%3AENG-12");
  });

  it("drops any other to and still logs in", () => {
    for (const to of [
      "/",
      "/runs",
      "//evil.example/settings/x/github",
      "https://evil.example/config/extensions?op=a.b",
      "/settings/x/Bad",
      "/settings/x/github?x=1",
      "/settings/x/a/b",
      "/config/extensions",
      "/config/boxes?x=1",
      "/config/boxes/",
      "/config/repos",
      "/config/extensions?op=github",
      "/config/extensions?op=github.app_begin&op=github.status",
      "/config/extensions?op=github.app_begin&other.app_begin.owner=x",
      "/config/extensions?op=github.app_begin&github.app_begin.owner=a&github.app_begin.owner=b",
      "/config/extensions?op=github.app_begin#x",
      `/settings/x/${"a".repeat(2100)}`,
      // a task's page: one encoded segment, SOURCE:THREAD (open_test.go holds the same vectors)
      "/tasks",
      "/tasks/",
      "/tasks/a/b",
      "/tasks/github%3Ax?y=1",
      "/tasks/github%3Ax#y",
      "/tasks//github%3Ax",
      "//tasks/github%3Ax",
      "/tasks/github%3Ax/",
      "/tasks/github",
      "/tasks/%3Ax",
      "/tasks/github%3A",
      "/tasks/github:x",
      "/tasks/github%3Aa b",
      "/tasks/github%3Ax%0A",
      "/tasks/github%3Ax%zz",
      "/tasks/github%3A%FF",
      `/tasks/github%3A${"a".repeat(2100)}`,
    ]) {
      expect(parseFragment(`#grant=${GRANT}&to=${encodeURIComponent(to)}`), to).toEqual({ grant: GRANT, context: null });
    }
    expect(parseFragment(`#grant=${GRANT}&to=%E0%A4%A`)).toEqual({ grant: GRANT, context: null });
    expect(parseFragment(`#grant=${GRANT}&to=%2Fsettings%2Fx%2Fa&to=%2Fsettings%2Fx%2Fb`)).toEqual({ grant: "", context: null });
  });

  it("reads the op form's query: the op and its args by ID.NAME.ARG", () => {
    expect(opLinkOf("?op=github.app_begin&github.app_begin.owner=a+b&github.app_begin.workflows=true")).toEqual({
      op: "github.app_begin",
      args: { owner: "a b", workflows: "true" },
    });
    expect(opLinkOf("")).toBeNull();
    expect(opLinkOf("?op=github.app_begin&owner=x")).toBeNull();
    expect(openPathOf("%2Fsettings%2Fx%2Fgithub")).toBe("/settings/x/github");
  });

  it("is not a login link without a grant or a box first", () => {
    expect(parseFragment("")).toBeNull();
    expect(parseFragment("#top")).toBeNull();
    expect(parseFragment("#boxes=my-box:49381")).toBeNull();
  });

  it("reads a grant alone as today", () => {
    expect(parseFragment(`#grant=${GRANT}`)).toEqual({ grant: GRANT, context: null });
  });

  it("reads the box, the boxes and the switch service", () => {
    expect(parseFragment(`#grant=${GRANT}&box=my-box&boxes=my-box:49381,vm:49382&switch=50123/${TOKEN}`)).toEqual({
      grant: GRANT,
      context: {
        box: "my-box",
        boxes: [
          { name: "my-box", port: 49381 },
          { name: "vm", port: 49382 },
        ],
        switch: { port: 50123, token: TOKEN },
      },
    });
  });

  it("reads a box without a grant (abox web --no-login), which logs nobody in", () => {
    expect(parseFragment("#box=my-box&boxes=my-box:49381")).toEqual({ grant: null, context: { box: "my-box", boxes: [{ name: "my-box", port: 49381 }], switch: null } });
  });

  it("reads which boxes answered, which it cannot tell, and whose data is kept", () => {
    expect(parseFragment(`#box=my-box&boxes=my-box:49381,vm:49382,pi:49383&seen=1798223000&off=vm&unsure=pi&kept=lab,vm`)?.context).toEqual({
      box: "my-box",
      boxes: [
        { name: "my-box", port: 49381 },
        { name: "vm", port: 49382 },
        { name: "pi", port: 49383 },
      ],
      switch: null,
      seen: 1798223000,
      off: ["vm"],
      unsure: ["pi"],
      kept: ["lab", "vm"],
    });
  });

  it("refuses the whole link for an unknown or repeated key, or a value that cannot be what it names", () => {
    const bad = { grant: "", context: null };
    for (const hash of [
      `#grant=${GRANT}&x=1`,
      `#grant=${GRANT}&grant=${GRANT}`,
      `#grant=${GRANT}&box=my-box&box=vm`,
      `#grant=short`,
      `#grant=${GRANT}&box=Mini`,
      `#grant=${GRANT}&box=`,
      `#grant=${GRANT}&boxes=my-box:0`,
      `#grant=${GRANT}&boxes=my-box:65536`,
      `#grant=${GRANT}&boxes=my-box:049381`,
      `#grant=${GRANT}&boxes=my-box:49381,my-box:49382`,
      `#grant=${GRANT}&boxes=my-box:49381:1`,
      `#grant=${GRANT}&boxes=`,
      `#grant=${GRANT}&switch=50123`,
      `#grant=${GRANT}&switch=50123/short`,
      `#grant=${GRANT}&switch=50123/${TOKEN}/x`,
      `#grant=${GRANT}&box`,
      `#grant=${GRANT}&seen=0`,
      `#grant=${GRANT}&seen=x`,
      `#grant=${GRANT}&off=vm`,
      `#grant=${GRANT}&seen=1&off=`,
      `#grant=${GRANT}&seen=1&off=vm,vm`,
      `#grant=${GRANT}&seen=1&kept=../x`,
    ]) {
      expect(parseFragment(hash), hash).toEqual(bad);
    }
  });
});

describe("the box context kept for the tab", () => {
  it("comes back as it was saved", () => {
    const context = { box: "my-box", boxes: [{ name: "my-box", port: 49381 }], switch: { port: 50123, token: TOKEN } };
    for (const one of [context, { ...context, seen: 1798223000, off: ["vm"], kept: ["lab"] }]) {
      saveBoxContext(one);
      expect(readBoxContext()).toEqual(one);
    }
  });

  it("is none when nothing was kept, and what was tampered with is checked again", () => {
    expect(readBoxContext()).toEqual(NO_BOX);
    window.sessionStorage.setItem("abox-web-box", "{not json");
    expect(readBoxContext()).toEqual(NO_BOX);
    window.sessionStorage.setItem("abox-web-box", JSON.stringify({ box: "<b>", boxes: [{ name: "x", port: 1e6 }], switch: { port: 1, token: "no" } }));
    expect(readBoxContext()).toEqual(NO_BOX);
    window.sessionStorage.setItem("abox-web-box", JSON.stringify({ box: "my-box", boxes: [{ name: "my-box", port: 49381 }], switch: null, seen: 1, off: ["<b>"] }));
    expect(readBoxContext().off).toBeUndefined();
  });
});

describe("switchUrl", () => {
  it("is the switch service on the loopback, by kind, token and box", () => {
    expect(switchUrl({ port: 50123, token: TOKEN }, "switch", "vm")).toBe(`http://127.0.0.1:50123/switch/${TOKEN}/vm`);
    expect(switchUrl({ port: 50123, token: TOKEN }, "fresh", "my-box")).toBe(`http://127.0.0.1:50123/fresh/${TOKEN}/my-box`);
  });
});

describe("manageUrl", () => {
  it("is the same service, by kind, token, the page's box and the box it is about", () => {
    const service = { port: 50123, token: TOKEN };
    expect(manageUrl(service, "boxes", "my-box")).toBe(`http://127.0.0.1:50123/boxes/${TOKEN}/my-box`);
    expect(manageUrl(service, "purge", "my-box", "vm")).toBe(`http://127.0.0.1:50123/purge/${TOKEN}/my-box/vm`);
  });
});

describe("boxesInOrder", () => {
  const boxes = ["pi", "my-box", "vm", "lab", "attic"].map((name, n) => ({ name, port: 49381 + n }));
  const list = (more: object) => boxesInOrder({ box: "my-box", boxes, switch: null, ...more }).map(({ name, state }) => `${name} ${state}`);

  it("puts this page's box first, then those that answer, those nobody could check, and those that do not answer", () => {
    expect(list({ seen: 1, off: ["attic", "lab"], unsure: ["pi"] })).toEqual(["my-box on", "vm on", "pi unknown", "attic off", "lab off"]);
  });

  it("says nothing of a box when the client did not check", () => {
    expect(list({})).toEqual(["my-box on", "attic unknown", "lab unknown", "pi unknown", "vm unknown"]);
  });
});
