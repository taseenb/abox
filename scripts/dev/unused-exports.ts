/**
 * Lists the TypeScript exports that nothing imports, not even a test: each one is unexported or removed. A
 * development tool, not a gate: `cd runner && npx tsx ../scripts/dev/unused-exports.ts` (it reads runner's two
 * projects, tsconfig.json and tsconfig.pages.json, and web/tsconfig.json, whose imports of the runner's types count).
 * An export kept on purpose (one a runtime reads by name) is listed in KEEP with its reason.
 */
import { createRequire } from "node:module";
import { dirname, join, relative } from "node:path";
import type * as TS from "typescript";

const RUNNER = join(import.meta.dirname, "..", "..", "runner");
const ROOT = dirname(RUNNER);
const ts: typeof TS = createRequire(join(RUNNER, "package.json"))("typescript");

// Exports read by something other than an import: an extension's entry (abox reads its exports by name), the
// contracts' kit (an outside extension imports it) and its copies, the extensions' test helpers (copies too), the
// types that only the type check compares, Memory's code (its tests are the user's to run).
const KEEP = [/^(extensions|examples)\/[^/]+\/main\.ts:/, /(^|\/)contracts\//, /^extensions\/[^/]+\/test\//,
  /^web\/kit\/reads\.check\.ts:/, /^extensions\/hindsight\//];

function load(dir: string, project: string): TS.Program {
  const config = ts.readConfigFile(join(dir, project), ts.sys.readFile);
  const parsed = ts.parseJsonConfigFileContent(config.config, ts.sys, dir);
  return ts.createProgram(parsed.fileNames, parsed.options);
}

const ours = (f: TS.SourceFile) => !f.isDeclarationFile && !f.fileName.includes("node_modules") &&
  !f.fileName.includes("/testdata/");
const keyOf = (s: TS.Symbol) => {
  const file = s.declarations?.[0]?.getSourceFile().fileName;
  return file ? `${relative(ROOT, file)}:${s.name}` : undefined;
};

const programs = [load(RUNNER, "tsconfig.json"), load(RUNNER, "tsconfig.pages.json"), load(join(ROOT, "web"), "tsconfig.json")];
const used = new Set<string>();
for (const program of programs) {
  const checker = program.getTypeChecker();
  const resolve = (s: TS.Symbol | undefined) => s && s.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(s) : s;
  for (const file of program.getSourceFiles().filter(ours)) {
    const mark = (node: TS.Node) => {
      const s = resolve(checker.getSymbolAtLocation(node));
      const key = s && keyOf(s);
      // a use in the file that declares it does not need the export
      if (key && !key.startsWith(`${relative(ROOT, file.fileName)}:`)) used.add(key);
    };
    const visit = (node: TS.Node): void => {
      if (ts.isImportSpecifier(node) || ts.isExportSpecifier(node)) mark(node.name);
      else if (ts.isImportClause(node) && node.name) mark(node.name);
      else if (ts.isPropertyAccessExpression(node)) mark(node.name); // ns.member through `import * as ns`
      else if (ts.isQualifiedName(node)) mark(node.right);
      else if (ts.isImportTypeNode(node) && node.qualifier) mark(node.qualifier);
      else if (ts.isBindingElement(node) && ts.isObjectBindingPattern(node.parent)) {
        // `const { x } = await import(...)`
        const name = (node.propertyName ?? node.name).getText();
        const s = checker.getTypeAtLocation(node.parent).getProperty(name);
        const key = s && keyOf(resolve(s)!);
        if (key && !key.startsWith(`${relative(ROOT, file.fileName)}:`)) used.add(key);
      }
      ts.forEachChild(node, visit);
    };
    visit(file);
  }
}

const found = new Set<string>();
for (const program of programs.slice(0, 2)) {
  const checker = program.getTypeChecker();
  for (const file of program.getSourceFiles().filter(ours)) {
    if (/\.test\.ts$/.test(file.fileName) || relative(ROOT, file.fileName).startsWith("runner/test/")) continue;
    const mod = checker.getSymbolAtLocation(file);
    if (!mod) continue;
    for (const exp of checker.getExportsOfModule(mod)) {
      const s = exp.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(exp) : exp;
      if (s.declarations?.[0]?.getSourceFile() !== file) continue; // a re-export: judged where it is declared
      const key = keyOf(s);
      if (key && !used.has(key) && !KEEP.some((re) => re.test(key))) found.add(key);
    }
  }
}
for (const line of [...found].sort()) console.log(line);
process.exitCode = found.size ? 1 : 0;
