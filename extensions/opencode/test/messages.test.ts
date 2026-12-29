import { test } from "node:test";
import assert from "node:assert/strict";

import { MESSAGE_PAGE_LIMIT, MESSAGE_PAGES_MAX, messages } from "../src/opencode.ts";
import { fakeOpenCode, type Msg } from "./trail-fake.ts";

const msg = (n: number): Msg => ({ id: `msg_${n}`, type: "user", time: { created: n }, text: `m${n}` });

test("messages() walks a session from its first message to the first empty page, oldest first", async () => {
  const server = fakeOpenCode({ ses_a: [1, 2, 3, 4, 5].map(msg) }, { pageSize: 2 });
  const pages = await messages(server.client, "ses_a");
  assert.deepEqual(pages.flatMap((page) => page.messages).map((m) => m.id), ["msg_1", "msg_2", "msg_3", "msg_4", "msg_5"]);
  assert.equal(pages[0]?.from, undefined, "the first page is asked with no cursor");
  assert.deepEqual(pages.slice(1).map((page) => typeof page.from), ["string", "string"], "each later page names the cursor that fetched it");
});

test("the first call passes order asc, every later page passes only the cursor and the limit", async () => {
  const server = fakeOpenCode({ ses_a: [1, 2, 3].map(msg) }, { pageSize: 2 });
  await messages(server.client, "ses_a");
  assert.equal(server.calls.length, 3, "two pages with messages, one empty page that ends the walk");
  assert.deepEqual(server.calls[0], { sessionID: "ses_a", order: "asc", limit: MESSAGE_PAGE_LIMIT });
  for (const call of server.calls.slice(1)) {
    assert.equal(call.order, undefined, "a cursor and an order together is InvalidCursorError");
    assert.equal(typeof call.cursor, "string");
    assert.equal(call.limit, MESSAGE_PAGE_LIMIT);
  }
});

test("a session with no messages is one call", async () => {
  const server = fakeOpenCode({ ses_a: [] });
  assert.deepEqual(await messages(server.client, "ses_a"), []);
  assert.equal(server.calls.length, 1);
});

test("the walk is bounded, so a server that never ends a page list cannot hold the tick", async () => {
  let pages = 0;
  const client = {
    message: {
      list: async () => {
        pages += 1;
        return { data: [msg(pages)], cursor: { next: `c${pages}`, previous: null } };
      },
    },
  } as never;
  const all = await messages(client, "ses_a");
  assert.equal(pages, MESSAGE_PAGES_MAX);
  assert.equal(all.flatMap((page) => page.messages).length, MESSAGE_PAGES_MAX);
});

test("a server error reaches the caller", async () => {
  const server = fakeOpenCode({ ses_a: [msg(1)] });
  server.failNext = new Error("boom");
  await assert.rejects(() => messages(server.client, "ses_a"), /boom/);
});

test("from a cursor the walk starts at the page it fetched, with no order", async () => {
  const server = fakeOpenCode({ ses_a: [1, 2, 3, 4, 5].map(msg) }, { pageSize: 2 });
  const first = await messages(server.client, "ses_a");
  const from = first[1]?.from as string;
  server.calls.length = 0;
  const again = await messages(server.client, "ses_a", from);
  assert.deepEqual(server.calls[0], { sessionID: "ses_a", cursor: from, limit: MESSAGE_PAGE_LIMIT });
  assert.deepEqual(again.flatMap((page) => page.messages).map((m) => m.id), ["msg_3", "msg_4", "msg_5"]);
  assert.equal(again[0]?.from, from);
});
