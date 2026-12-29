import { useEffect, useRef, useState } from "react";

import type { OpExtBackedUp, OpExtension, OpExtRestored } from "@api/types";

import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { useOp } from "@/components/controls/use-op";
import { Loading } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { RadioGroup } from "@/components/ui/radio-group";
import { absoluteTime } from "@/lib/format";

import { nameOf } from "./ext";

const baseName = (path: string): string => path.slice(path.lastIndexOf("/") + 1);

/** An archive's time from its name (ID-YYYYmmddTHHMMSSZ.tar.gz, `backup.Name`); null when the name has none. */
export function archiveTime(path: string): string | null {
  const m = /-(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})Z(\.\d+)?\.tar\.gz$/.exec(baseName(path));
  return m === null ? null : `${m[1]}-${m[2]}-${m[3]}T${m[4]}:${m[5]}:${m[6]}Z`;
}

/** The CLI's sentences (`abox ext backup`): "Backed up ID's data", "backup ok: ARCHIVE", "ID had nothing to back up". */
export const backedUpText = (ext: OpExtension, result: OpExtBackedUp): string =>
  result.archive !== "" ? `Backed up ${nameOf(ext)}'s data to ${result.archive}.` : `${nameOf(ext)} had nothing to back up.`;

/** `abox ext backup ID`: one archive and its .sha256 in /var/backups/abox/ID (ext.backup). */
export function BackupDialog({ ext, onClose, onDone }: { ext: OpExtension; onClose: () => void; onDone: (result: OpExtBackedUp) => void }) {
  const backup = useOp<OpExtBackedUp>();
  if (backup.isError && needsFreshLogin(backup.error)) return <FreshLinkDialog detail={backup.error.message} onClose={onClose} />;
  return (
    <Dialog
      title={`Back up ${nameOf(ext)}'s data`}
      onClose={backup.isPending ? undefined : onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose} disabled={backup.isPending}>
            {backup.isError ? "Close" : "Cancel"}
          </Button>
          <Button onClick={() => backup.mutate({ name: "ext.backup", args: { id: ext.id } }, { onSuccess: onDone })} disabled={backup.isPending}>
            {backup.isPending ? "Backing up…" : "Back up"}
          </Button>
        </>
      }
    >
      <p>
        The box writes {ext.id}-STAMP.tar.gz and its .sha256 to <Code>{`/var/backups/abox/${ext.id}`}</Code>, where it stays until you purge the extension.{" "}
        <Code>abox backup</Code> includes every extension's data.
      </p>
      {backup.isError ? <OpFailure error={backup.error} /> : null}
    </Dialog>
  );
}

/** The CLI's sentences (`abox ext restore`): "restore ok: ID from ARCHIVE", "The data from before: ARCHIVE". */
export const restoredText = (ext: OpExtension, result: OpExtRestored): string =>
  `Restored ${nameOf(ext)}'s data from ${result.restored ?? ""}.${result.before === undefined ? "" : ` The data from before are in ${result.before}.`}`;

/** The archive of the data that a restore replaced (the box's prefix for it). */
const isBeforeRestore = (path: string): boolean => baseName(path).startsWith("before-restore-");

/** Two steps, as `abox ext restore` on a terminal: which archive (ext.restore without one lists them), then the restore. */
export function RestoreDialog({ ext, onClose, onDone }: { ext: OpExtension; onClose: () => void; onDone: (result: OpExtRestored) => void }) {
  const list = useOp<OpExtRestored>({ reads: false });
  const restore = useOp<OpExtRestored>();
  const asked = useRef(false);
  const [chosen, setChosen] = useState<string | null>(null);
  useEffect(() => {
    if (asked.current) return;
    asked.current = true;
    list.mutate({ name: "ext.restore", args: { id: ext.id } }, { onSuccess: (answer) => setChosen(answer.archives[0] ?? null) });
  }, [list, ext.id]);
  const failure = list.isError ? list.error : restore.isError ? restore.error : null;
  if (failure !== null && needsFreshLogin(failure)) return <FreshLinkDialog detail={failure.message} onClose={onClose} />;
  const archives = list.data?.archives ?? [];
  const name = nameOf(ext);
  const run = () => {
    if (chosen === null) return;
    restore.mutate({ name: "ext.restore", args: { id: ext.id, archive: chosen } }, { onSuccess: onDone });
  };
  return (
    <Dialog
      title={`Restore ${name}'s data`}
      onClose={restore.isPending ? undefined : onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose} disabled={restore.isPending} data-autofocus>
            {failure !== null || (list.data !== undefined && archives.length === 0) ? "Close" : "Cancel"}
          </Button>
          {archives.length > 0 ? (
            <Button variant="danger" onClick={run} disabled={restore.isPending || chosen === null}>
              {restore.isPending ? "Restoring…" : "Restore"}
            </Button>
          ) : null}
        </>
      }
    >
      {list.isPending ? <Loading>Asking the box for {name}'s archives…</Loading> : null}
      {list.data !== undefined ? (
        archives.length > 0 ? (
          <>
            <RadioGroup
              label="Archives, newest first"
              value={chosen}
              onChange={setChosen}
              disabled={restore.isPending}
              options={archives.map((path) => {
                const time = archiveTime(path);
                return { value: path, label: <span className="font-mono">{baseName(path)}</span>, description: `${time !== null ? absoluteTime(time) : path}${isBeforeRestore(path) ? " · the data from before a restore" : ""}` };
              })}
            />
            <p>
              The box checks the archive's .sha256, then runs {name}'s restore hook with it, which replaces {name}'s data with the archive's. It
              backs up the data from before first, so you can restore them here.
            </p>
          </>
        ) : (
          <p>No backup of {name} yet. Back it up first.</p>
        )
      ) : null}
      {failure !== null ? <OpFailure error={failure} /> : null}
    </Dialog>
  );
}
