// tests/lib/github-api.mjs DIR: the shell suites' fake GitHub API (tests/lib/github-server.sh points the github
// extension's service at it with ABOX_GITHUB_API). It listens on 127.0.0.1 (a port of its own, written to DIR/port),
// logs each call to TEST_LOG as `github METHOD PATH` (never a token), and reads the suite's knobs from DIR/api.json at
// each call (github_server_env):
//
//   GH_LOGIN (abox-test-bot), GH_SCOPES (repo, workflow), GH_TOKEN_EXPIRES: GET /user and its headers;
//   GH_UNAUTHORIZED=1: GET /user answers 401 (GH_UNAUTHORIZED_ONCE=1: only the first time);
//   GH_USER_REPOS: GET /user/repos, a line a repository (PUSH<tab>OWNER/NAME); GH_USER_REPOS_FAIL=1: a 403;
//   GH_REPO_OWNER (some-other-owner), GH_DEFAULT_BRANCH (main), GH_REPO_404=1: GET /repos/O/R.
//
// Any other GET answers an empty list, any other write an empty object, GraphQL an empty repository.
import { appendFileSync, existsSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { join } from "node:path";

const dir = process.argv[2];
if (!dir) {
  process.stderr.write("usage: github-api.mjs DIR\n");
  process.exit(2);
}
let rejected = false;

const server = createServer((req, res) => {
  req.resume();
  req.on("end", () => {
    const knobs = existsSync(join(dir, "api.json")) ? JSON.parse(readFileSync(join(dir, "api.json"), "utf8")) : {};
    const url = new URL(req.url ?? "/", "http://127.0.0.1");
    const path = url.pathname + url.search;
    if (process.env.TEST_LOG) appendFileSync(process.env.TEST_LOG, `github ${req.method} ${path}\n`);
    const send = (status, body, headers = {}) => {
      const data = JSON.stringify(body);
      res.writeHead(status, { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(data), ...headers });
      res.end(data);
    };
    const fail = (status, message) => send(status, { message, status: String(status) });
    if (req.method === "GET" && url.pathname === "/user") {
      if (knobs.GH_UNAUTHORIZED === "1" && !(knobs.GH_UNAUTHORIZED_ONCE === "1" && rejected)) {
        rejected = true;
        return fail(401, "Bad credentials");
      }
      return send(200, { login: knobs.GH_LOGIN ?? "abox-test-bot" }, {
        "X-OAuth-Scopes": knobs.GH_SCOPES ?? "repo, workflow",
        ...(knobs.GH_TOKEN_EXPIRES ? { "GitHub-Authentication-Token-Expiration": knobs.GH_TOKEN_EXPIRES } : {}),
      });
    }
    if (req.method === "GET" && url.pathname === "/user/repos") {
      if (knobs.GH_USER_REPOS_FAIL === "1") return fail(403, "Resource not accessible by personal access token");
      if (url.searchParams.get("page") !== "1") return send(200, []);
      const repos = (knobs.GH_USER_REPOS ?? "").split("\n").filter(Boolean).map((line) => {
        const [push, fullName] = line.split("\t");
        return { full_name: fullName, default_branch: "main", private: false, permissions: { push: push === "true" } };
      });
      return send(200, repos);
    }
    if (req.method === "GET" && /^\/repos\/[^/]+\/[^/]+$/.test(url.pathname)) {
      if (knobs.GH_REPO_404 === "1") return fail(404, "Not Found");
      return send(200, {
        full_name: url.pathname.slice("/repos/".length),
        default_branch: knobs.GH_DEFAULT_BRANCH ?? "main",
        private: false,
        owner: { login: knobs.GH_REPO_OWNER ?? "some-other-owner" },
      });
    }
    if (req.method === "POST" && url.pathname === "/graphql") return send(200, { data: { repository: {} } });
    return req.method === "GET" ? send(200, []) : send(201, {});
  });
});

server.listen(0, "127.0.0.1", () => writeFileSync(join(dir, "port"), String(server.address().port)));
process.on("SIGTERM", () => server.close(() => process.exit(0)));
