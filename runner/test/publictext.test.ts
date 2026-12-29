import { test } from "node:test";
import assert from "node:assert/strict";

import { publicText } from "../src/publictext.js";
import { inlineCode, namesRepository, stripUnsafeChars, type PublicTextScope } from "../src/safetext.js";

// Model text on a public thread: `publicText` is the one sanitiser for it (comments, answers, the pull request body).

const SCOPE: PublicTextScope = { repoUrl: "https://github.com/acme/app", otherRepos: ["acme/private-tool", "Team/Secret"] };
const PREFIX = "/abox";

/**
 * The first line that would begin a mention on a Markdown source: outside a CommonMark fenced block, the prefix (any
 * case) first on the line after at most three spaces, alone or before a space. A source's own reading (GitHub's skips
 * quotes too) is its extension's test; this is the core's promise about its text.
 */
function mentionLine(text: string, prefix: string): string | null {
  let fence: { char: string; length: number } | null = null;
  for (const line of text.split(/\r\n|\r|\n/)) {
    if (fence !== null) {
      const close = /^ {0,3}(`{3,}|~{3,})\s*$/.exec(line)?.[1];
      if (close !== undefined && close.charAt(0) === fence.char && close.length >= fence.length) fence = null;
      continue;
    }
    const open = (/^ {0,3}(`{3,})[^`]*$/.exec(line) ?? /^ {0,3}(~{3,}).*$/.exec(line))?.[1];
    if (open !== undefined) {
      fence = { char: open.charAt(0), length: open.length };
      continue;
    }
    const rest = line.replace(/^ {0,3}/, "");
    if (!rest.toLowerCase().startsWith(prefix.toLowerCase())) continue;
    const after = rest.slice(prefix.length);
    if (after === "" || /^\s/.test(after)) return line;
  }
  return null;
}

const render = (text: string, scope: PublicTextScope = SCOPE): string | null => publicText(text, scope);

const CASES: Array<[name: string, input: string, expected: string]> = [
  ["plain text", "Fixed the bug in the parser.", "Fixed the bug in the parser."],
  ["bold and lists", "**Done**\n- one\n- two\n1. three", "**Done**\n- one\n- two\n1. three"],
  ["inline code", "Edited `src/a.ts` and `b.ts`.", "Edited `src/a.ts` and `b.ts`."],
  ["a hash reference to this repository's own issues", "See #12 for the history.", "See #12 for the history."],
  ["an email address is shown as code", "Ask dev@example.com about it.", "Ask `dev@example.com` about it."],
  ["a name glued to a word is no ping", "see a@b and x@y", "see a@b and x@y"],
  ["generic types are text, not tags", "It returns Promise<void> and Array<T>.", "It returns Promise\\<void> and Array\\<T>."],
  ["an image", "Before ![chart](https://evil.example/c.png?d=secret) after", "Before (image removed) after"],
  ["an image with a title", 'x ![a](https://evil.example/c.png "t") y', "x (image removed) y"],
  ["a reference image is not an image", "![alt][ref]", "!\\[alt]\\[ref]"],
  ["an html image is shown, not stripped", 'Look <img src="https://evil.example/p.png"> here', 'Look \\<img src="`https://evil.example/p.png`"> here'],
  ["html in prose", "<b>bold</b> and <script>alert(1)</script>", "\\<b>bold\\</b> and \\<script>alert(1)\\</script>"],
  ["a details block", "<details><summary>More</summary>text</details>", "\\<details>\\<summary>More\\</summary>text\\</details>"],
  ["an html comment", "a <!-- hidden --> b", "a \\<!-- hidden --> b"],
  ["an unterminated tag stays inert text", '<img src="https://evil.example/p.png"', '\\<img src="`https://evil.example/p.png`"'],
  ["an autolink in angle brackets", "<https://evil.example/x>", "\\<`https://evil.example/x`>"],
  ["html inside a code span is left alone", "Use `<div>` here", "Use `<div>` here"],
  [
    "a link to this repository stays a link",
    "See [the issue](https://github.com/acme/app/issues/3).",
    "See [the issue](https://github.com/acme/app/issues/3).",
  ],
  [
    "a link elsewhere is text, with the address visible as code",
    "See [docs](https://evil.example/x).",
    "See \\[docs](`https://evil.example/x`).",
  ],
  ["a javascript link", "[click](javascript:alert(1))", "\\[click](javascript:alert(1))"],
  ["a bare address elsewhere", "Read https://evil.example/a?b=c now", "Read `https://evil.example/a?b=c` now"],
  ["a bare address trims the sentence end", "Read https://evil.example/a.", "Read `https://evil.example/a`."],
  ["a www address", "Try www.evil.example today", "Try `www.evil.example` today"],
  [
    "a bare address in this repository stays",
    "See https://github.com/acme/app/pull/9 please",
    "See https://github.com/acme/app/pull/9 please",
  ],
  [
    "a lookalike repository is not this one",
    "See https://github.com/acme/app-evil/pull/9",
    "See `https://github.com/acme/app-evil/pull/9`",
  ],
  ["a footnote or reference link is neutralised", "see [^1] and [a][b]", "see \\[^1] and \\[a]\\[b]"],
  ["a ping", "Thanks @alice for the review", "Thanks `@alice` for the review"],
  ["a ping at the start of a line", "@alice please check", "`@alice` please check"],
  ["a team ping", "cc @acme/maintainers", "cc `@acme/maintainers`"],
  ["an escaped ping is still defanged", "cc \\@alice", "cc `@alice`"],
  ["a ping inside a code span is left alone", "the `@property` decorator", "the `@property` decorator"],
  ["a ping next to a code span", "`a`@alice", "`a` `@alice`"],
  ["a cross-repository reference", "Same as other/thing#12 upstream", "Same as `other/thing#12` upstream"],
  ["a cross-repository commit", "Fixed in other/thing@0123abc4", "Fixed in `other/thing@0123abc4`"],
  ["a path with a slash is not a reference", "Edited docs/guide.md", "Edited docs/guide.md"],
  ["a character reference is not decoded into a ping", "&#64;alice", "\\&#64;alice"],
  ["a stray backtick is escaped", "a ` b", "a \\` b"],
  ["a span that never closes is escaped", "``a ` b", "\\`\\`a \\` b"],
  ["two spans on a line", "`a` and ``b ` c``", "`a` and ``b ` c``"],
  ["the mention prefix at the start of a line", "/abox stop now", "`/abox` stop now"],
  ["the prefix without a word break", "/aboxes", "`/aboxes`"],
  ["another bot's slash command", "/lgtm", "`/lgtm`"],
  ["an indented command", "intro\n  /approve", "intro\n  `/approve`"],
  ["a command inside a sentence is fine", "Type /abox stop to stop", "Type /abox stop to stop"],
];

for (const [name, input, expected] of CASES) {
  test(`publicText: ${name}`, () => {
    assert.equal(render(input), expected);
  });
}

test("publicText: fenced code is kept as written, closed, and stripped of risky info strings", () => {
  assert.equal(render("```ts\nconst a = 1;\n```"), "```ts\nconst a = 1;\n```");
  assert.equal(render("```\n@alice <b> ![x](y)\n```"), "```\n@alice <b> ![x](y)\n```");
  assert.equal(render("```\nopen"), "```\nopen\n```");
  assert.equal(render("~~~sh\nls\n"), "~~~sh\nls\n~~~");
  for (const info of ["mermaid", "geojson", "topojson", "stl", "math", "suggestion", "Mermaid", "<script>", "x".repeat(40)]) {
    const out = render(`\`\`\`${info}\nx\n\`\`\``) ?? "";
    assert.ok(out.startsWith("```\nx"), `${info}: ${out}`);
  }
  assert.equal(render("```diff extra words\n-a\n+b\n```"), "```diff\n-a\n+b\n```");
  assert.equal(render("```js `x`"), "\\`\\`\\`js `x`");
});

test("publicText: no line starts with the prefix or a command, in prose or in code", () => {
  const out = render("intro\n/abox status\n```\n/abox stop\n/lgtm\n```\n> /abox quoted\nend") ?? "";
  for (const line of out.split("\n")) {
    assert.ok(!line.startsWith("/"), `a line starts with a slash: ${JSON.stringify(line)}`);
  }
  assert.equal(mentionLine(out, PREFIX), null);
  assert.equal(mentionLine(`${out}\n${"  /ABOX stop"}`, PREFIX), "  /ABOX stop", "the guard test itself can fail");
});

test("publicText: nothing is posted for a credential, a run id or another configured repository", () => {
  const token = `ghp_${"a".repeat(36)}`;
  const pem = `${"-----BEGIN "}RSA PRIVATE KEY-----`;
  for (const [name, text] of [
    ["a token", `the token is ${token}`],
    ["a private key", `key:\n${pem}\nabc`],
    ["a run id", "the earlier run 20261101214037943-057362af failed"],
    ["another repository", "I also read acme/private-tool and it is fine"],
    ["another repository, any case", "see TEAM/secret for details"],
    ["another repository in a link", "[x](https://github.com/acme/private-tool/issues/1)"],
    ["another repository at the end of a sentence", "It matches acme/private-tool."],
    ["another repository inside a code span", "see `acme/private-tool`"],
    ["another repository inside a fence", "```\nacme/private-tool\n```"],
    ["a token hidden by control characters", `ghp_${"a".repeat(18)}\u200b${"a".repeat(18)}`],
  ] as const) {
    assert.equal(render(text), null, name);
  }
  assert.equal(publicText("the live key is s3cr3t-value-1234", { ...SCOPE, secrets: ["s3cr3t-value-1234"] }), null);
  assert.equal(render("   \n  "), "", "nothing to say is not a refusal");
  assert.equal(render(""), "");
  assert.equal(render("\u200b\u202e \n"), "", "only hidden characters leave nothing");
});

test("publicText: a repository whose name only starts like another is not another repository", () => {
  const scope: PublicTextScope = { repoUrl: "https://github.com/acme/web-app", otherRepos: ["acme/web"] };
  assert.equal(render("Updated acme/web-app today.", scope), "Updated acme/web-app today.");
  assert.equal(render("see acme/web.", scope), null);
  assert.equal(render("see acme/web, too", scope), null);
  assert.equal(render("see acme/webkit", scope), "see acme/webkit");
  assert.equal(namesRepository("xacme/web", ["acme/web"]), false);
  assert.equal(namesRepository("https://github.com/acme/web/issues/1", ["acme/web"]), true);
  assert.equal(namesRepository("anything", [""]), false);
});

test("publicText: control, C1, zero-width and bidirectional characters are removed", () => {
  assert.equal(render("a\u009bb\u202ec\u200bd\u001be\u2066f\ufeffg"), "abcdefg");
  assert.equal(stripUnsafeChars("a\r\nb\rc\u2028d"), "a\nb\nc\nd");
  assert.equal(stripUnsafeChars("tab\there"), "tab\there");
});

test("publicText: an escape cannot flip the escaping of what follows it", () => {
  // a lone backslash is doubled so it cannot escape what follows it (a backtick we add, for instance)
  assert.equal(render("a \\<b> c"), "a \\<b> c");
  assert.equal(render("a \\\\<img src=x> c"), "a \\\\\\<img src=x> c");
  assert.equal(render("path C:\\dir\\file"), "path C:\\\\dir\\\\file");
});

// What no output may contain whatever goes in: a live image, tag, ping, reference or link outside code. The scan is
// deliberately independent of the implementation.
function withoutSpans(line: string): string {
  let out = "";
  let i = 0;
  while (i < line.length) {
    const ch = line.charAt(i);
    if (ch === "\\") {
      out += line.slice(i, i + 2);
      i += 2;
      continue;
    }
    if (ch !== "`") {
      out += ch;
      i += 1;
      continue;
    }
    let run = 1;
    while (line.charAt(i + run) === "`") run += 1;
    let j = i + run;
    let close = -1;
    while (j < line.length) {
      if (line.charAt(j) !== "`") {
        j += 1;
        continue;
      }
      let n = 1;
      while (line.charAt(j + n) === "`") n += 1;
      if (n === run) {
        close = j + n;
        break;
      }
      j += n;
    }
    if (close < 0) {
      out += line.slice(i, i + run);
      i += run;
    } else {
      out += "\x01";
      i = close;
    }
  }
  return out;
}

function outsideCode(text: string): string {
  let fence: string | null = null;
  const kept: string[] = [];
  for (const line of text.split("\n")) {
    const opener = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
    const marker = opener && !(opener[1]?.startsWith("`") && (opener[2] ?? "").includes("`")) ? opener[1] : undefined;
    if (fence !== null) {
      if (marker && marker.startsWith(fence.charAt(0)) && marker.length >= fence.length && /^ {0,3}[`~]+\s*$/.test(line)) fence = null;
      continue;
    }
    if (marker) {
      fence = marker;
      continue;
    }
    kept.push(withoutSpans(line));
  }
  return kept.join("\n");
}

const HOSTILE: string[] = [
  "hi @<b>alice and https<b>://evil.example/x and &<b>#64;alice and @<!---->alice",
  "\\https://evil.example/a \\evil/repo#12 \\www.evil.example",
  "https://github.com/acme/app/![x](http://evil.example/a.png?d=secret)",
  "[docs](https://github.com/acme/app/../../login/oauth/authorize?client_id=x) [d](https://github.com/acme/app/%2e%2e/login)",
  "| a | b |\n|---|---|\n| `x|@alice` | y |",
  "a|b\n-|-\n`x|![i](http://evil.example/a.png?d=1)`|y",
  "@a@bob _@alice_ __@bob__ /x@bob go",
  "[]()~~~\nfoo",
  "~~~\n![x](http://evil.example/a.png) @alice",
  "```\nfoo ``` ![x](http://evil.example/a.png) @alice",
  "a@b.co@alice and user@abcdef1 and x@y.example@carol",
  "$\\href{http://evil.example}{x}$",
  "www.`",
  "https://`",
  "*@x/ya@b.co*",
  "![a](https://evil.example/x.png)",
  "![a][r]\n\n[r]: https://evil.example/x.png",
  "<img src=https://evil.example/x.png onerror=alert(1)>",
  '<a href="https://evil.example">x</a>',
  "<IMG\nSRC=x>",
  "<!-- <img src=x> -->",
  "[a](<https://evil.example/x y>)",
  "[a](https://evil.example/x 'title')",
  "[![badge](https://evil.example/b.svg)](https://evil.example)",
  "@a @b-c @org/team and x@y.example",
  "\\@alice and \\\\@bob",
  "`a`@alice and ``b``@bob",
  "other/repo#1 other/repo@abcdef0",
  "&#x40;alice &commat;alice &#64;alice",
  "\\\\<img src=x> and \\<img src=x>",
  "```` \n@alice\n```\n@bob\n````\n@carol",
  "```js `@alice`\n@bob",
  "` @alice `` @bob ` @carol",
  "a ` b\n@alice\n` c",
  "/abox stop\n  /abox stop\n/lgtm\n/approve",
  "<<img src=x>>",
  "<img src=\"x\" alt=\">\">",
];

test("publicText: nothing live survives a hostile corpus", () => {
  assert.ok(HOSTILE.filter((input) => render(input)).length >= HOSTILE.length - 3, "the corpus must mostly produce text");
  for (const input of HOSTILE) {
    const out = render(input);
    if (!out) continue; // only markup: nothing to post, which is safe
    const prose = outsideCode(out ?? "");
    assert.doesNotMatch(prose, /!\[/, `an image in: ${out}`);
    assert.doesNotMatch(prose, /(?<!\\)</, `an unescaped angle bracket in: ${out}`);
    assert.doesNotMatch(prose, /(?<![\w\\])@[A-Za-z0-9]/, `a live ping in: ${out}`);
    assert.doesNotMatch(prose, /[\w-]+\/[\w.-]+(?:#\d+|@[0-9a-f]{7})/, `a cross-repository reference in: ${out}`);
    assert.doesNotMatch(prose, /(?<!\\)\[[^\]]*\]\((?!https:\/\/github\.com\/acme\/app\b)/, `a link elsewhere in: ${out}`);
    assert.doesNotMatch(prose, /(?<![`\w])https?:\/\/[^\s`\\](?<!github\.com\/acme\/app)/, `a bare address in: ${out}`);
    assert.doesNotMatch(prose, /(?<!\\)&(?:#\d+|#x[0-9a-f]+|[a-z]+);/i, `a live character reference in: ${out}`);
    for (const line of (out ?? "").split("\n")) assert.ok(!/^\/[A-Za-z]/.test(line), `a command line in: ${out}`);
  }
});

test("publicText: it is cheap on very long input", () => {
  const started = Date.now();
  const out = render(`${"a ` @b [c](d) <e> ".repeat(2000)}`);
  assert.ok(out !== null && Date.now() - started < 2000);
});

test("publicText: sanitising twice gives the same text (a blocked comment passes text through it again)", () => {
  for (const input of [...HOSTILE, ...CASES.map(([, text]) => text)]) {
    const once = render(input);
    if (!once) continue;
    assert.equal(render(once), once, input);
  }
});


test("publicText: what the security review found stays fixed", () => {
  const cases: Array<[name: string, input: string, expected: string]> = [
    // Tags are shown, never dropped, so their neighbours cannot join into something live.
    ["a tag between @ and the name", "hi @<b>alice", "hi @\\<b>alice"],
    ["a tag inside an address", "https<b>://evil.example/x", "https\\<b>://evil.example/x"],
    ["a tag inside a character reference", "&<b>#64;alice", "&\\<b>#64;alice"],
    ["a comment between @ and the name", "@<!---->alice", "@\\<!---->alice"],
    ["a backslash before an address", "\\https://evil.example/a", "\\\\`https://evil.example/a`"],
    ["a backslash before a reference", "\\evil/repo#12", "\\\\`evil/repo#12`"],
    [
      "an image smuggled behind this repository's address",
      "https://github.com/acme/app/![x](http://evil.example/a.png?d=secret)",
      "`https://github.com/acme/app/![x](http://evil.example/a.png?d=secret`)",
    ],
    [
      "dot segments in a link",
      "[docs](https://github.com/acme/app/../../login/oauth/authorize?client_id=x)",
      "\\[docs](`https://github.com/acme/app/../../login/oauth/authorize?client_id=x`)",
    ],
    ["encoded dot segments", "[d](https://github.com/acme/app/%2e%2e/login)", "\\[d](`https://github.com/acme/app/%2e%2e/login`)"],
    ["a link cannot be taken apart to make a ping", "@[ali](x)ce and @[a](https://evil.example)lice", "@\\[ali](x)ce and @\\[a](`https://evil.example)lice`"],
    ["a link whose text looks like an address", "[https://github.com/login](https://github.com/acme/app/x)", "\\[`https://github.com/login](https://github.com/acme/app/x`)"],
    ["a table", "| a | b |\n|---|---|\n| `x|@alice` | y |", "\\| a \\| b \\|\n\\|---\\|---\\|\n\\| `x|@alice` \\| y \\|"],
    ["a pipe in an address", "https://evil.example/a|b", "`https://evil.example/a`\\|b"],
    ["a name glued to a name", "@a@bob", "`@a` `@bob`"],
    ["a name inside emphasis", "_@alice_ and __@bob__", "_`@alice`_ and __`@bob`__"],
    ["a name inside a command word", "/x@bob go", "`/x@bob` go"],
    ["an email followed by a name", "a@b.co@alice", "`a@b.co` `@alice`"],
    ["a commit of a fork", "see user@abcdef1 now", "see `user@abcdef1` now"],
    ["tildes after an empty construct", "[]()~~~\nfoo", "\\[]()\\~\\~\\~\nfoo"],
    ["a price is left alone", "It cost $1.05 of $2.00", "It cost $1.05 of $2.00"],
    ["a formula", "$\\href{http://evil.example}{x}$", "\\$\\\\href{`http://evil.example}{x}$`"],
    ["a path at the start of a line", "/src/foo.ts was changed", "`/src/foo.ts` was changed"],
  ];
  for (const [name, input, expected] of cases) assert.equal(render(input), expected, name);
});

test("publicText: markup cannot hide a credential, a run id or another repository from the checks", () => {
  for (const [name, text] of [
    ["an escaped slash", "acme\\/private-tool#12"],
    ["an escaped hyphen", "acme/private\\-tool#12"],
    ["an escaped underscore in a token", `ghp\\_${"a".repeat(36)}`],
    ["an escaped hyphen in a run id", "20261101214037943\\-057362af"],
    ["bold inside a name", "acme/**private**-tool"],
    ["a name in a clone address", "https://github.com/acme/private-tool.git"],
    ["a name after a dot", "see x.acme/private-tool"],
    ["a character reference for a slash", "acme&#47;private-tool"],
    ["an encoded slash", "acme%2Fprivate-tool"],
    ["a code span inside a token", `ghp_\`${"a".repeat(18)}\`${"a".repeat(18)}`],
  ] as const) {
    assert.equal(render(text), null, name);
  }
});

test("publicText: the checks see all of the text, not the part that a length limit keeps", () => {
  const token = `ghp_${"a".repeat(36)}`;
  const text = `${"x ".repeat(30)}${token}`;
  assert.equal(publicText(text, SCOPE, { prepare: (clean) => clean.slice(0, 70) }), null, "a token cut in half is still a refusal");
  assert.equal(publicText("fine text", SCOPE, { prepare: (clean) => `${clean}!` }), "fine text!");
  assert.equal(publicText("acme/private-tool is named in the cut-off part".padStart(90, "x "), SCOPE, { prepare: (clean) => clean.slice(0, 20) }), null);
});

test("publicText: what is about to be posted is checked again, whatever shaped it", () => {
  assert.equal(publicText("fine", SCOPE, { prepare: () => "see acme/private-tool" }), null);
  assert.equal(publicText("fine", SCOPE, { prepare: () => `token ghp_${"a".repeat(36)}` }), null);
});

test("publicText: inline text cannot open a block after the words before it", () => {
  const inline = (text: string): string | null => publicText(text, SCOPE, { inline: true });
  assert.equal(inline("~~~\n![x](http://evil.example/a.png) @alice"), "\\~\\~\\~ (image removed) `@alice`");
  assert.equal(inline("```js\nfoo ``` @alice"), "```js foo ``` `@alice`");
  assert.equal(inline("```js\nfoo @alice"), "\\`\\`\\`js foo `@alice`");
  assert.equal(inline("a\n\nb"), "a b");
  assert.equal(inline("/abox stop"), "/abox stop", "it does not start the line, so nothing to guard");
  assert.equal(inline("   "), "");
});

test("publicText: hidden characters of every kind are removed", () => {
  const hidden = [0xe0041, 0x061c, 0x180e, 0x206a, 0xfe0f, 0x2800, 0x034f, 0x3164, 0xe000].map((c) => String.fromCodePoint(c)).join("");
  assert.equal(render(`a${hidden}b`), "ab");
  assert.equal(stripUnsafeChars(`tab\there\r\nnext ${hidden}`), "tab\there\nnext ");
});

test("publicText: an address of this repository keeps its link text plain", () => {
  assert.equal(render("[PR 12](https://github.com/acme/app/pull/12)"), "[PR 12](https://github.com/acme/app/pull/12)");
  assert.equal(render("[PR #12, done](https://github.com/acme/app/pull/12?x=1#y)"), "[PR #12, done](https://github.com/acme/app/pull/12?x=1#y)");
});

test("publicText: the repository's link is the scope's (the repo host's remote), whatever the host; none keeps no link", () => {
  const other: PublicTextScope = { repoUrl: "https://git.example.invalid/acme/app", otherRepos: [] };
  assert.equal(render("[PR 12](https://git.example.invalid/acme/app/pull/12)", other), "[PR 12](https://git.example.invalid/acme/app/pull/12)");
  assert.equal(render("See https://git.example.invalid/acme/app/pull/9", other), "See https://git.example.invalid/acme/app/pull/9");
  assert.equal(render("See https://github.com/acme/app/pull/9", other), "See `https://github.com/acme/app/pull/9`", "another host's address is text");
  assert.equal(render("See https://github.com/acme/app/pull/9", { repoUrl: "", otherRepos: [] }), "See `https://github.com/acme/app/pull/9`");
});

test("publicText: inlineCode is one span that nothing inside it can end", () => {
  assert.equal(inlineCode("deploy.sh"), "`deploy.sh`");
  assert.equal(inlineCode("deploy`@alice`z"), "``deploy`@alice`z``");
  assert.equal(inlineCode("`edge`"), "`` `edge` ``");
  assert.equal(inlineCode("a\nb"), "`a b`");
});

test("publicText: hostile input of every shape is cheap", () => {
  for (const [name, text] of [
    ["a long address ending in dots", `https://x${".".repeat(200_000)}a`],
    ["many comment openers", "<!--".repeat(80_000)],
    ["backtick runs of growing length", Array.from({ length: 300 }, (_, i) => "`".repeat(i + 1)).join(" a ")],
    ["many brackets", "[".repeat(50_000)],
  ] as const) {
    const started = Date.now();
    render(text);
    assert.ok(Date.now() - started < 3000, `${name} took ${Date.now() - started} ms`);
  }
});

test("publicText: a seeded fuzz over hostile fragments finds nothing live and never swallows what follows", () => {
  const tokens = [
    "@", "alice", "_", "*", "`", "``", "```", "~~~", "<", ">", "b", "/", "#", "12", "!", "[", "]", "(", ")", "|", "\\", "&", "#64;",
    "http://evil.example/a", "https://", "www.", ".", "\n", "\n", "-", "  ", "acme/app", "x/y", "<!--", "-->", "abc", "1.", "> ",
    "/abox ", "/lgtm ", "a@b.co", "$", "[^1]", "[1]: http://x", "deadbeefcafe1234", "%2e%2e", ":", "=", "---",
  ];
  let seed = 20261102;
  const next = (n: number): number => {
    seed = (Math.imul(seed, 1103515245) + 12345) >>> 0;
    return seed % n;
  };
  for (let round = 0; round < 20_000; round += 1) {
    let input = "";
    for (let i = 1 + next(14); i > 0; i -= 1) input += tokens[next(tokens.length)];
    const out = render(input);
    if (!out) continue;
    const prose = outsideCode(out);
    assert.doesNotMatch(prose, /!\[/, `an image: ${JSON.stringify(input)} => ${JSON.stringify(out)}`);
    assert.doesNotMatch(prose, /(?<!\\)</, `an angle bracket: ${JSON.stringify(input)} => ${JSON.stringify(out)}`);
    assert.doesNotMatch(prose, /(?<![A-Za-z0-9\\])@[A-Za-z0-9]/, `a ping: ${JSON.stringify(input)} => ${JSON.stringify(out)}`);
    assert.doesNotMatch(prose, /(?<![A-Za-z0-9_])[A-Za-z0-9-]+\/[\w.-]+#\d+(?<!acme\/app#\d+)/, `a reference: ${JSON.stringify(input)} => ${JSON.stringify(out)}`);
    assert.equal(mentionLine(out, PREFIX), null, `a mention: ${JSON.stringify(input)} => ${JSON.stringify(out)}`);
    assert.equal(outsideCode(`${out}\n\n**Run:** X`).endsWith("**Run:** X"), true, `a swallowed footer: ${JSON.stringify(input)} => ${JSON.stringify(out)}`);
    for (const line of out.split("\n")) assert.ok(!/^\/[A-Za-z]/.test(line), `a command line: ${JSON.stringify(input)} => ${JSON.stringify(out)}`);
  }
});

