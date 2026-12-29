import type { FileNames } from "@api/types";

import { Code } from "@/components/ui/code";
import { formatInt, plural } from "@/lib/format";

export const PATHS_SHOWN = 20;

/** The files a change touches, each as text: the first ones, and how many more there are. Nothing when there is none. */
export function FileNamesList({ label, files }: { label: string; files: FileNames }) {
  const shown = files.list.slice(0, PATHS_SHOWN);
  const more = files.list.length - shown.length + files.more;
  if (shown.length === 0 && more === 0) return null;
  return (
    <ul aria-label={label} className="flex flex-wrap gap-2">
      {shown.map((path) => (
        <li key={path}>
          <Code>{path}</Code>
        </li>
      ))}
      {more > 0 ? <li className="self-center text-label text-muted-foreground">{shown.length > 0 ? `and ${formatInt(more)} more` : plural(more, "file")}</li> : null}
    </ul>
  );
}
