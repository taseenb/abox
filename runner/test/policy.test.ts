import { test } from "node:test";
import assert from "node:assert/strict";

import { isGuardedPath, isProtectedLink, protectedList } from "../src/run/policy.js";

test("the core's protected paths hold the other hosts' CI files", () => {
  for (const path of [".gitlab-ci.yml", ".gitlab/CODEOWNERS", ".gitlab/ci/build.yml", ".forgejo/workflows/ci.yml", ".gitea/workflows/ci.yml", ".woodpecker/build.yml", ".woodpecker.yml", ".circleci/config.yml", ".travis.yml", "Jenkinsfile", "ci/Jenkinsfile", "azure-pipelines.yml", "azure-pipelines-release.yml", ".azure-pipelines/build.yml"]) {
    assert.equal(isGuardedPath(path), true, path);
  }
  for (const path of [".gitlab-ci.yml.bak", "src/.gitlab-ci.yml", ".forgejo/README.md", ".gitea/issue_template.md", ".woodpeckerish", "docs/Jenkinsfile.md", "src/azure-pipelines.yml"]) {
    assert.equal(isGuardedPath(path), false, path);
  }
  assert.equal(isProtectedLink(".gitlab"), true);
  assert.equal(isProtectedLink(".forgejo"), true);
  assert.equal(isProtectedLink("src"), false);
});

test("a repo host's protected globs add to the core's", () => {
  const extra = ["ci/*.yml", "**/OWNERS", "pipelines/"];
  assert.equal(isGuardedPath("ci/build.yml", extra), true);
  assert.equal(isGuardedPath("ci/sub/build.yml", extra), false);
  assert.equal(isGuardedPath("a/b/OWNERS", extra), true);
  assert.equal(isGuardedPath("OWNERS", extra), true);
  assert.equal(isGuardedPath("pipelines/x/y.yml", extra), true);
  assert.equal(isGuardedPath("ci/build.yml"), false);
  assert.equal(isProtectedLink("pipelines", extra), true);
  assert.match(protectedList(extra), /`\.gitlab-ci\.yml`, .*`ci\/\*\.yml`, `\*\*\/OWNERS`, `pipelines\/`$/);
});
