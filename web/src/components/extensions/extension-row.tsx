import { Archive, ArchiveRestore, Play, Plus, RefreshCw, Settings2, Trash2, Undo2, X } from "lucide-react";

import type { OpExtension, OpExtSource } from "@api/types";

import { RiskBadge } from "@/components/config/consent";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Row } from "@/components/ui/list";
import { Menu, type MenuItem } from "@/components/ui/overlay";
import { StatusBadge, StatusDot } from "@/components/ui/status";
import { shortDigest, sourceLine } from "@/lib/config";
import { Link } from "@/lib/router";

import { ExtIcon } from "./ext-icon";
import { extState, keptTree, nameOf, STATE_TONE, type Change, type Status } from "./ext";
import { runnableOps } from "./op-dialog";

const viaWords = (src: OpExtSource): string => (src.via === "web" ? " from the web" : src.via === "cli" ? " from the CLI" : "");

/**
 * One extension: its state (the CLI's word; unhealthy when its health check fails) and its risk in the list's columns;
 * what it is, where it came from, its units and health under its name. Its name links to its page in Settings when it
 * has one. The frequent actions are buttons (Operations: an installed one's declared ops, from a generated form);
 * backing up and restoring its data, removing and purging are in its menu, except for a broken one, whose choices are
 * all buttons.
 */
export function ExtensionRow({ ext, status, hasPage = false, onChange }: { ext: OpExtension; status: Status | undefined; hasPage?: boolean; onChange: (change: Change) => void }) {
  const state = extState(ext);
  const configured = ext.configured === true;
  const installed = (ext.installed ?? "") !== "";
  const hasOptions = Object.keys(ext.options).length > 0;
  const outside = ext.origin === "outside";
  const broken = state === "broken";
  const fromGit = ext.source?.kind === "git";
  const name = nameOf(ext);
  const health = status?.health;
  const unhealthy = state === "installed" && health !== undefined && !health.ok;
  const units = status?.units ?? [];

  const update = (
    <Button variant="outline" size="xs" onClick={() => onChange({ kind: "update", ext })}>
      <RefreshCw aria-hidden="true" />
      Update
    </Button>
  );
  const remove: MenuItem = { label: "Remove", icon: X, danger: true, onSelect: () => onChange({ kind: "remove", ext }) };
  const purge: MenuItem = { label: "Purge", icon: Trash2, danger: true, onSelect: () => onChange({ kind: "purge", ext }) };
  // the tree the last update replaced (ext.status's previous): back to it through ext.update with back
  const previous = status?.previous;
  const back: MenuItem[] =
    fromGit && previous !== undefined ? [{ label: `Back to ${previous.version}`, icon: Undo2, onSelect: () => onChange({ kind: "update", ext, back: previous.version }) }] : [];
  // its data hooks (ext.list's data): ext.backup and ext.restore, on the installed extension
  const data: MenuItem[] =
    installed && ext.data === true
      ? [
          { label: "Back up", icon: Archive, onSelect: () => onChange({ kind: "backup", ext }) },
          { label: "Restore…", icon: ArchiveRestore, onSelect: () => onChange({ kind: "restore", ext }) },
        ]
      : [];
  const more = broken ? [] : configured ? [...data, ...back, remove] : [...data, ...(keptTree(ext) ? [remove] : []), ...(installed ? [] : [purge])];
  const buttons = broken ? (
    <>
      {fromGit ? update : null}
      <Button variant="danger" size="xs" onClick={remove.onSelect}>
        <X aria-hidden="true" />
        Remove
      </Button>
    </>
  ) : configured ? (
    <>
      {hasOptions ? (
        <Button variant="outline" size="xs" onClick={() => onChange({ kind: "options", ext })}>
          <Settings2 aria-hidden="true" />
          Options
        </Button>
      ) : null}
      {outside ? update : null}
    </>
  ) : (
    <Button size="xs" onClick={() => onChange(hasOptions ? { kind: "options", ext } : { kind: "add", ext, options: {} })}>
      <Plus aria-hidden="true" />
      Add
    </Button>
  );

  return (
    <Row
      lead={<ExtIcon src={ext.icon} size={32} />}
      title={
        <>
          {hasPage ? (
            <Link to={`/settings/x/${ext.id}`} className="underline decoration-muted-foreground/50 underline-offset-4 hover:decoration-foreground">
              {name}
            </Link>
          ) : (
            name
          )}
          {name !== ext.id ? (
            <>
              {" "}
              <Code>{ext.id}</Code>
            </>
          ) : null}
        </>
      }
      meta={
        <>
          {broken ? (
            <span className="block text-destructive">
              {ext.problem ?? "Its tree does not load."}{" "}
              {fromGit ? (
                "Update fetches its repository again and repairs it. Remove deletes its tree."
              ) : (
                <>
                  Repair it from your computer with <Code>{`abox ext update ${ext.id} --from SOURCE`}</Code>. Remove deletes its tree.
                </>
              )}
            </span>
          ) : (
            <span className="block">
              {ext.description} Version {ext.version}
              {installed && ext.installed !== ext.version ? ` (${ext.installed} installed)` : ""}
              {(ext.requires ?? []).length > 0 ? `. It needs ${(ext.requires ?? []).join(", ")}, which abox adds with it` : ""}.
            </span>
          )}
          {outside ? (
            <span className="block">
              An outside extension.
              {ext.source !== undefined ? (
                <>
                  {" "}
                  From {sourceLine(ext.source)}. Tree <Code>{shortDigest(ext.source.digest)}</Code>, added {ext.source.added_at.slice(0, 10)}
                  {viaWords(ext.source)}.
                </>
              ) : null}
            </span>
          ) : null}
          {units.length > 0 || health !== undefined ? (
            <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
              {units.map((unit) => (
                <span key={unit.name}>
                  <Code>{unit.name}</Code> {unit.idle === true ? "idle (starts on use)" : unit.state}
                </span>
              ))}
              {health === undefined ? null : health.idle === true ? (
                <StatusDot tone="neutral">not asked while idle</StatusDot>
              ) : health.ok ? (
                <StatusDot tone="ok">healthy</StatusDot>
              ) : (
                <span className="text-destructive">{health.detail ?? `${health.check} failed`}</span>
              )}
            </span>
          ) : null}
        </>
      }
      status={<StatusBadge tone={unhealthy ? "error" : STATE_TONE[state]}>{unhealthy ? "unhealthy" : state}{(ext.latest ?? "") !== "" ? `, ${ext.latest} available` : ""}</StatusBadge>}
      value={ext.risk !== undefined ? <RiskBadge level={ext.risk.level}>risk: {ext.risk.level}</RiskBadge> : undefined}
      actions={
        <>
          {runnableOps(ext).length > 0 ? (
            <Button variant="outline" size="xs" onClick={() => onChange({ kind: "ops", ext })}>
              <Play aria-hidden="true" />
              Operations
            </Button>
          ) : null}
          {buttons}
          {more.length > 0 ? <Menu label={`More for ${name}`} items={more} /> : null}
        </>
      }
    />
  );
}
