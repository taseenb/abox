import { History } from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState } from "react";

import type { OpConfigBackup, OpConfigDeployed, OpConfigRead, OpConfigValid } from "@api/types";

import { ConfigFrame, SaidNotice, stampTime, type Said } from "@/components/config/frame";
import { FreshCheck } from "@/components/config/fresh";
import { appliedText, DiffLines, PlannedDialog, Problems } from "@/components/config/plan";
import { STALE } from "@/components/settings/secret-dialog";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Time } from "@/components/time";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/controls";
import { Textarea } from "@/components/ui/fields";
import { Section, ViewTabs } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { syncNote, useBackups, useConfigFile, useConfigSync, useDeployed } from "@/lib/config";
import { formatBytes } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import type { Tone } from "@/lib/tones";
import { useTitle } from "@/lib/title";

export const VALIDATE_MS = 2_000;
const SETTLE_MS = 400;

export function ConfigEditorPage() {
  useTitle("Configuration editor");
  const query = useConfigFile();
  const [said, setSaid] = useState<Said | null>(null);
  return (
    <ConfigFrame current="/config/editor">
      <SaidNotice said={said} />
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read the box's configuration" error={query.error} />
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <ConfigEditor view={query.data} onSaid={setSaid} />
          <Backups onSaid={setSaid} />
        </>
      )}
    </ConfigFrame>
  );
}

interface Checked {
  text: string;
  result: OpConfigValid | null;
  error: string | null;
}

function useValidation(text: string, unchanged: boolean): Checked | null {
  const [checked, setChecked] = useState<Checked | null>(null);
  const last = useRef(0);
  useEffect(() => {
    if (unchanged) return;
    const wait = Math.max(SETTLE_MS, last.current + VALIDATE_MS - Date.now());
    let live = true;
    const timer = window.setTimeout(() => {
      last.current = Date.now();
      api.op<OpConfigValid>("config.validate", { text }).then(
        (result) => live && setChecked({ text, result, error: null }),
        (failure: unknown) => live && setChecked({ text, result: null, error: failure instanceof Error ? failure.message : "the check failed" }),
      );
    }, wait);
    return () => {
      live = false;
      window.clearTimeout(timer);
    };
  }, [text, unchanged]);
  return checked;
}

const DEPLOYED_STATE: Record<OpConfigDeployed["state"], { text: string; tone: Tone }> = {
  identical: { text: "identical", tone: "ok" },
  "layout-only": { text: "layout only", tone: "neutral" },
  changed: { text: "changed, not applied yet", tone: "warn" },
  new: { text: "not applied yet", tone: "warn" },
};

const TABS = [
  { id: "yours", label: "Yours" },
  { id: "deployed", label: "Deployed" },
] as const;

const rowsOf = (text: string) => Math.min(40, Math.max(12, text.split("\n").length + 2));

/** Applied with the digest the file was read at: a file changed on the box meanwhile is a conflict, never
 * overwritten. The first edit asks whether the login is fresh. */
export function ConfigEditor({ view, onSaid }: { view: OpConfigRead; onSaid: (said: Said) => void }) {
  const [base, setBase] = useState({ digest: view.digest, text: view.text });
  const [draft, setDraft] = useState(view.text);
  const [planning, setPlanning] = useState(false);
  const [tab, setTab] = useState<"yours" | "deployed">("yours");
  const [freshness, setFreshness] = useState<"unasked" | "asking" | "asked">("unasked");
  const asked = useCallback(() => setFreshness("asked"), []);
  const deployed = useDeployed();
  const sync = useConfigSync();
  const note = sync.data !== undefined ? syncNote(sync.data) : null;
  const areaId = useId();
  // the file changed on the box: taken at once when nothing is being edited, offered otherwise
  const moved = view.digest !== base.digest;
  if (moved && (draft === base.text || draft === view.text)) {
    setBase({ digest: view.digest, text: view.text });
    setDraft(view.text);
  }
  const unchanged = draft === base.text;
  const checked = useValidation(draft, unchanged);
  const current = checked !== null && checked.text === draft ? checked : null;
  return (
    <Section
      icon={KIND_ICONS.editor}
      title="The configuration file"
      description={
        <>
          <Code>{view.file}</Code>, as the box reads it. Applying shows the plan first. The box backs up the file before it writes it.
        </>
      }
      actions={
        deployed.data !== undefined ? (
          <span className="flex flex-wrap items-center gap-2 text-label text-muted-foreground">
            Yours compared with the deployed one: <StatusBadge tone={DEPLOYED_STATE[deployed.data.state].tone}>{DEPLOYED_STATE[deployed.data.state].text}</StatusBadge>
          </span>
        ) : undefined
      }
    >
      {note !== null ? <p className="text-label text-muted-foreground">{note}</p> : null}
      <ViewTabs label="Which configuration" tabs={TABS} current={tab} onSelect={setTab} />
      {tab === "deployed" ? (
        <DeployedView query={deployed} />
      ) : (
        <>
          {moved && !unchanged ? (
            <Alert variant="warning" title="The file changed on the box">
              Your edit is based on the version you opened, so the box would refuse to apply it.{" "}
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  setBase({ digest: view.digest, text: view.text });
                  setDraft(view.text);
                }}
              >
                Load the new version and discard your edit
              </Button>
            </Alert>
          ) : null}
          <label htmlFor={areaId} className="sr-only">
            The configuration file
          </label>
          <Textarea
            mono
            id={areaId}
            value={draft}
            onChange={(event) => {
              setDraft(event.target.value);
              if (freshness === "unasked") setFreshness("asking");
            }}
            spellCheck={false}
            autoCapitalize="off"
            autoComplete="off"
            rows={rowsOf(draft)}
          />
          <div aria-live="polite" className="space-y-2">
            {unchanged ? null : current === null ? (
              <p className="text-label text-muted-foreground">Checking…</p>
            ) : current.error !== null ? (
              <Alert variant="warning">Could not check it: {current.error}</Alert>
            ) : current.result !== null && !current.result.valid ? (
              <Problems problems={current.result.problems} />
            ) : (
              <p className="text-label text-success">Valid.{current.result?.rendered === true ? " The harness configuration it renders also passes its schema." : ""}</p>
            )}
          </div>
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" disabled={unchanged} onClick={() => setDraft(base.text)}>
              Discard changes
            </Button>
            <Button disabled={unchanged || (current?.result?.valid ?? true) === false} onClick={() => setPlanning(true)}>
              Plan and apply
            </Button>
          </div>
        </>
      )}
      {freshness === "asking" ? <FreshCheck detail={`applying an edit: ${STALE}. A new link reloads the page, so log in again before you edit`} onDone={asked} /> : null}
      {planning ? (
        <PlannedDialog
          title="Apply this configuration?"
          op="config.replace"
          args={{ text: draft, base: base.digest }}
          onClose={() => setPlanning(false)}
          onApplied={(result) => {
            setPlanning(false);
            setBase({ digest: "", text: draft });
            onSaid(appliedText(result, result.applied ? "The configuration is applied" : "The configuration is saved"));
          }}
        />
      ) : null}
    </Section>
  );
}

function DeployedView({ query }: { query: ReturnType<typeof useDeployed> }) {
  const areaId = useId();
  if (query.data === undefined) return query.isPending ? <Loading /> : <LoadFailed title="Could not read the deployed configuration" error={query.error} />;
  const view = query.data;
  if (view.state === "new") {
    return (
      <p className="text-body text-muted-foreground">
        The box runs no configuration yet. The first apply writes <Code>{view.file}</Code>.
      </p>
    );
  }
  return (
    <>
      <p className="text-label text-muted-foreground">
        <Code>{view.file}</Code> is the configuration the box runs. The last apply wrote it (<Time value={view.mtime} />
        ). It is read-only: change your file, then apply it.
      </p>
      {view.state === "changed" ? <DiffLines lines={view.diff} label="What applying your file changes" /> : null}
      <label htmlFor={areaId} className="sr-only">
        The deployed configuration
      </label>
      <Textarea mono id={areaId} value={view.text} readOnly spellCheck={false} rows={rowsOf(view.text)} />
    </>
  );
}

function Backups({ onSaid }: { onSaid: (said: Said) => void }) {
  const [open, setOpen] = useState(false);
  const query = useBackups(open);
  const [restoring, setRestoring] = useState<OpConfigBackup | null>(null);
  return (
    <Section
      icon={KIND_ICONS.backup}
      title="Backups"
      description="Each change made here backs up the file first. The box keeps the newest ten backups."
      actions={
        open ? undefined : (
          <Button variant="outline" size="xs" onClick={() => setOpen(true)}>
            <History aria-hidden="true" />
            Show the backups
          </Button>
        )
      }
    >
      {!open ? undefined : query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not list the backups" error={query.error} />
        )
      ) : query.data.length === 0 ? (
        <EmptyState icon={KIND_ICONS.backup} title="No backups yet" />
      ) : (
        <List label="Backups">
          {query.data.map((backup) => (
            <Row
              key={backup.stamp}
              icon={KIND_ICONS.backup}
              title={stampTime(backup.stamp)}
              meta={formatBytes(backup.bytes)}
              actions={
                <Button variant="outline" size="xs" onClick={() => setRestoring(backup)}>
                  Restore
                </Button>
              }
            />
          ))}
        </List>
      )}
      {restoring !== null ? (
        <PlannedDialog
          title={`Restore the backup of ${stampTime(restoring.stamp)}?`}
          op="config.restore"
          args={{ stamp: restoring.stamp }}
          apply="Restore"
          onClose={() => setRestoring(null)}
          onApplied={(result) => {
            setRestoring(null);
            onSaid(appliedText(result, "The backup is restored"));
          }}
        >
          <p>This backup replaces the file. The current file is backed up first.</p>
        </PlannedDialog>
      ) : null}
    </Section>
  );
}
