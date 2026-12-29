import { useQuery } from "@tanstack/react-query";
import { RefreshCw, WrapText } from "lucide-react";
import { useId, useState } from "react";

import type { OpLogFile, OpLogList, OpLogRead } from "@api/types";

import { Loading, LoadFailed } from "@/components/states";
import { Time } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Code, LogPane } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/controls";
import { NativeSelect } from "@/components/ui/fields";
import { Inline, Stack } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { cn } from "@/lib/cn";
import { formatBytes, formatInt, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";

/** A file is read whole when asked: no follow. */

const LINES = [100, 500, 1000, 2000] as const;
const KIND: Record<OpLogFile["kind"], string> = { install: "install", upgrade: "upgrade", doctor: "doctor", audit: "audit trail", other: "other" };
/** The list and the file fill the window below the page's header and toolbar (at least 16 rem). */

export function LogFiles() {
  const [picked, setPicked] = useState<string | null>(null);
  const [lines, setLines] = useState<number>(500);
  const [wrap, setWrap] = useState(true);
  const linesId = useId();
  const list = useQuery({ queryKey: ["logs.list"], queryFn: () => api.op<OpLogList>("logs.list"), staleTime: 30_000, retry: false, refetchOnWindowFocus: false });
  const read = useQuery({
    queryKey: ["logs.read", picked, lines],
    queryFn: () => api.op<OpLogRead>("logs.read", { name: picked, lines }),
    enabled: picked !== null,
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
  });
  const refresh = (): void => {
    void list.refetch();
    if (picked !== null) void read.refetch();
  };
  return (
    <Stack gap={4}>
      <Inline gap={3}>
        <Button size="sm" variant="outline" onClick={refresh} disabled={list.isFetching || read.isFetching}>
          <RefreshCw aria-hidden="true" /> Refresh
        </Button>
        <label htmlFor={linesId} className="text-meta text-muted-foreground">
          Lines
        </label>
        <NativeSelect id={linesId} value={String(lines)} onChange={(event) => setLines(Number(event.target.value))} className="h-8 w-28">
          {LINES.map((n) => (
            <option key={n} value={n}>
              last {formatInt(n)}
            </option>
          ))}
        </NativeSelect>
        <Button size="sm" variant={wrap ? "pressed" : "toggle"} aria-pressed={wrap} onClick={() => setWrap((w) => !w)}>
          <WrapText aria-hidden="true" /> Wrap
        </Button>
      </Inline>
      {list.data === undefined ? (
        list.isPending ? (
          <Loading>Listing the log files…</Loading>
        ) : (
          <LoadFailed title="Could not list the log files" error={list.error} />
        )
      ) : list.data.files.length === 0 ? (
        <EmptyState icon={KIND_ICONS.file} title="Nothing in the log folder">
          There is no log file in <Code>{list.data.dir}</Code> yet.
        </EmptyState>
      ) : (
        <div className="flex flex-col gap-4 lg:flex-row">
          <div className="min-w-0 space-y-2 lg:w-80 lg:shrink-0">
            <div className="kit-bordered max-h-pane min-h-64 overflow-auto">
              <List label="The log files" bordered={false}>
                {list.data.files.map((file) => (
                  <Row
                    key={file.name}
                    icon={KIND_ICONS.file}
                    className={cn("relative hover:bg-muted/50", file.name === picked && "bg-muted")}
                    title={
                      // the button covers its row (after:inset-0), so the whole row picks the file
                      <button type="button" aria-current={file.name === picked ? "true" : undefined} onClick={() => setPicked(file.name)} className="text-left font-mono text-meta after:absolute after:inset-0">
                        {file.name}
                      </button>
                    }
                    meta={
                      <>
                        <span>{KIND[file.kind]}</span> · {formatBytes(file.size)} · <Time value={file.time} />
                      </>
                    }
                    status={file.latest === true ? <StatusBadge tone="info">latest</StatusBadge> : undefined}
                  />
                ))}
              </List>
            </div>
            <p className="text-label text-muted-foreground">
              {list.data.total > list.data.files.length ? `The newest ${formatInt(list.data.files.length)} of ${plural(list.data.total, "file")}` : plural(list.data.total, "file")} in{" "}
              <Code>{list.data.dir}</Code>.
            </p>
          </div>
          <div className="min-w-0 flex-1">
            <FileView picked={picked} read={read} wrap={wrap} />
          </div>
        </div>
      )}
    </Stack>
  );
}

function FileView({ picked, read, wrap }: { picked: string | null; read: { data?: OpLogRead | undefined; isPending: boolean; error: Error | null }; wrap: boolean }) {
  if (picked === null) return <EmptyState icon={KIND_ICONS.file} title="Pick a file to read its last lines." />;
  if (read.data === undefined) return read.isPending ? <Loading>Reading {picked}…</Loading> : <LoadFailed title={`Could not read ${picked}`} error={read.error} />;
  const file = read.data;
  return (
    <div className="min-w-0 space-y-2">
      <p className="text-label text-muted-foreground">
        <Code>{file.name}</Code> · {formatBytes(file.size)} · written <Time value={file.time} /> · {file.more ? `the last ${plural(file.lines.length, "line")} only` : plural(file.lines.length, "line")}
      </p>
      <LogPane aria-label={`The file ${file.name}`}>
        <ol aria-label="The file's lines">
          {file.lines.map((line, i) => (
            <li key={i} className={cn("px-3", wrap ? "break-words whitespace-pre-wrap" : "whitespace-pre")}>
              {line === "" ? " " : line}
            </li>
          ))}
        </ol>
        {file.lines.length === 0 ? <p className="px-3 py-2 text-muted-foreground">The file is empty.</p> : null}
      </LogPane>
    </div>
  );
}
