/**
 * The scheduler's pure parts: triage's `areas` as agentd reads them, and `decide()`, which runs a build now only when
 * it overlaps neither the repository's runs in flight nor a hot file.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { AREAS_MAX, normaliseAreas, parseVerdict, WHOLE_REPOSITORY } from "../src/run/verdict.js";
import { correctionNamesAreas, decide, isHot, othersOf, overlaps, type OtherRun } from "../src/daemon/schedule.js";
import type { Deps } from "../src/daemon/deps.js";
import type { ActiveRun } from "../src/state.js";

test("areas: missing, not a list or all dropped is none; each entry normalised", () => {
  assert.deepEqual(normaliseAreas(undefined), []);
  assert.deepEqual(normaliseAreas("src"), []);
  assert.deepEqual(normaliseAreas({ 0: "src" }), []);
  assert.deepEqual(normaliseAreas([7, null, ["src"]]), []);
  assert.deepEqual(
    normaliseAreas([" src/api/ ", "./docs", "lib\\util.ts", "././a/b//", "src/api", "src/*.ts", "pkg/web/**/x.ts", "a?b/c", "[x]"]),
    ["src/api", "docs", "lib/util.ts", "a/b", "src", "pkg/web", "."],
  );
  // a leading `/` is the repository's root; `..`, a control character or a long entry is doubt: the whole repository,
  // never a silent drop
  assert.deepEqual(normaliseAreas(["/src/api", "ok"]), ["src/api", "ok"]);
  for (const doubt of ["../etc", "a/../b", "a\u0000b", "a\nb", "x".repeat(201)]) {
    assert.deepEqual(normaliseAreas([doubt, "ok"]), [WHOLE_REPOSITORY, "ok"], JSON.stringify(doubt));
  }
  assert.deepEqual(normaliseAreas(["`src/api`", '"docs/"', "'lib'", "a`b"]), ["src/api", "docs", "lib", "ab"]);
  assert.deepEqual(normaliseAreas(["."]), [WHOLE_REPOSITORY]);
  assert.deepEqual(normaliseAreas([""]), [WHOLE_REPOSITORY]);
  assert.deepEqual(normaliseAreas(["*"]), [WHOLE_REPOSITORY]);
  assert.deepEqual(normaliseAreas(["a..b/c"]), ["a..b/c"]);
});

test("areas: more than 40 entries is the whole repository, never cut", () => {
  const many = Array.from({ length: AREAS_MAX + 1 }, (_, i) => `pkg/p${i}`);
  assert.deepEqual(normaliseAreas(many), [WHOLE_REPOSITORY]);
  assert.equal(normaliseAreas(many.slice(0, AREAS_MAX)).length, AREAS_MAX);
});

test("the verdict carries its areas; an old verdict has none", () => {
  const base = { actionable: true, confidence: 0.9, summary: "s", reason: "", questions: [], plan: [], risk: "low" };
  assert.deepEqual(parseVerdict(JSON.stringify({ ...base, areas: ["src/api/", "docs"] })).areas, ["src/api", "docs"]);
  assert.deepEqual(parseVerdict(JSON.stringify(base)).areas, []);
  assert.deepEqual(parseVerdict(JSON.stringify({ ...base, areas: "src" })).areas, []);
});

test("overlaps: equal, or a directory prefix at a / boundary, either way; `.` overlaps everything", () => {
  assert.ok(overlaps("src/api", "src/api"));
  assert.ok(overlaps("src/api", "src/api/users.ts"));
  assert.ok(overlaps("src/api/users.ts", "src/api"));
  assert.ok(!overlaps("src/api", "src/apix"));
  assert.ok(!overlaps("src/apix/a.ts", "src/api"));
  assert.ok(overlaps(".", "README.md"));
  assert.ok(overlaps("docs", "."));
  assert.ok(overlaps("docs/", "docs/new.md"));
});

test("hot files: lockfiles and manifests anywhere, and anything under a migrations directory", () => {
  for (const path of ["package.json", "web/package-lock.json", "pnpm-lock.yaml", "go.mod", "cli/go.sum", "Cargo.lock", "requirements.txt", "requirements-dev.txt", "db/migrations/001.sql", "migrations"]) {
    assert.ok(isHot(path), path);
  }
  for (const path of ["src/package.ts", "docs/go.mod.md", "requirements.md", "src/migration.ts", "."]) assert.ok(!isHot(path), path);
});

const other = (issue: number, areas: string[], changes: OtherRun["changes"] = { paths: [] }): OtherRun => ({
  run_id: `r${issue}`,
  thread: `o/r#${issue}`,
  number: issue,
  areas,
  changes,
});

test("decide: disjoint areas and changes run now", () => {
  const decision = decide(["docs"], [other(1, ["src/api"], { paths: ["src/api/a.ts", "src/lib/"] })]);
  assert.equal(decision.decision, "run");
  assert.equal(decision.blocker, undefined);
});

test("decide: the candidate waits on no areas or the whole repository", () => {
  for (const areas of [[], ["."]]) {
    const decision = decide(areas, [other(1, ["src"])]);
    assert.equal(decision.decision, "wait", JSON.stringify(areas));
    assert.equal(decision.blocker, undefined);
  }
  assert.match(decide([], [other(1, ["src"])]).reason, /named no areas/);
  assert.match(decide(["."], [other(1, ["src"])]).reason, /whole repository/);
});

test("decide: an overlap with another run's areas or its changed paths waits, naming both paths", () => {
  const byAreas = decide(["src/api/users.ts"], [other(4, ["docs"]), other(12, ["src/api"])]);
  assert.equal(byAreas.decision, "wait");
  assert.deepEqual(byAreas.blocker, { run_id: "r12", thread: "o/r#12", number: 12, overlap: ["src/api/users.ts", "src/api"] });
  const byChanges = decide(["lib"], [other(12, ["src"], { paths: ["src/a.ts", "lib/b.ts"] })]);
  assert.deepEqual(byChanges.blocker, { run_id: "r12", thread: "o/r#12", number: 12, overlap: ["lib", "lib/b.ts"] });
  assert.equal(decide(["src"], [other(1, ["src/api/x.ts"])]).decision, "wait");
  assert.equal(decide(["src/api"], [other(1, ["."])]).decision, "wait");
});

test("decide: a hot file on either side waits", () => {
  assert.equal(decide(["package.json"], [other(1, ["docs"])]).decision, "wait");
  assert.equal(decide(["src"], [other(1, ["docs"], { paths: ["docs/a.md", "go.sum"] })]).decision, "wait");
  assert.equal(decide(["db/migrations"], [other(1, ["docs"])]).decision, "wait");
  assert.match(decide(["src"], [other(3, ["yarn.lock"])]).reason, /#3/);
});

test("decide: another run's unreadable or too many changes, or no areas, waits", () => {
  assert.equal(decide(["docs"], [other(1, ["src"], { failed: "the working tree is missing" })]).decision, "wait");
  assert.equal(decide(["docs"], [other(1, ["src"], { tooMany: true })]).decision, "wait");
  assert.equal(decide(["docs"], [other(1, [])]).decision, "wait");
});

test("decide: a run whose channel numbers no threads is named by its thread", () => {
  const unnumbered: OtherRun = { run_id: "r9", thread: "slack:C1/123.45", areas: [], changes: { paths: [] } };
  const decision = decide(["docs"], [unnumbered]);
  assert.equal(decision.reason, "run slack:C1/123.45 named no areas");
  assert.deepEqual(decision.blocker, { run_id: "r9", thread: "slack:C1/123.45" });
});

test("decide: with several others, one overlap is enough", () => {
  const decision = decide(["web"], [other(1, ["docs"]), other(2, ["cli"]), other(3, ["web/app.ts"])]);
  assert.equal(decision.decision, "wait");
  assert.equal(decision.blocker?.number, 3);
  assert.equal(decision.blocker?.thread, "o/r#3");
});

test("othersOf: the runs in a slot past their triage; not one waiting, in triage, or ending (its slot being released)", () => {
  const run = (issue: number, extra: Partial<ActiveRun>): ActiveRun =>
    ({ run_id: `r${issue}`, source: "github", thread: `o/r#${issue}`, repo: "o/r", number: issue, phase: "building", slot: issue, ...extra }) as ActiveRun;
  const all = [
    run(1, { areas: ["docs"] }),
    run(2, { phase: "waiting", areas: ["src"] }),
    run(3, { phase: "triaging" }),
    run(4, { phase: "triaging", areas: ["web"] }),
    run(5, { areas: ["cli"], ending: true }),
    run(6, { phase: "correcting" }),
  ];
  const d = { store: { list: () => all } } as unknown as Deps;
  assert.deepEqual(
    othersOf(d, all[0] as ActiveRun).map((other) => other.number),
    [4, 6],
  );
});

test("a correction names its areas when its repository runs several, or beside another run; alone on one slot not (code-5)", () => {
  const run = (issue: number, extra: Partial<ActiveRun> = {}): ActiveRun =>
    ({ run_id: `r${issue}`, source: "github", thread: `o/r#${issue}`, repo: "o/r", number: issue, phase: "building", slot: issue, ...extra }) as ActiveRun;
  const correction = run(1, { phase: "correcting", correction: true });
  const deps = (cap: number, all: ActiveRun[]) => ({ config: { repos: [], projects: [] }, store: { list: () => all, cap: () => cap } }) as unknown as Deps;
  assert.equal(correctionNamesAreas(deps(2, [correction]), correction), true);
  assert.equal(correctionNamesAreas(deps(4, [correction]), correction), true);
  assert.equal(correctionNamesAreas(deps(1, [correction]), correction), false);
  assert.equal(correctionNamesAreas(deps(1, [correction, run(2, { areas: ["src"] })]), correction), true);
  assert.equal(correctionNamesAreas(deps(1, [correction, run(2, { phase: "triaging" }), run(3, { phase: "waiting", areas: ["src"] })]), correction), false);
});
