// Offline validator for a harness's managed config: a JSONC parser plus the pinned upstream JSON schema
// (a harness's own check may exit 0 for invalid JSON). Usage: tsx src/configcheck.ts <file.jsonc> <schema.json>
import { readFileSync, realpathSync } from "node:fs";

import { Ajv2020 } from "ajv/dist/2020.js";
import { parse, printParseErrorCode, type ParseError } from "jsonc-parser";

interface JsonSchema {
  properties?: Record<string, unknown>;
  [key: string]: unknown;
}

function usage(): never {
  process.stderr.write("usage: configcheck <file.jsonc> <schema.json>\n");
  process.exit(2);
}

function findForbidden(value: unknown, path: string[] = []): string[] {
  if (!value || typeof value !== "object") return [];
  if (Array.isArray(value)) {
    return value.flatMap((item, index) => findForbidden(item, [...path, String(index)]));
  }
  const found: string[] = [];
  for (const [key, child] of Object.entries(value as Record<string, unknown>)) {
    const here = [...path, key];
    // A provider API key comes from the sealed credential, never from a config file.
    if (key === "apiKey") found.push(`${here.join(".")}: secrets must not live in config`);
    found.push(...findForbidden(child, here));
  }
  return found;
}

const MODELS_DEV_REF = "https://models.dev/model-schema.json#/$defs/Model";

function relaxExternalRefs(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(relaxExternalRefs);
  if (!value || typeof value !== "object") return value;
  const node = value as Record<string, unknown>;
  if (node.$ref === MODELS_DEV_REF) return { type: "string" };
  const out: Record<string, unknown> = {};
  for (const [key, child] of Object.entries(node)) out[key] = relaxExternalRefs(child);
  return out;
}

// checkConfig: the problems of the JSONC text (file names it in the lines) against the schema's text: the lines the
// command line prints on stderr, none when it is valid. A harness extension's smoke export imports it.
export function checkConfig(file: string, text: string, schemaText: string): string[] {
  let schema: JsonSchema;
  try {
    schema = JSON.parse(schemaText) as JsonSchema;
  } catch (error) {
    return [`${file}: cannot read the schema: ${error instanceof Error ? error.message : String(error)}`];
  }
  const parseErrors: ParseError[] = [];
  const value = parse(text, parseErrors, { allowTrailingComma: true, disallowComments: false });
  if (parseErrors.length > 0) {
    return parseErrors.map((error) => `${file}: JSONC parse error at offset ${error.offset}: ${printParseErrorCode(error.error)}`);
  }
  if (!value || typeof value !== "object" || Array.isArray(value)) return [`${file}: config root must be an object`];

  // The upstream schema's models.dev reference is an enum of every published model; abox accepts any admin-configured
  // identifier, so a plain string keeps validation offline.
  schema = relaxExternalRefs(schema) as JsonSchema;

  const ajv = new Ajv2020({ allErrors: true, strict: false, validateFormats: false });
  let validate;
  try {
    validate = ajv.compile(schema);
  } catch (error) {
    return [`could not compile the schema: ${error instanceof Error ? error.message : String(error)}`];
  }

  const problems: string[] = [];
  if (!validate(value)) {
    for (const error of validate.errors ?? []) {
      const where = error.instancePath ? error.instancePath.replace(/^\//, "").replace(/\//g, ".") : "(root)";
      problems.push(`${where}: ${error.message ?? "invalid"}`);
    }
  }
  problems.push(...findForbidden(value));
  if (problems.length === 0) return [];
  return [`${file}: schema validation failed`, ...problems.map((problem) => `  ${problem}`)];
}

function main(): void {
  const file = process.argv[2];
  const schemaFile = process.argv[3];
  if (!file || !schemaFile) usage();

  let text: string;
  let schemaText: string;
  try {
    text = readFileSync(file, "utf8");
  } catch (error) {
    process.stderr.write(`${file}: cannot read: ${error instanceof Error ? error.message : String(error)}\n`);
    process.exit(1);
  }
  try {
    schemaText = readFileSync(schemaFile, "utf8");
  } catch (error) {
    process.stderr.write(`${schemaFile}: cannot read the schema: ${error instanceof Error ? error.message : String(error)}\n`);
    process.exit(1);
  }
  const lines = checkConfig(file, text, schemaText);
  if (lines.length > 0) {
    for (const line of lines) process.stderr.write(line + "\n");
    process.exit(1);
  }
  process.stdout.write(`valid: ${file} (its schema)\n`);
}

// the command line (tsx src/configcheck.ts FILE SCHEMA); an import only takes checkConfig
function invoked(): boolean {
  try {
    return process.argv[1] !== undefined && realpathSync(process.argv[1]) === realpathSync(import.meta.filename);
  } catch {
    return false;
  }
}

if (invoked()) main();
