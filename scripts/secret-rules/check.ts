// The runner's half of the rules' generator (cli/internal/secret/rulesgen_test.go, run by scripts/secret-rules.sh):
// compile each rule of RULES with the runner's own engine and answer each vector of VECTORS ({rule, text}). It prints
// {"errors": {id: message}, "answers": [bool…]}.
//
//   runner/node_modules/.bin/tsx scripts/secret-rules/check.ts RULES VECTORS
import { readFileSync } from "node:fs";

import { compileRule, compileRules, ruleFinds, type RulesFile } from "../../runner/src/secretscan.js";

const [rulesPath, vectorsPath] = process.argv.slice(2);
if (!rulesPath || !vectorsPath) {
  process.stderr.write("usage: check.ts RULES VECTORS\n");
  process.exit(2);
}
const file = JSON.parse(readFileSync(rulesPath, "utf8")) as RulesFile;
const errors: Record<string, string> = {};
const readable = file.rules.filter((rule) => {
  try {
    compileRule(rule);
    return true;
  } catch (error) {
    errors[rule.id] = (error instanceof Error ? error.message : String(error)).split("\n")[0];
    return false;
  }
});
const set = compileRules({ ...file, rules: readable });
const vectors = JSON.parse(readFileSync(vectorsPath, "utf8")) as Array<{ rule: string; text: string }>;
const answers = vectors.map((v) => (errors[v.rule] === undefined ? ruleFinds(set, v.rule, v.text) : false));
process.stdout.write(JSON.stringify({ errors, answers }));
