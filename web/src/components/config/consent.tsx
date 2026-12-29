import { useId, type ReactNode } from "react";

import type { OpConsent, OpConsentDiff, OpConsentFile, OpExtUpdatePlan, OpRisk, OpRiskLevel } from "@api/types";

import { DiffLines, PlanPart, PlanView } from "@/components/config/plan";
import { ExtIcon } from "@/components/extensions/ext-icon";
import { Alert } from "@/components/ui/alert";
import { Code, CodeBlock, PathList } from "@/components/ui/code";
import { Field, TextInput } from "@/components/ui/fields";
import { Description, DescriptionList } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { shortDigest, sourceLine } from "@/lib/config";
import { formatBytes, plural } from "@/lib/format";
import type { Tone } from "@/lib/tones";

/**
 * As `ext add` and `ext update` draw it in a terminal (`extflow.DrawConsent`). Every string from the source is
 * untrusted: drawn as text, never markup.
 */

/** Root code only of an extension with something that runs as root, or whose risk is root's (`extflow.consentClosing`). */
export function consentClosing(c: OpConsent): string {
  const r = c.as_root;
  const root = c.risk?.level === "root-equivalent" || (r !== undefined && (r.packages.length > 0 || r.hooks.length > 0 || r.units.some((u) => u.user === "")));
  return `This is ${root ? "root code" : "code"} from outside abox. abox limits where it writes and what it can read; it cannot judge what it does. Inside its sandbox it can still read the rest of the system.`;
}

const rootData = (dirs: string[]): string[] => dirs.filter((d) => !d.startsWith("~/"));

const RISK_TONE: Record<OpRiskLevel, Tone> = { low: "neutral", elevated: "warn", "root-equivalent": "error" };

/** A level's badge: low neutral, elevated a warning, root-equivalent an error. */
export function RiskBadge({ level, children }: { level: OpRiskLevel; children?: ReactNode }) {
  return <StatusBadge tone={RISK_TONE[level] ?? "neutral"}>{children ?? level}</StatusBadge>;
}

/** The level and its reasons, a reason below the level with its own (`extflow.DrawConsent`). */
function RiskReasons({ risk }: { risk: OpRisk }) {
  if (risk.reasons.length === 0) return null;
  return (
    <ul aria-label="Why" className="mt-1 space-y-1 text-meta text-muted-foreground">
      {risk.reasons.map((r, i) => (
        <li key={i}>
          {r.text}
          {r.level !== risk.level ? ` (${r.level})` : ""}
        </li>
      ))}
    </ul>
  );
}

/** The gate: a root-equivalent tree is approved by its id entered, and its apply sends allow_root_equivalent. */
export const rootEquivalent = (c: OpConsent | undefined): boolean => c?.ok === true && c.risk?.level === "root-equivalent";

export function RootGate({ id, verb, typed, onTyped, disabled }: { id: string; verb: "add" | "update"; typed: string; onTyped: (typed: string) => void; disabled?: boolean }) {
  const inputId = useId();
  return (
    <Field label={`Type the extension's id (${id}) to ${verb} it`} htmlFor={inputId}>
      <TextInput
        id={inputId}
        value={typed}
        onChange={(event) => onTyped(event.target.value)}
        spellCheck={false}
        autoCapitalize="off"
        autoComplete="off"
        disabled={disabled}
      />
    </Field>
  );
}

const networkWord = (network: boolean): string => (network ? "with the network" : "no network");

function asRootItems(c: OpConsent): string[] {
  const r = c.as_root;
  if (r === undefined) return [];
  const items: string[] = [];
  if (r.packages.length > 0) items.push(`packages (apt): ${r.packages.join(" ")} (installed from this box's apt sources; their scripts run as root)`);
  if (r.units.length > 0) {
    const names = r.units.map((u) => `${u.name} (${u.user === "" ? "as root" : u.user === "dynamic" ? "as a dynamic user" : `as ${u.user}`})`);
    const data = rootData(r.data);
    const writes = data.length > 0 ? `writes ${data.join(" ")}` : "writes nothing of the box but its own runtime folders";
    items.push(`units: ${names.join(", ")}; sandboxed, ${networkWord(r.units_network)}: no credentials, no abox state, ${writes}`);
  }
  if (r.hooks.length > 0) items.push(`hooks: ${r.hooks.join(", ")}; sandboxed, no network`);
  if (r.files.length > 0) items.push(`files: ${r.files.join(", ")}`);
  if (r.data.length > 0) items.push(`data: ${r.data.join(" ")} (kept on remove; purge deletes it)`);
  if (r.credentials.length > 0) items.push(`credentials: ${r.credentials.join(", ")}`);
  return items.length > 0 ? items : ["nothing"];
}

function agentsItems(c: OpConsent): string[] {
  const a = c.agents;
  if (a === undefined) return [];
  const items: string[] = [];
  const first = [...(a.path.length > 0 ? [`PATH +${a.path.join(" +")}`] : []), ...(a.env.length > 0 ? [`variables ${a.env.join(", ")}`] : [])];
  if (first.length > 0) items.push(first.join("; "));
  if (a.dirs.length > 0) items.push(`folders: ${a.dirs.join(" ")}`);
  for (const p of a.prepare) items.push(`prepare in every repository: ${p}`);
  if (a.skills.length > 0) items.push(`skills: ${a.skills.join(", ")}`);
  if (a.hooks !== undefined) items.push(`hooks as the agents: ${a.hooks.join(", ")}; sandboxed, no network`);
  if (a.units.length > 0) items.push(`units in their own manager: ${a.units.join(", ")}`);
  return items;
}

function pageItems(c: OpConsent): string[] {
  const p = c.page;
  if (p === undefined) return [];
  if (p.ops.length === 0) return ["a web page in Settings, sandboxed: it asks nothing of the box"];
  const fresh = p.sensitive.length > 0 ? ` (of a fresh login: ${p.sensitive.join(", ")})` : "";
  return [`a web page in Settings, sandboxed: it may ask the admin helper ${p.ops.join(", ")}${fresh}`];
}

function Items({ label, items }: { label: string; items: string[] }) {
  if (items.length === 0) return null;
  return (
    <PlanPart title={label}>
      <ul aria-label={label} className="space-y-1 text-label text-foreground">
        {items.map((item, i) => (
          <li key={i}>{item}</li>
        ))}
      </ul>
    </PlanPart>
  );
}

function ConsentHead({ consent }: { consent: OpConsent }) {
  const from = consent.diff?.from_version;
  const was = consent.diff?.from_digest ?? "";
  return (
    <DescriptionList label="The extension" className="text-meta text-foreground">
      <Description label="Extension">
        <span className="flex items-start gap-3">
          {consent.icon?.data !== undefined ? <ExtIcon src={consent.icon.data} size={48} /> : null}
          <span className="min-w-0">
            <Code>{consent.id ?? ""}</Code> {from !== undefined ? `${from} → ${consent.version ?? ""}` : (consent.version ?? "")}: {consent.name ?? ""}
            {consent.description !== undefined && consent.description !== "" ? <span className="block text-muted-foreground">{consent.description}</span> : null}
          </span>
        </span>
      </Description>
      {consent.source !== undefined ? <Description label="Source">{sourceLine(consent.source)}</Description> : null}
      <Description label="Tree">
        <Code>{shortDigest(consent.digest ?? "")}</Code> ({plural(consent.files ?? 0, "file")}, {formatBytes(consent.bytes ?? 0)})
        {was !== "" ? (
          <>
            , was <Code>{shortDigest(was)}</Code>
          </>
        ) : null}
      </Description>
      {consent.risk !== undefined ? (
        <Description label="Risk">
          <span className="inline-flex flex-wrap items-center gap-1">
            {consent.diff?.risk_from !== undefined ? (
              <>
                <RiskBadge level={consent.diff.risk_from} /> →{" "}
              </>
            ) : null}
            <RiskBadge level={consent.risk.level} />
          </span>
          <RiskReasons risk={consent.risk} />
        </Description>
      ) : null}
      <ContractRow label="Provides" lines={consent.provides} />
      <ContractRow label="Consumes" lines={consent.consumes} />
    </DescriptionList>
  );
}

/** The contracts it provides or consumes, each with its risk text (extflow.DrawConsent's rows); none: no row. */
function ContractRow({ label, lines }: { label: string; lines: string[] | undefined }) {
  if (lines === undefined || lines.length === 0) return null;
  return (
    <Description label={label}>
      <ul aria-label={label} className="space-y-1">
        {lines.map((p) => (
          <li key={p}>{p}</li>
        ))}
      </ul>
    </Description>
  );
}

function DiffSections({ diff }: { diff: OpConsentDiff }) {
  return (
    <>
      {diff.manifest.length > 0 ? (
        <PlanPart title="extension.json (changed)">
          <DiffLines lines={diff.manifest} label="extension.json's changes" />
        </PlanPart>
      ) : null}
      {diff.texts.map((t) => (
        <PlanPart key={t.path} title={`${t.path} (${t.kind}, ${t.change}${reviewNote(t.review, "; ")})`}>
          <DiffLines lines={t.diff} label={`${t.path}'s changes`} />
        </PlanPart>
      ))}
      {diff.files.length > 0 ? (
        <PlanPart title="The other files">
          <PathList aria-label="The other files">
            {diff.files.map((f) => (
              <li key={f.path}>
                {f.change === "added"
                  ? `+ ${f.path} (${formatBytes(f.new_bytes)}${reviewNote(f.review, ", ")})`
                  : f.change === "removed"
                    ? `- ${f.path} (${formatBytes(f.old_bytes)})`
                    : `~ ${f.path} (${formatBytes(f.old_bytes)} → ${formatBytes(f.new_bytes)}${reviewNote(f.review, ", ")})`}
              </li>
            ))}
          </PathList>
        </PlanPart>
      ) : null}
      {diff.service_network.old !== diff.service_network.new ? (
        <Alert variant={diff.service_network.new ? "warning" : "info"}>
          The services' network: {networkWord(diff.service_network.old)} → {networkWord(diff.service_network.new)}.
        </Alert>
      ) : null}
      {diff.contracts.length > 0 ? (
        <PlanPart title="Contracts (changed)">
          <PathList aria-label="The contracts' changes">
            {diff.contracts.map((c) => (
              <li key={`${c.change}${c.kind}${c.contract}`}>{`${c.change === "removed" ? "-" : "+"} ${c.kind} ${c.contract}`}</li>
            ))}
          </PathList>
        </PlanPart>
      ) : null}
    </>
  );
}

/** Why a person cannot review a file (a line too long, a file too large), after sep; "" when they can. */
function reviewNote(review: string | undefined, sep: string): string {
  return review === undefined || review === "" ? "" : `${sep}hard to review: ${review}`;
}

function OtherFiles({ files }: { files: OpConsentFile[] }) {
  if (files.length === 0) return null;
  return (
    <PlanPart title="The other files">
      <PathList aria-label="The other files">
        {files.map((f) => (
          <li key={f.path}>{`${f.path} (${formatBytes(f.bytes)}${f.text ? "" : ", not text"}${reviewNote(f.review, ", ")})`}</li>
        ))}
      </PathList>
    </PlanPart>
  );
}

export function ConsentView({ consent, planTitle }: { consent: OpConsent; planTitle?: string }) {
  return (
    <div className="space-y-4 text-body" aria-label="What it does">
      <ConsentHead consent={consent} />
      <Items label="As root" items={asRootItems(consent)} />
      {(consent.warnings ?? []).map((w) => (
        <Alert key={w} variant="warning">
          {w}
        </Alert>
      ))}
      <Items label="Agents" items={agentsItems(consent)} />
      <Items label="Page" items={pageItems(consent)} />
      {consent.diff !== undefined ? (
        <DiffSections diff={consent.diff} />
      ) : (
        <>
          {(consent.texts ?? []).map((t) => (
            <PlanPart key={t.path} title={`${t.path} (${t.kind}${reviewNote(t.review, "; ")})`}>
              <CodeBlock scrolls aria-label={t.path} className="max-h-72 overflow-auto whitespace-pre-wrap">
                {t.text}
              </CodeBlock>
            </PlanPart>
          ))}
          <OtherFiles files={consent.others ?? []} />
        </>
      )}
      {consent.plan !== undefined && planTitle !== undefined ? (
        <PlanPart title={planTitle}>
          <PlanView plan={consent.plan} />
        </PlanPart>
      ) : null}
      <Alert variant="warning">{consentClosing(consent)}</Alert>
    </div>
  );
}

/** `ext.stage` answers the same as `ext.update`, but for pinned. */
export function UpdateAnswer({ answer, planTitle = "What sudo abox config sync would do with the update" }: { answer: OpExtUpdatePlan; planTitle?: string }) {
  if (answer.pinned !== undefined && answer.pinned !== "")
    return (
      <Alert variant="info">
        <Code>{answer.pinned}</Code> is a commit. A commit cannot move, so there is nothing to update. To update, give a branch, a tag or another commit.
      </Alert>
    );
  if (answer.newest !== undefined && answer.newest !== "")
    return (
      <Alert variant="info">
        Nothing to update: the repository has no version tag above <Code>{answer.newest}</Code>.
      </Alert>
    );
  const c = answer.consent;
  if (c === undefined) return null;
  if (!c.ok)
    return (
      <Alert variant="danger" title="The box refused this source">
        <ul className="space-y-1">
          {(c.problems ?? []).map((p, i) => (
            <li key={i}>{p}</li>
          ))}
        </ul>
      </Alert>
    );
  if (c.unchanged === true)
    return (
      <Alert variant="info">
        Nothing to update. The box already has the current tree from {c.source !== undefined ? sourceLine(c.source) : "the source"} (<Code>{shortDigest(c.digest ?? "")}</Code>).
      </Alert>
    );
  return <ConsentView consent={c} planTitle={planTitle} />;
}
