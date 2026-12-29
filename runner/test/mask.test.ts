import { test } from "node:test";
import assert from "node:assert/strict";

import { MASKED, MASK_WINDOW_CHARS, PREVIEW_CHARS, maskDiff, maskPreview, maskText } from "../src/mask.js";
import { hasSecret, redact } from "../src/util.js";
import { invented, pemBlock } from "./invented.js";

const KEY = invented("k-live-", 20);
const GITHUB = invented("ghp_");
const OPENAI = invented("sk-");
const PASSWORD = "S3CRETvalue";

test("an exact secret value is masked wherever it appears", () => {
  const out = maskPreview(`curl -u me:${KEY} https://example.test/${KEY}/x`, [KEY]);
  assert.ok(!out.includes(KEY), out);
  assert.ok(out.includes("https://example.test/"), "the text around a secret is kept");
});

test("a value shorter than 8 characters is not treated as a secret (it would mangle normal words)", () => {
  assert.equal(maskPreview("the word secret1 stays", ["secret1"]), "the word secret1 stays");
});

test("the known key patterns are masked without being told the value", () => {
  const out = maskPreview(`a ${GITHUB} b ${OPENAI} c ${["AKIA", "ABCDEFGHIJKLMNOP"].join("")} d`, []);
  assert.equal(out, `a ${MASKED} b ${MASKED} c ${MASKED} d`);
});

/** GitHub's stateless installation token (ghs_APPID_JWT), built here: no token-shaped literal is committed. */
function statelessToken(appID: number): string {
  const enc = (text: string): string => Buffer.from(text).toString("base64url");
  const header = enc('{"alg":"RS256","typ":"JWT"}');
  const payload = enc(`{"app_id":${appID},"installation_id":77,"exp":1900000000,"jti":"${"a1-_".repeat(30)}"}`);
  const sig = Buffer.from("\xfb\xff\xbe".repeat(86), "latin1").toString("base64url");
  return `ghs_${appID}_${header}.${payload}.${sig}`;
}

test("a stateless installation token is masked whole without being told the value", () => {
  const token = statelessToken(1234567);
  const out = maskPreview(`GH_TOKEN=${token} and then`, []);
  assert.equal(out, "GH_TOKEN=[MASKED] and then");
  const [, , jwt = ""] = token.split("_");
  for (const part of jwt.split(".")) assert.ok(!out.includes(part.slice(0, 12)), out);
});

test("comments, pull request text and the added-lines scan see a stateless installation token too", () => {
  const token = statelessToken(42);
  assert.ok(hasSecret(`added: ${token}`));
  assert.equal(redact(`token ${token}, then`), "token [REDACTED], then");
});

test("one marker only: what util.redact replaced is shown as [MASKED] too", () => {
  const out = maskPreview(`key ${KEY} and ${GITHUB}`, [KEY]);
  assert.equal(out, "key [MASKED] and [MASKED]");
});

test("a 40-hex commit SHA is not masked, on purpose", () => {
  const sha = "2b5ea42bd54aa500fdd9f5c2b1ade43520a87356";
  assert.equal(maskPreview(`commit ${sha}`, []), `commit ${sha}`);
});

test("plain text passes through unchanged, including newlines and tabs", () => {
  assert.equal(maskPreview("line one\n\tline two", []), "line one\n\tline two");
});

test("a preview is cut to 500 characters and says how much was cut", () => {
  const out = maskPreview("x".repeat(PREVIEW_CHARS + 120), []);
  assert.equal(out.slice(0, PREVIEW_CHARS), "x".repeat(PREVIEW_CHARS));
  assert.match(out.slice(PREVIEW_CHARS), /^…\[120 more characters\]$/);
});

test("a short text is not marked as cut", () => {
  assert.ok(!maskPreview("short", []).includes("more characters"));
});

test("the mask marker is one fixed string", () => {
  assert.equal(MASKED, "[MASKED]");
});

test("NAME=value with a sensitive name keeps the name, masks the value, and keeps `export`", () => {
  assert.equal(maskPreview("export GITHUB_TOKEN=abc123", []), "export GITHUB_TOKEN=[MASKED]");
  assert.equal(maskPreview("DB_PASSWORD=hunter2", []), "DB_PASSWORD=[MASKED]");
  assert.equal(maskPreview("passwd=x y", []), "passwd=[MASKED] y");
});

test("every sensitive word is recognised, in any case", () => {
  for (const name of ["API_KEY", "apikey", "AUTH_TOKEN", "client_secret", "DB_PASSWORD", "DB_PASSWD", "AWS_CREDENTIALS", "PRIVATE_KEY", "ApiKey"]) {
    assert.equal(maskPreview(`${name}=v4lu3`, []), `${name}=${MASKED}`, name);
  }
});

test("an assignment in the middle of a command is masked, and the rest of the command is kept", () => {
  assert.equal(maskPreview("GH_TOKEN=abc123 gh pr list --limit 5", []), "GH_TOKEN=[MASKED] gh pr list --limit 5");
});

test("a quoted value is masked whole, spaces and escaped quotes included", () => {
  assert.equal(maskPreview('SECRET="a b \\"c\\" d" next', []), "SECRET=[MASKED] next");
  assert.equal(maskPreview("SECRET='a b c' next", []), "SECRET=[MASKED] next");
});

test("a flag with a sensitive name has its value masked, with = or a space", () => {
  assert.equal(maskPreview("tool --password=abc123 --verbose", []), "tool --password=[MASKED] --verbose");
  assert.equal(maskPreview("tool --api-key abc123 --verbose", []), "tool --api-key [MASKED] --verbose");
});

test("a YAML-style `name: value` line is masked, the name stays", () => {
  assert.equal(maskPreview("db:\n  password: hunter2\n  host: db.test", []), "db:\n  password: [MASKED]\n  host: db.test");
  assert.equal(maskPreview("- token: abc123", []), "- token: [MASKED]");
});

test("a JSON or dict entry with a sensitive key keeps the key and masks the value", () => {
  assert.equal(
    maskPreview('{"api_key":"abc123","name":"x","n":1}', []),
    '{"api_key":"[MASKED]","name":"x","n":1}',
  );
  assert.equal(maskPreview("{'password': 'abc 123', 'ok': true}", []), "{'password': '[MASKED]', 'ok': true}");
  assert.equal(maskPreview('{"secret": 12345}', []), '{"secret": [MASKED]}');
});

test("near misses: names without a sensitive word, prose, and a sensitive word with no assignment", () => {
  for (const text of [
    "PATH=/usr/bin:/bin",
    "NAME=value",
    "LANG=en_US.UTF-8",
    "host: db.test",
    "the key to this is a short test",
    "rotate your token regularly",
    "see password policy: it is in the wiki",
    '{"name":"x","count":3}',
  ]) {
    assert.equal(maskPreview(text, []), text);
  }
});

test("three or more NAME=value lines are a dotenv block: every value is masked", () => {
  const out = maskPreview("NODE_ENV=production\nPORT=8080\nexport DATABASE_URL=postgres://db/app\nDEBUG=1", []);
  assert.equal(out, `NODE_ENV=${MASKED}\nPORT=${MASKED}\nexport DATABASE_URL=${MASKED}\nDEBUG=${MASKED}`);
});

test("near misses: two such lines are not a block, nor are lower-case assignments or an indented script", () => {
  for (const text of ["NODE_ENV=production\nPORT=8080", "a=1\nb=2\nc=3\nd=4", "  X=1\n  Y=2\n  Z=3"]) {
    assert.equal(maskPreview(text, []), text);
  }
});

test("a dotenv block inside other output is masked, the other lines are kept", () => {
  const out = maskPreview("$ cat .env\nA=1\nB=2\nC=3\n$ echo done", []);
  assert.equal(out, `$ cat .env\nA=${MASKED}\nB=${MASKED}\nC=${MASKED}\n$ echo done`);
});

test("an Authorization header is masked, in a command, a log line or on its own", () => {
  assert.equal(maskPreview(`curl -H "Authorization: Bearer ${PASSWORD}" https://x.test`, []), 'curl -H "Authorization: [MASKED]" https://x.test');
  assert.equal(maskPreview("> authorization: Basic dXNlcjpwYXNz", []), "> authorization: [MASKED]");
  assert.equal(maskPreview("Proxy-Authorization: Basic dXNlcjpwYXNz", []), "Proxy-Authorization: [MASKED]");
});

test("a header named for a secret is masked inside the quotes of a command", () => {
  assert.equal(maskPreview("curl -H 'X-Api-Key: abc123' https://x.test", []), "curl -H 'X-Api-Key: [MASKED]' https://x.test");
  assert.equal(maskPreview('curl -H "Cookie: sid=abc123; theme=dark" https://x.test', []), 'curl -H "Cookie: [MASKED]" https://x.test');
  assert.equal(maskPreview("curl -H 'Accept: application/json' https://x.test", []), "curl -H 'Accept: application/json' https://x.test");
});

test("a Bearer token is masked wherever it appears", () => {
  assert.equal(maskPreview("token is Bearer abcdefgh12345.x-y_z, ok", []), "token is Bearer [MASKED], ok");
  assert.equal(maskPreview("bearer abcdefgh12345", []), "bearer [MASKED]");
});

test("near misses: the word Bearer in prose", () => {
  for (const text of ["Bearer of bad news", "a Bearer\nwith a newline", "bearer: short"]) {
    assert.equal(maskPreview(text, []), text);
  }
});

test("a JWT is masked", () => {
  const jwt = [invented("eyJ"), invented("eyJ"), invented("")].join(".");
  assert.equal(maskPreview(`id_token ${jwt} end`, []), `id_token ${MASKED} end`);
});

test("near misses: eyJ without three segments, and a dotted version number", () => {
  for (const text of ["eyJhbGciOiJIUzI1NiJ9", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NSJ9", "version 1.2.3.4"]) {
    assert.equal(maskPreview(text, []), text);
  }
});

test("URL user-info (user:password@) is masked, host and path are kept", () => {
  assert.equal(maskPreview("git clone https://me:s3cr3t@github.test/org/repo.git", []), `git clone https://${MASKED}@github.test/org/repo.git`);
  assert.equal(maskPreview("DB at postgres://app:p@ss@db:5432/x", []), `DB at postgres://${MASKED}@db:5432/x`);
});

test("near misses: a URL with a port, an scp-style address, a URL with no user-info", () => {
  for (const text of ["http://localhost:8080/path", "git@github.com:org/repo.git", "https://github.test/a/b", "ssh://git@github.test/a/b"]) {
    assert.equal(maskPreview(text, []), text);
  }
});

const PEM_BODY = Array.from({ length: 26 }, (_, i) => `MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQ${String(i).padStart(2, "0")}`).join("\n");
const pem = (kind: string): string => pemBlock(kind, PEM_BODY);

test("a private key block is masked whole, whatever its kind", () => {
  for (const kind of ["RSA PRIVATE KEY", "PRIVATE KEY", "OPENSSH PRIVATE KEY", "EC PRIVATE KEY", "PGP PRIVATE KEY BLOCK"]) {
    const out = maskPreview(`before\n${pem(kind)}\nafter`, []);
    assert.equal(out, `before\n${MASKED}\nafter`, kind);
  }
});

test("a private key that starts before the 500-character cut and ends after it leaves no part of the body", () => {
  const out = maskPreview(`${"x".repeat(450)}\n${pem("RSA PRIVATE KEY")}\nafter`, []);
  assert.ok(!out.includes("MIIEvQ"), out);
  assert.ok(!out.includes("BEGIN"), out);
  assert.equal(out, `${"x".repeat(450)}\n${MASKED}\nafter`);
});

test("a private key that is never closed is masked to the end of the text", () => {
  const out = maskPreview(`$ cat key\n${pem("PRIVATE KEY").split("\n-----END")[0]}`, []);
  assert.equal(out, `$ cat key\n${MASKED}`);
});

test("a private key inside JSON (newlines escaped as backslash-n) is masked whole", () => {
  const json = JSON.stringify({ content: pem("RSA PRIVATE KEY"), n: 1 });
  const out = maskPreview(json, []);
  assert.ok(!out.includes("MIIEvQ"), out);
  assert.equal(out, `{"content":"${MASKED}","n":1}`);
});

test("near misses: a public key and a certificate are not secrets", () => {
  for (const kind of ["PUBLIC KEY", "CERTIFICATE"]) {
    const text = pem(kind);
    assert.equal(maskPreview(text, []).slice(0, 40), text.slice(0, 40), kind);
    assert.ok(!maskPreview(text, []).includes(MASKED), kind);
  }
});

test("an invisible character inside a key does not hide it from the patterns", () => {
  const out = maskPreview("ghp_​abcdefghijklmnopqrstuvwx", []);
  assert.equal(out, MASKED);
});

test("control characters are removed, tabs and newlines stay", () => {
  assert.equal(maskPreview("a\u0000b\u001b[31mc\td\ne", []), "ab[31mc\td\ne");
});

test("only the start of a very long text is read, and a secret at the end of that window is not shown as a fragment", () => {
  // a private key that closes ten characters before the end of the window, then a secret straddling that end: the key
  // collapses to a marker, so without the back-off the secret's first characters would head the preview
  const block = pemBlock("PRIVATE KEY", "A".repeat(MASK_WINDOW_CHARS - 10 - pemBlock("PRIVATE KEY", "").length));
  assert.equal(block.length, MASK_WINDOW_CHARS - 10);
  const out = maskPreview(`${block}\n${KEY}${"z".repeat(5000)}`, [KEY]);
  assert.ok(!out.includes(KEY.slice(0, 8)), `no fragment of the secret: ${out}`);
  assert.ok(out.startsWith(MASKED));
  assert.match(out, /more characters\]$/);
});

test("masking is idempotent: masking a preview again changes nothing", () => {
  const text = `GH_TOKEN=abc123 gh x\nAuthorization: Bearer abcdefgh12345\n${pem("PRIVATE KEY")}\nhttps://a:b@c.test`;
  const once = maskPreview(text, []);
  assert.equal(maskPreview(once, []), once);
});

// The masker runs on text an agent controls: no input may make it slow.
test("long runs of name characters are masked in time that does not grow with the square of the length", () => {
  const hostile: Record<string, string> = {
    "dotted words": "a.".repeat(32000),
    "hyphenated words": "a-".repeat(32000),
    "flags": "--a".repeat(21000),
    "JWT starts": "eyJ-".repeat(16000),
    "scheme characters": `${"a.".repeat(30000)}://x:y@h`,
    "assignments inside assignments": "a=".repeat(32000),
    "sensitive assignments inside each other": "password=".repeat(7000),
    "colons": "a:".repeat(32000),
    "unquoted keys with values": "a: b ".repeat(12000),
    "line numbers": "1:".repeat(30000),
    "quoted entries": `"a":`.repeat(14000),
    "unclosed brackets": `"password": [`.repeat(4000),
  };
  for (const [name, text] of Object.entries(hostile)) {
    const started = performance.now();
    maskPreview(text, []);
    const took = performance.now() - started;
    assert.ok(took < 500, `${name}: ${Math.round(took)} ms for ${text.length} characters`);
  }
});

test("a name longer than any real one still has its secret value masked when it ends in a sensitive word", () => {
  const name = `${"A".repeat(100)}_TOKEN`;
  assert.equal(maskPreview(`${name}=abc123`, []), `${name}=${MASKED}`);
});

test("a sensitive assignment inside a value is masked: the outer name is not a reason to skip it", () => {
  for (const [text, expected] of [
    ['curl -d "user=bob&password=S3CRETvalue" https://x', "S3CRETvalue"],
    ['curl "https://api/x?format=json&api_key=S3CRETvalue"', "S3CRETvalue"],
    ["Server=db;Database=x;Password=S3CRETvalue;", "S3CRETvalue"],
    ['client = Client(api_key="S3CRETvalue")', "S3CRETvalue"],
    ["FOO=1 BAR=2,token=S3CRETvalue", "S3CRETvalue"],
  ] as const) {
    const out = maskPreview(text, []);
    assert.ok(!out.includes(expected), `${text} -> ${out}`);
  }
  assert.equal(maskPreview("user=bob&password=S3CRET", []), `user=bob&password=${MASKED}`, "what is around it is kept");
});

test("a line number in front of a line (the read tool, grep -n) does not hide a YAML or dotenv line", () => {
  assert.equal(maskPreview("3:   password: S3CRETvalue", []), `3:   password: ${MASKED}`);
  assert.equal(maskPreview("src/app.yml:12:  api_key: S3CRETvalue", []), `src/app.yml:12:  api_key: ${MASKED}`);
  assert.equal(maskPreview("src/app.yml-13-  token: S3CRETvalue", []), `src/app.yml-13-  token: ${MASKED}`);
  const out = maskPreview("1: DB_HOST=db\n2: DB_USER=me\n3: DB_PORT=5432", []);
  assert.ok(!/=(db|me|5432)/.test(out), `a dotenv block behind line numbers: ${out}`);
});

test("a JavaScript object, a log line and a config fragment: a key with no quotes", () => {
  assert.equal(maskPreview("{ password: 'S3CRETvalue', user: 'bob' }", []), `{ password: '${MASKED}', user: 'bob' }`);
  assert.ok(!maskPreview("login failed, token: S3CRETvalue next", []).includes("S3CRETvalue"));
});

test("an empty user in a URL (Redis) does not hide the password", () => {
  assert.equal(maskPreview("redis://:S3CRETvalue@localhost:6379/0", []), `redis://${MASKED}@localhost:6379/0`);
  assert.equal(maskPreview("redis://default:S3CRETvalue@h", []), `redis://${MASKED}@h`);
});

test("more names that hold a secret: DB_PASS, a passphrase, pwd, AUTH, a session id, curl -u", () => {
  for (const text of [
    "DB_PASS=S3CRETvalue",
    "SSH_PASSPHRASE=S3CRETvalue",
    "--passphrase S3CRETvalue",
    "pwd=S3CRETvalue",
    "AUTH=S3CRETvalue",
    "sessionid=S3CRETvalue",
    `curl -u admin:${PASSWORD} https://x.test`,
    `curl --user admin:${PASSWORD} https://x.test`,
  ]) {
    assert.ok(!maskPreview(text, []).includes(PASSWORD), text);
  }
});

test("names that only look like secret names are left alone: passed, bypass, author, sudo -u, git push -u", () => {
  for (const text of ["tests passed=12", "bypass=on", "author: bob", "sudo -u abox ls", "git push -u origin main", "compass=north", "authority=local"]) {
    assert.equal(maskPreview(text, []), text);
  }
});

test("JSON entries: a list or an object under a sensitive key is masked whole, a sensitive key inside any object is found", () => {
  assert.ok(!maskPreview('{"credentials": {"user":"u","pass":"S3CRETvalue"}}', []).includes("S3CRETvalue"));
  assert.ok(!/b2|c3/.test(maskPreview('{"api_keys": ["a1","b2","c3"]}', [])));
  assert.ok(!maskPreview('{"db": {"password":"S3CRETvalue"}}', []).includes("S3CRETvalue"));
  assert.equal(maskPreview('{"name": "x", "token": "S3CRETvalue"}', []), `{"name": "x", "token": "${MASKED}"}`);
});

test("a repository name is not a key: task-manager-frontend keeps its letters (the sk- pattern starts at a word boundary)", () => {
  assert.equal(maskPreview("repo o/task-manager-frontend-extra", []), "repo o/task-manager-frontend-extra");
  assert.ok(!maskPreview(`key ${OPENAI} here`, []).includes(OPENAI), "a real key is still masked");
  assert.ok(!maskPreview(`OPENAI=${OPENAI}`, []).includes(OPENAI));
});

test("hasSecret finds an exact value of 8 characters or more, not a shorter one", () => {
  const plain = "staging-sandbox-7731";
  assert.equal(hasSecret(`the mode is ${plain}`), false, "no pattern knows it");
  assert.equal(hasSecret(`the mode is ${plain}`, [plain]), true);
  assert.equal(hasSecret("the mode is dev", ["dev"]), false);
  assert.equal(hasSecret("nothing here", [plain]), false);
});

test("maskText: the preview's rules over the whole text, no window and no cut", () => {
  const long = `${"x".repeat(MASK_WINDOW_CHARS * 2)}\napi_key=S3CRETvalue\n${KEY}\n`;
  const out = maskText(long, [KEY]);
  assert.ok(!out.includes("S3CRETvalue") && !out.includes(KEY), "past the preview's window too");
  assert.equal(out.length, long.length - "S3CRETvalue".length - KEY.length + 2 * MASKED.length, "nothing cut");
  assert.equal(maskText("a\r\nb\u200bc", []), "a\nbc", "invisible characters and CRLF, as a preview");
});

test("maskText: a private key keeps its line count", () => {
  const pem = ["before", pemBlock("RSA PRIVATE KEY", "MIIEabc\ndef"), "after"].join("\n");
  const out = maskText(pem, []);
  assert.equal(out.split("\n").length, pem.split("\n").length);
  assert.ok(!out.includes("MIIEabc") && out.startsWith(`before\n${MASKED}\n`) && out.endsWith("\nafter"), out);
});

const fileDiff = (path: string, lines: string[]): string =>
  [`diff --git a/${path} b/${path}`, "index 1111111..2222222 100644", `--- a/${path}`, `+++ b/${path}`, `@@ -1,${lines.length} +1,${lines.length} @@`, ...lines].join("\n") + "\n";

test("maskDiff: an added, removed or context line is masked as the line it is, its prefix kept", () => {
  const diff = fileDiff("config.yml", [" name: web", "-password: old-S3CRET", "+password: new-S3CRET", "+API_KEY=abc123def", "   token: deep-S3CRET"]);
  const out = maskDiff(diff, []);
  assert.ok(!/S3CRET|abc123def/.test(out), out);
  assert.match(out, /^-password: \[MASKED\]$/m);
  assert.match(out, /^\+password: \[MASKED\]$/m);
  assert.match(out, /^ {3}token: \[MASKED\]$/m, "a context line's YAML, its indentation kept");
  assert.match(out, /^ name: web$/m, "a plain line is left alone");
  assert.equal(out.split("\n").length, diff.split("\n").length);
  assert.ok(out.startsWith("diff --git a/config.yml b/config.yml\nindex 1111111..2222222 100644\n--- a/config.yml\n+++ b/config.yml\n@@ "), "the headers as they were");
});

test("maskDiff: a .env file's three lines are masked whatever their names; the rule counts per file", () => {
  const env = fileDiff(".env", ["+HOST=db.internal", "+PORT=5432", "+DATABASE_URL=postgres://u@h/d"]);
  const two = fileDiff("Makefile", ["+CC=gcc", "+CFLAGS=-O2"]);
  const out = maskDiff(env + two, []);
  assert.match(out, /^\+HOST=\[MASKED\]$/m);
  assert.match(out, /^\+PORT=\[MASKED\]$/m);
  assert.match(out, /^\+CC=gcc$/m, "two lines in another file are not a dotenv file");
  assert.match(out, /^\+CFLAGS=-O2$/m);
});

test("maskDiff: a private key in a removed file keeps the diff's lines; an exact value anywhere", () => {
  const diff = fileDiff("id_rsa", pemBlock("OPENSSH PRIVATE KEY", "one line of it").split("\n").map((line) => `-${line}`)) + fileDiff("x.txt", [` the value is ${KEY}`]);
  const out = maskDiff(diff, [KEY]);
  assert.ok(!out.includes("one line") && !out.includes(KEY), out);
  assert.equal(out.split("\n").length, diff.split("\n").length);
  assert.match(out, /^-\[MASKED\]$/m);
  assert.match(out, /^diff --git a\/x\.txt b\/x\.txt$/m, "the next file starts where it did");
});

test("maskDiff: a secret that spans lines changes a file's line count, and that file is masked whole", () => {
  const multi = "first-line-S3CRET\nsecond-line-S3CRET";
  const diff = fileDiff("k.txt", ["+first-line-S3CRET", "+second-line-S3CRET"]) + fileDiff("y.txt", ["+fine"]);
  const out = maskDiff(diff.replace("+first-line-S3CRET\n+second-line-S3CRET", `+${multi}`), [multi]);
  assert.ok(!out.includes("S3CRET"), out);
  assert.match(out, /^\+fine$/m);
});

test("maskDiff: a long file is masked to its end (no 500-character cut)", () => {
  const lines = Array.from({ length: 2000 }, (_, i) => `+line ${i} of ordinary text`);
  lines.push("+password = S3CRETvalue");
  const out = maskDiff(fileDiff("big.txt", lines), []);
  assert.ok(out.includes("+line 1999 of ordinary text") && !out.includes("S3CRETvalue"));
});
