import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

import {
  baselineCursor,
  collectMentions,
  commentKey,
  fromApiComment,
  parseMention,
  recognise,
  type MentionComment,
} from "../src/events/mention.ts";

const PREFIX = "/abox";

// --- parseMention ---

test("a line that starts with the prefix is a mention; the rest is the message", () => {
  assert.deepEqual(parseMention("/abox add a line to the README", PREFIX), {
    message: "add a line to the README",
  });
});

test("a bare prefix is a mention with an empty message", () => {
  assert.deepEqual(parseMention("/abox", PREFIX), { message: "" });
  assert.deepEqual(parseMention("/abox   \n", PREFIX), { message: "" });
});

test("the message runs from the mention line to the end of the comment", () => {
  const body = "Thanks for looking.\n/abox first line\nsecond line\n\nthird paragraph\n";
  assert.deepEqual(parseMention(body, PREFIX), {
    message: "first line\nsecond line\n\nthird paragraph",
  });
});

test("a comment without a mention line is not a mention", () => {
  assert.equal(parseMention("", PREFIX), null);
  assert.equal(parseMention("please run abox on this", PREFIX), null);
  assert.equal(parseMention("see /abox in the middle of a sentence", PREFIX), null);
});

test("only the first mention line starts the message; later prefixes are plain text", () => {
  const parsed = parseMention("/abox do this\n/abox and also that", PREFIX);
  assert.equal(parsed?.message, "do this\n/abox and also that");
});

test("CRLF and CR line endings are normalised", () => {
  assert.equal(parseMention("hello\r\n/abox one\r\ntwo", PREFIX)?.message, "one\ntwo");
  assert.equal(parseMention("hello\r/abox one\rtwo", PREFIX)?.message, "one\ntwo");
});

test("the prefix must be followed by the end of the line or whitespace", () => {
  assert.equal(parseMention("/aboxfoo do it", PREFIX), null);
  assert.equal(parseMention("/abox: do it", PREFIX), null);
  assert.equal(parseMention("/abox-x do it", PREFIX), null);
  assert.equal(parseMention("/abox\tdo it", PREFIX)?.message, "do it");
});

test("the prefix is case-insensitive", () => {
  assert.equal(parseMention("/ABOX do it", PREFIX)?.message, "do it");
  assert.equal(parseMention("/Abox do it", PREFIX)?.message, "do it");
});

test("a custom prefix replaces the default", () => {
  assert.equal(parseMention("/bot do it", "/bot")?.message, "do it");
  assert.equal(parseMention("/abox do it", "/bot"), null);
  assert.equal(parseMention("/bot-fix do it", "/bot"), null);
  assert.equal(parseMention("/bot-fix do it", "/bot-fix")?.message, "do it");
});

test("up to three leading spaces are allowed; four spaces or a tab is an indented code block", () => {
  assert.equal(parseMention("   /abox do it", PREFIX)?.message, "do it");
  assert.equal(parseMention("    /abox do it", PREFIX), null);
  assert.equal(parseMention("\t/abox do it", PREFIX), null);
});

test("a prefix that is not a slash word is rejected loudly", () => {
  for (const bad of ["", "abox", "/", "/Abox", "/a b", "/1abox", "//abox", "/abox!"]) {
    assert.throws(() => parseMention("/abox hi", bad), /prefix/i, bad);
  }
});

test("a quoted line is not a mention, however deeply it is quoted", () => {
  assert.equal(parseMention("> /abox do it", PREFIX), null);
  assert.equal(parseMention(">/abox do it", PREFIX), null);
  assert.equal(parseMention("  >> /abox do it", PREFIX), null);
});

test("a real mention below a quote still counts", () => {
  const body = "> /abox do the old thing\n\n/abox no, do this instead";
  assert.equal(parseMention(body, PREFIX)?.message, "no, do this instead");
});

test("a mention inside a fenced code block is ignored", () => {
  assert.equal(parseMention("```\n/abox do it\n```", PREFIX), null);
  assert.equal(parseMention("```bash\n/abox do it\n```\n", PREFIX), null);
  assert.equal(parseMention("~~~\n/abox do it\n~~~", PREFIX), null);
  assert.equal(parseMention("   ```\n/abox do it\n   ```", PREFIX), null);
});

test("an unterminated fence swallows the rest of the comment", () => {
  assert.equal(parseMention("intro\n```\n/abox do it", PREFIX), null);
});

test("a fence closes only on the same character and at least the same length", () => {
  assert.equal(parseMention("````\n```\n/abox still inside\n````", PREFIX), null);
  assert.equal(parseMention("```\n~~~\n/abox still inside\n```", PREFIX), null);
  assert.equal(parseMention("````\n/abox inside\n```\n/abox also inside\n````", PREFIX), null);
});

test("a mention after a closed fence counts, and keeps the later text verbatim", () => {
  const body = "```\n/abox ignored\n```\n/abox real\nsee:\n```\ncode\n```\n> quoted";
  assert.equal(parseMention(body, PREFIX)?.message, "real\nsee:\n```\ncode\n```\n> quoted");
});

test("the message is all that follows the prefix: the source knows no verb (stop and status are the core's)", () => {
  assert.equal(parseMention("/abox stop", PREFIX)?.message, "stop");
  assert.equal(parseMention("/abox  Status?  ", PREFIX)?.message, "Status?");
  assert.equal(parseMention("/abox stop using jQuery", PREFIX)?.message, "stop using jQuery");
  assert.deepEqual(Object.keys(parseMention("/abox stop", PREFIX) ?? {}), ["message"]);
});

test("the message may start on the line after the prefix", () => {
  assert.equal(parseMention("/abox\nstop", PREFIX)?.message, "stop");
});

// --- recognise (GitHub's source) ---

const classifyComment = (at: MentionComment, context: { prefix: string; botLogin: string }) => recognise(at, context);

const BOT = "abox-bot";

function comment(partial: Partial<MentionComment> = {}): MentionComment {
  return {
    id: 100,
    kind: "issue",
    repo: "acme/widgets",
    number: 7,
    login: "alice",
    body: "/abox do it",
    createdAt: "2026-11-01T10:00:00Z",
    updatedAt: "2026-11-01T10:00:00Z",
    ...partial,
  };
}

const ctx = { prefix: PREFIX, botLogin: BOT };

test("a mention is a mention whoever wrote it: who may act is the core's (its people list)", () => {
  for (const login of ["alice", "mallory", "first-timer"]) {
    const result = classifyComment(comment({ login }), ctx);
    assert.equal(result.kind, "mention", login);
    if (result.kind === "mention") {
      assert.equal(result.mention.message, "do it");
      assert.equal(result.mention.comment.id, 100);
      assert.equal(result.mention.comment.login, login);
    }
  }
});

test("the bot's own comments and any [bot] login are ignored", () => {
  assert.equal(classifyComment(comment({ login: BOT }), ctx).kind, "ignored");
  assert.equal(classifyComment(comment({ login: "ABOX-Bot" }), ctx).kind, "ignored");
  assert.equal(classifyComment(comment({ login: "dependabot[bot]" }), ctx).kind, "ignored");
});

test("a comment without a mention is nothing, whoever wrote it", () => {
  assert.equal(classifyComment(comment({ body: "looks good to me" }), ctx).kind, "none");
  assert.equal(classifyComment(comment({ body: "looks good", login: "mallory" }), ctx).kind, "none");
  assert.equal(classifyComment(comment({ body: "> /abox quoted" }), ctx).kind, "none");
});

test("a custom prefix applies to classification", () => {
  const custom = { prefix: "/bot", botLogin: BOT };
  assert.equal(classifyComment(comment({ body: "/bot go" }), custom).kind, "mention");
  assert.equal(classifyComment(comment({ body: "/abox go" }), custom).kind, "none");
});

// --- collectMentions ---

const T0 = "2026-11-01T10:00:00Z";
const collectCtx = { prefix: PREFIX, botLogin: BOT };

function collect(
  comments: MentionComment[],
  extra: { since?: string } = {},
) {
  return collectMentions({
    ...collectCtx,
    comments,
    cursor: { since: extra.since ?? T0 },
  });
}

test("mentions come back in queue order, whoever wrote them; the rest vanish", () => {
  const result = collect([
    comment({ id: 3, updatedAt: "2026-11-01T10:03:00Z" }),
    comment({ id: 2, updatedAt: "2026-11-01T10:02:00Z", login: "mallory" }),
    comment({ id: 1, updatedAt: "2026-11-01T10:01:00Z", body: "just chatting" }),
    comment({ id: 4, updatedAt: "2026-11-01T10:04:00Z", login: BOT }),
    comment({ id: 5, updatedAt: "2026-11-01T10:02:00Z" }),
  ]);
  assert.deepEqual(result.mentions.map((m) => m.comment.id), [2, 5, 3]);
});

test("history never replays: comments last updated before the cursor are skipped, at the cursor is kept", () => {
  const result = collect(
    [
      comment({ id: 1, updatedAt: "2026-11-01T09:59:59Z" }),
      comment({ id: 2, updatedAt: T0 }),
    ],
    { since: T0 },
  );
  assert.deepEqual(result.mentions.map((m) => m.comment.id), [2]);
});

test("a baseline cursor at 'now' ignores everything written before it", () => {
  const cursor = baselineCursor(new Date("2026-11-01T12:00:00Z"));
  assert.equal(cursor.since, "2026-11-01T12:00:00.000Z");
  const result = collectMentions({
    ...collectCtx,
    comments: [comment({ id: 1, updatedAt: "2026-11-01T11:59:59Z" }), comment({ id: 2, updatedAt: "2026-11-01T12:00:01Z" })],
    cursor,
  });
  assert.deepEqual(result.mentions.map((m) => m.comment.id), [2]);
});

test("a comment edited to add the prefix becomes a mention at edit time", () => {
  const edited = comment({
    id: 4,
    body: "thanks!\n/abox actually, please do it",
    createdAt: "2026-10-30T08:00:00Z",
    updatedAt: "2026-11-01T11:00:00Z",
  });
  const result = collect([edited, comment({ id: 8, updatedAt: "2026-11-01T10:30:00Z" })]);
  assert.deepEqual(result.mentions.map((m) => m.comment.id), [8, 4]);
});

test("issue and inline comment ids are separate id spaces, and ids are per repo", () => {
  const issueFive = comment({ id: 5, kind: "issue" });
  const inlineFive = comment({ id: 5, kind: "inline" });
  const otherRepo = comment({ id: 5, repo: "acme/other" });
  assert.notEqual(commentKey(issueFive), commentKey(inlineFive));
  assert.notEqual(commentKey(issueFive), commentKey(otherRepo));
  assert.equal(collect([issueFive, inlineFive, otherRepo]).mentions.length, 3);
});

test("a comment seen twice (a page boundary) yields one mention", () => {
  const result = collect([comment({ id: 6 }), comment({ id: 6 })]);
  assert.equal(result.mentions.length, 1);
});

test("the next cursor is the newest update seen, never earlier than the current one", () => {
  const seen = collect([
    comment({ id: 1, body: "chat", updatedAt: "2026-11-01T10:07:00Z" }),
    comment({ id: 2, updatedAt: "2026-11-01T10:05:00Z" }),
  ]);
  assert.equal(seen.nextCursor.since, "2026-11-01T10:07:00Z");
  assert.equal(collect([]).nextCursor.since, T0);
  assert.equal(collect([comment({ id: 3, updatedAt: "2026-11-01T09:00:00Z" })]).nextCursor.since, T0);
});

// --- the real API shapes ---

interface Streams {
  issue_comments: Parameters<typeof fromApiComment>[0][];
  pull_comments: Parameters<typeof fromApiComment>[0][];
}

const streams = JSON.parse(
  readFileSync(new URL("./fixtures/comment-streams.json", import.meta.url), "utf8"),
) as Streams;

function fromStreams(): MentionComment[] {
  const issue = streams.issue_comments.map((raw) => fromApiComment(raw, "issue", "acme/widgets"));
  const inline = streams.pull_comments.map((raw) => fromApiComment(raw, "inline", "acme/widgets"));
  return [...issue, ...inline].filter((c): c is MentionComment => c !== null);
}

test("API comments are normalised: the thread number comes from issue_url or pull_request_url", () => {
  const all = fromStreams();
  assert.equal(all.length, 7);
  const issueConversation = all.find((c) => c.kind === "issue" && c.id === 4002);
  assert.equal(issueConversation?.number, 15); // a PR conversation comment arrives in the issue stream
  const inline = all.find((c) => c.kind === "inline");
  assert.equal(inline?.number, 15);
  assert.equal(inline?.login, "maintainer");
});

test("a malformed API comment is dropped, not guessed", () => {
  const good = streams.issue_comments[0];
  assert.ok(good);
  assert.equal(fromApiComment({ ...good, id: 0 }, "issue", "acme/widgets"), null);
  assert.equal(fromApiComment({ ...good, issue_url: null }, "issue", "acme/widgets"), null);
  assert.equal(fromApiComment({ ...good, user: null }, "issue", "acme/widgets"), null);
  assert.equal(fromApiComment({ ...good, created_at: null, updated_at: null }, "issue", "acme/widgets"), null);
  assert.equal(fromApiComment({ ...good, pull_request_url: undefined }, "inline", "acme/widgets"), null);
});

test("an unedited API comment has the same creation and update time; a missing body is empty", () => {
  const good = streams.issue_comments[0];
  assert.ok(good);
  const noUpdate = fromApiComment({ ...good, updated_at: null, body: null }, "issue", "acme/widgets");
  assert.equal(noUpdate?.updatedAt, noUpdate?.createdAt);
  assert.equal(noUpdate?.body, "");
});

test("the measured streams yield the expected mentions and ignores", () => {
  const result = collectMentions({
    ...collectCtx,
    comments: fromStreams(),
    cursor: { since: "2026-11-01T09:00:00Z" },
  });
  assert.deepEqual(
    result.mentions.map((m) => `${m.comment.kind}:${m.comment.id}@${m.comment.number}`),
    ["issue:4001@12", "issue:4002@15", "inline:4001@15", "issue:4003@12", "issue:4005@12"],
  );
  assert.equal(result.mentions.at(-1)?.comment.login, "stranger", "a stranger's mention is the core's to refuse");
  assert.equal(result.nextCursor.since, "2026-11-01T10:08:00Z");
  const edited = result.mentions.find((m) => m.comment.id === 4003);
  assert.equal(edited?.message, "also add a second line");
});

test("the bot's own hint text never looks like a mention", () => {
  for (const raw of streams.issue_comments) {
    if (raw.user?.login !== "abox-bot") continue;
    assert.equal(parseMention(raw.body ?? "", PREFIX), null);
  }
});

test("fromApiComment keeps the file and line of an inline review comment", () => {
  const inline = fromApiComment(
    {
      id: 9,
      body: "/abox rename this",
      user: { login: "alice" },
      created_at: "2026-11-01T10:00:00Z",
      updated_at: "2026-11-01T10:00:00Z",
      pull_request_url: "https://api.github.com/repos/o/r/pulls/101",
      path: "src/a.ts",
      line: 12,
    },
    "inline",
    "o/r",
  );
  assert.equal(inline?.path, "src/a.ts");
  assert.equal(inline?.line, 12);

  // an outdated diff has no current line; the original one is the best anchor
  const outdated = fromApiComment(
    {
      id: 10,
      body: "/abox hm",
      user: { login: "alice" },
      created_at: "2026-11-01T10:00:00Z",
      pull_request_url: "https://api.github.com/repos/o/r/pulls/101",
      path: "src/a.ts",
      line: null,
      original_line: 7,
    },
    "inline",
    "o/r",
  );
  assert.equal(outdated?.line, 7);

  const plain = fromApiComment(
    { id: 11, body: "/abox", user: { login: "alice" }, created_at: "2026-11-01T10:00:00Z", issue_url: "https://api.github.com/repos/o/r/issues/4" },
    "issue",
    "o/r",
  );
  assert.equal("path" in (plain ?? {}), false);
  assert.equal("line" in (plain ?? {}), false);
});
