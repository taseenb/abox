import { useId } from "react";

import type { OpExtOption } from "@api/types";

import { Field, NativeSelect, TextInput } from "@/components/ui/fields";

/** Fields hold text by path (`llm.provider`); an empty one is not set. */

export type Drafts = Record<string, string>;

const leafText = (value: unknown): string => (value === undefined || value === null ? "" : typeof value === "string" ? value : JSON.stringify(value));

export function draftsOf(schema: Record<string, OpExtOption>, config: Record<string, unknown> | undefined, prefix = ""): Drafts {
  const out: Drafts = {};
  for (const [key, option] of Object.entries(schema)) {
    const value = config?.[key];
    if (option.type === "object" && option.properties !== undefined) {
      Object.assign(out, draftsOf(option.properties, value !== null && typeof value === "object" ? (value as Record<string, unknown>) : undefined, `${prefix}${key}.`));
    } else {
      out[`${prefix}${key}`] = leafText(value);
    }
  }
  return out;
}

function leafValue(option: { type: string }, text: string): { value: unknown } | { problem: string } {
  const t = text.trim();
  switch (option.type) {
    case "number": {
      const n = Number(t);
      return t !== "" && Number.isFinite(n) ? { value: n } : { problem: "must be a number" };
    }
    case "boolean":
      return t === "true" || t === "false" ? { value: t === "true" } : { problem: "must be true or false" };
    case "string":
      return { value: t };
    default:
      try {
        return { value: JSON.parse(t) as unknown };
      } catch {
        return { problem: "must be JSON" };
      }
  }
}

export function optionsOf(
  schema: Record<string, OpExtOption>,
  config: Record<string, unknown> | undefined,
  drafts: Drafts,
  prefix = "",
): { options: Record<string, unknown>; problems: Record<string, string> } {
  const options: Record<string, unknown> = { ...(config ?? {}) };
  const problems: Record<string, string> = {};
  for (const [key, option] of Object.entries(schema)) {
    const path = `${prefix}${key}`;
    if (option.type === "object" && option.properties !== undefined) {
      const inner = options[key];
      const sub = optionsOf(option.properties, inner !== null && typeof inner === "object" && !Array.isArray(inner) ? (inner as Record<string, unknown>) : undefined, drafts, `${path}.`);
      Object.assign(problems, sub.problems);
      if (Object.keys(sub.options).length > 0) options[key] = sub.options;
      else delete options[key];
      continue;
    }
    const text = drafts[path] ?? "";
    if (text.trim() === "") {
      delete options[key];
      continue;
    }
    const parsed = leafValue(option, text);
    if ("problem" in parsed) problems[path] = parsed.problem;
    else options[key] = parsed.value;
  }
  return { options, problems };
}

function LeafField({
  label,
  option,
  value,
  problem,
  onChange,
}: {
  label: string;
  option: { type: string; enum?: unknown[]; default?: unknown; description: string };
  value: string;
  problem?: string | undefined;
  onChange: (value: string) => void;
}) {
  const id = useId();
  const fallback = option.default !== undefined ? `default (${leafText(option.default)})` : "not set";
  const choices = option.enum !== undefined ? option.enum.map(leafText) : option.type === "boolean" ? ["true", "false"] : null;
  return (
    <Field label={label} htmlFor={id}>
      {choices !== null ? (
        <NativeSelect id={id} value={value} onChange={(event) => onChange(event.target.value)} aria-describedby={`${id}-note`}>
          <option value="">{fallback}</option>
          {choices.map((choice) => (
            <option key={choice} value={choice}>
              {choice}
            </option>
          ))}
        </NativeSelect>
      ) : (
        <TextInput
          id={id}
          value={value}
          placeholder={fallback}
          inputMode={option.type === "number" ? "decimal" : "text"}
          spellCheck={false}
          autoCapitalize="off"
          autoComplete="off"
          aria-describedby={`${id}-note`}
          aria-invalid={problem !== undefined}
          onChange={(event) => onChange(event.target.value)}
        />
      )}
      <span id={`${id}-note`} className="text-label text-muted-foreground">
        {option.description}
      </span>
      {problem !== undefined ? <span className="text-label text-destructive">{label} {problem}.</span> : null}
    </Field>
  );
}

export function OptionsFields({
  schema,
  drafts,
  problems,
  onChange,
  prefix = "",
}: {
  schema: Record<string, OpExtOption>;
  drafts: Drafts;
  problems: Record<string, string>;
  onChange: (drafts: Drafts) => void;
  prefix?: string;
}) {
  return (
    <div className="space-y-3">
      {Object.entries(schema).map(([key, option]) => {
        const path = `${prefix}${key}`;
        if (option.type === "object" && option.properties !== undefined) {
          return (
            <fieldset key={path} className="kit-bordered space-y-3 p-3">
              <legend className="px-1 text-label font-medium text-foreground">{path}</legend>
              <p className="text-label text-muted-foreground">
                {option.description}
                {option.required !== undefined && option.required.length > 0 ? ` Needs ${option.required.join(" and ")} when set.` : ""}
              </p>
              <OptionsFields schema={option.properties} drafts={drafts} problems={problems} onChange={onChange} prefix={`${path}.`} />
            </fieldset>
          );
        }
        return (
          <LeafField
            key={path}
            label={path}
            option={option}
            value={drafts[path] ?? ""}
            problem={problems[path]}
            onChange={(value) => onChange({ ...drafts, [path]: value })}
          />
        );
      })}
    </div>
  );
}
