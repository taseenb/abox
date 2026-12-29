import type { RunDetail } from "@api/types";
import { useQuery } from "@tanstack/react-query";

import { FileNamesList } from "@/components/file-names";
import { Loading, LoadFailed } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Section, Surface } from "@/components/ui/layout";
import { cn } from "@/lib/cn";
import { parseDiff, type DiffFile, type DiffLineKind } from "@/lib/diff";
import { formatInt, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { diffQuery } from "@/lib/live";

/** The text is masked, at most 256 KiB, pruned with the trail; drawn as text. */

const FileIcon = KIND_ICONS.file;
export const FILES_OPEN = 10;

const LINE_TONE: Record<DiffLineKind, string> = {
  add: "bg-success/10 text-success",
  del: "bg-destructive/10 text-destructive",
  hunk: "text-muted-foreground",
  meta: "text-muted-foreground",
  context: "",
};

function Size({ added, removed }: { added: number | null; removed: number | null }) {
  return (
    <span className="tabular-nums">
      {added !== null ? <span className="text-success">+{formatInt(added)}</span> : null}
      {added !== null && removed !== null ? " " : null}
      {removed !== null ? <span className="text-destructive">−{formatInt(removed)}</span> : null}
    </span>
  );
}

function FileText({ file, open }: { file: DiffFile; open: boolean }) {
  return (
    <details open={open} className="group min-w-0">
      <summary className="flex min-h-9 cursor-pointer flex-wrap items-center justify-between gap-x-4 gap-y-1 px-3 py-2 text-meta marker:text-muted-foreground">
        <span className="inline-flex min-w-0 items-center gap-2">
          <FileIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
          <span className="min-w-0 truncate font-mono">{file.path === "" ? "(before the first file)" : file.path}</span>
        </span>
        <Size added={file.added} removed={file.removed} />
      </summary>
      <pre aria-label={`The change to ${file.path}`} className="max-h-128 overflow-auto border-t bg-muted py-1 font-mono text-label leading-relaxed">
        {file.lines.map((line, i) => (
          <span key={i} data-kind={line.kind} className={cn("block px-3 whitespace-pre", LINE_TONE[line.kind])}>
            {line.text === "" ? " " : line.text}
          </span>
        ))}
      </pre>
    </details>
  );
}

function absence(reason: string | null): string {
  if (reason === "pruned") return "The text was deleted when the trail was pruned.";
  if (reason !== null) return `The text was not stored: ${reason}.`;
  return "The box keeps no text of this change.";
}

export function RunDiff({ detail }: { detail: RunDetail }) {
  const { run, paths } = detail;
  const query = useQuery(diffQuery(run));
  if (run.diff === null && paths === null) return null;
  const view = query.data;
  const files = view !== undefined && view.stored ? parseDiff(view.text) : [];
  const count = run.diff?.files ?? view?.files ?? (paths !== null ? paths.list.length + paths.more : null);
  return (
    <Section
      icon={KIND_ICONS.diff}
      title="Changes"
      actions={
        <p className="text-meta text-muted-foreground">
          {count !== null ? plural(count, "file") : "files not counted"}
          {run.diff !== null && (run.diff.added !== null || run.diff.removed !== null) ? (
            <>
              {" · "}
              <Size added={run.diff.added} removed={run.diff.removed} />
            </>
          ) : null}
        </p>
      }
    >
      {paths !== null ? <FileNamesList label="Changed files" files={paths} /> : null}
      {run.diff === null ? null : query.isPending ? (
        <Loading>Reading the change…</Loading>
      ) : query.isError ? (
        <LoadFailed title="Could not read the change" error={query.error} />
      ) : view === undefined || !view.stored ? (
        <p className="text-body text-muted-foreground">{absence(view?.reason ?? null)}</p>
      ) : (
        <>
          {view.truncated ? <Alert variant="warning">Part of the change was left out: the box keeps its first 256 KiB.</Alert> : null}
          {files.length === 0 ? (
            <p className="text-body text-muted-foreground">The stored change is empty.</p>
          ) : (
            <Surface className="kit-divided overflow-hidden">
              {files.map((file, i) => (
                <FileText key={`${file.path}-${i}`} file={file} open={i < FILES_OPEN} />
              ))}
            </Surface>
          )}
        </>
      )}
    </Section>
  );
}
