import { ArrowDown, ArrowUp, ChevronsUpDown } from "lucide-react";
import { useId, useImperativeHandle, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode, type Ref } from "react";

import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { cn } from "@/lib/cn";
import { plural } from "@/lib/format";


export interface Column<T> {
  id: string;
  header: string;
  cell: (row: T) => ReactNode;
  align?: "right" | "center";
  /** a fixed width (a CSS length: "8rem", "20%"), so the same column lines up across tables and pages */
  width?: string;
  sortKey?: string;
  className?: string;
}

export function nextSort(current: string, key: string): string {
  return current === `-${key}` ? key : `-${key}`;
}

export function LoadMore({ noun, count, hasMore, loading, onMore, suffix = "" }: { noun: string; count: number; hasMore: boolean; loading: boolean; onMore: () => void; suffix?: string }) {
  return (
    <div className="flex items-center justify-between text-label text-muted-foreground">
      <span>
        {plural(count, noun)}
        {hasMore ? " so far" : ""}
        {suffix}
      </span>
      {hasMore ? (
        <Button variant="outline" size="sm" onClick={onMore} disabled={loading}>
          {loading ? "Loading…" : "Load more"}
        </Button>
      ) : null}
    </div>
  );
}

/** A cell's classes, the same in the header and the body. */
export function cellClass<T>(column: Column<T>, ...more: Array<string | false | undefined>): string {
  return cn(...more, column.align === "right" && "text-right", column.align === "center" && "text-center", column.className);
}

/**
 * The header row: a sortable column (`sortKey`, with `onSort`) is a button that asks for the next sort. `sticky` keeps it
 * on top of a table that scrolls inside its frame.
 */
export function TableHead<T>({
  columns,
  sort,
  onSort,
  sticky = false,
}: {
  columns: Array<Column<T>>;
  sort?: string | undefined;
  onSort?: ((sort: string) => void) | undefined;
  sticky?: boolean;
}) {
  return (
    <thead className={cn("text-label text-muted-foreground", sticky ? "sticky top-0 z-10 bg-muted" : "bg-muted/50")}>
      <tr>
        {columns.map((column) => {
          const active = column.sortKey !== undefined && (sort === column.sortKey || sort === `-${column.sortKey}`);
          const descending = active && sort === `-${column.sortKey}`;
          return (
            <th
              key={column.id}
              scope="col"
              aria-sort={column.sortKey === undefined ? undefined : active ? (descending ? "descending" : "ascending") : "none"}
              style={column.width !== undefined ? { width: column.width } : undefined}
              className={cellClass(column, "px-3 py-2 font-medium whitespace-nowrap")}
            >
              {column.sortKey !== undefined && onSort !== undefined ? (
                <button
                  type="button"
                  onClick={() => onSort(nextSort(sort ?? "", column.sortKey as string))}
                  className={cn("inline-flex items-center gap-1 rounded-sm hover:text-foreground", column.align === "right" && "flex-row-reverse")}
                >
                  {column.header}
                  {active ? descending ? <ArrowDown aria-hidden="true" className="size-3" /> : <ArrowUp aria-hidden="true" className="size-3" /> : <ChevronsUpDown aria-hidden="true" className="size-3 opacity-50" />}
                </button>
              ) : (
                column.header
              )}
            </th>
          );
        })}
      </tr>
    </thead>
  );
}

/** What a parent may ask of a table in selection mode through its `ref`. */
export interface DataTableHandle {
  /**
   * Runs ↑ ↓ Enter Esc for the table from another element, the search field above it (`onKeyDown={(e) =>
   * table.current?.keyDown(e)}`): true when the key was the table's. Home and End stay the field's.
   */
  keyDown: (event: KeyboardEvent) => boolean;
  /** Moves the keyboard focus into the table. */
  focus: () => void;
}

/** The selection mode: one row is chosen at a time, with the keyboard as in the terminal or with a click. */
export interface Selection<T> {
  /** The chosen row's key: marked (`aria-selected`), and where the cursor starts. */
  selected?: string | null | undefined;
  /** Enter on the cursor's row, or a click on a row. */
  onSelect?: ((row: T) => void) | undefined;
  /** The cursor's row, for a parent that keeps it; without it the table keeps its own. */
  focused?: string | null | undefined;
  onFocusChange?: ((key: string) => void) | undefined;
  /** Esc on the table (or from the element that drives it): back, close. */
  onEscape?: (() => void) | undefined;
}

export interface DataTableProps<T> {
  columns: Array<Column<T>>;
  rows: T[];
  rowKey: (row: T) => string;
  /** The table's name, read out. */
  caption: string;
  sort?: string | undefined;
  onSort?: ((sort: string) => void) | undefined;
  hasMore?: boolean;
  onLoadMore?: () => void;
  loadingMore?: boolean;
  /**
   * What an empty table shows: in its place; in selection mode, under its header (the table stays, to be driven and
   * focused).
   */
  empty?: ReactNode;
  /** Opts into the selection mode: a grid with a cursor, the selected row marked. */
  selection?: Selection<T> | undefined;
  /** Rows on their way: a spinner in an empty table, the rows dimmed otherwise. */
  loading?: boolean | undefined;
  loadingLabel?: string | undefined;
  /** The body scrolls inside the table's frame (at most 32 rem), its header kept on top. */
  scroll?: boolean;
  /** The row count under the table (with Load more when there is one); off for a picker that says its own. */
  count?: boolean;
  ref?: Ref<DataTableHandle> | undefined;
}

/** The cursor: the row asked for, else the selected one, else the first; null with no row. */
export function cursorOf(keys: readonly string[], focused: string | null | undefined, selected: string | null | undefined): string | null {
  if (focused != null && keys.includes(focused)) return focused;
  if (selected != null && keys.includes(selected)) return selected;
  return keys[0] ?? null;
}

/** The cursor's bar, on its row's first cell (not every browser draws a row's own shadow or border). */
const CURSOR_BAR = "relative before:absolute before:inset-y-0 before:left-0 before:w-0.5 before:bg-ring";

/**
 * The selection mode's cursor and keys: ↑ ↓ move the cursor (Home, End on the table), Enter chooses its row, Esc calls
 * `onEscape`. The cursor is a row of its own, apart from the selected (chosen) one. Keys from a control inside a cell
 * stay that control's.
 */
function useRowCursor<T>(rows: T[], rowKey: (row: T) => string, selection: Selection<T> | undefined, ref: Ref<DataTableHandle> | undefined) {
  const base = useId();
  const table = useRef<HTMLTableElement>(null);
  const [own, setOwn] = useState<string | null>(null);
  const keys = rows.map(rowKey);
  const focused = selection?.focused;
  const cursor = selection === undefined ? null : cursorOf(keys, focused === undefined ? own : focused, selection.selected);
  const at = cursor === null ? -1 : keys.indexOf(cursor);
  const rowId = (index: number) => `${base}-row-${index}`;

  const moveTo = (index: number, scroll: boolean) => {
    const key = keys[index];
    if (key === undefined) return;
    if (focused === undefined) setOwn(key);
    if (key !== cursor) selection?.onFocusChange?.(key);
    if (scroll) document.getElementById(rowId(index))?.scrollIntoView?.({ block: "nearest" });
  };
  const choose = (index: number) => {
    const row = rows[index];
    if (row !== undefined) selection?.onSelect?.(row);
  };
  const run = (event: KeyboardEvent, onTable: boolean): boolean => {
    if (selection === undefined || event.altKey || event.ctrlKey || event.metaKey) return false;
    const last = rows.length - 1;
    switch (event.key) {
      case "ArrowDown":
      case "ArrowUp":
        if (last < 0) return false;
        moveTo(event.key === "ArrowDown" ? Math.min(at + 1, last) : Math.max(at - 1, 0), true);
        break;
      case "Home":
      case "End":
        if (!onTable || last < 0) return false;
        moveTo(event.key === "Home" ? 0 : last, true);
        break;
      case "Enter":
        if (at < 0 || selection.onSelect === undefined) return false;
        choose(at);
        break;
      case "Escape":
        if (selection.onEscape === undefined) return false;
        event.stopPropagation(); // the dialog around it, if any, is not closed as well
        selection.onEscape();
        break;
      default:
        return false;
    }
    event.preventDefault();
    return true;
  };
  useImperativeHandle(ref, () => ({ keyDown: (event) => run(event, false), focus: () => table.current?.focus() }));

  const click = (event: MouseEvent<HTMLTableRowElement>, index: number) => {
    const control = event.target instanceof Element ? event.target.closest("a, button, input, select, textarea, label") : null;
    if (control !== null && event.currentTarget.contains(control)) return;
    moveTo(index, false);
    choose(index);
  };
  return { table, at, rowId, run, click };
}

/**
 * A table of rows, captioned, with column widths and alignment, sortable headers and Load more. With `selection` it is
 * a grid to choose a row from, a picker: the keys of `useRowCursor`, the selected row marked for assistive technology,
 * and a `ref` a search field above it drives it through.
 */
export function DataTable<T>({
  columns,
  rows,
  rowKey,
  caption,
  sort,
  onSort,
  hasMore,
  onLoadMore,
  loadingMore,
  empty,
  selection,
  loading = false,
  loadingLabel = "Loading…",
  scroll = false,
  count = true,
  ref,
}: DataTableProps<T>) {
  const { table, at, rowId, run, click } = useRowCursor(rows, rowKey, selection, ref);
  const choosing = selection !== undefined;
  if (!choosing && rows.length === 0 && empty !== undefined && !loading) return <>{empty}</>;
  const more = hasMore === true && onLoadMore !== undefined;
  return (
    <div className="space-y-3">
      <div className={cn("kit-bordered overflow-x-auto", scroll && "max-h-128 overflow-y-auto")}>
        <table
          ref={table}
          role={choosing ? "grid" : undefined}
          tabIndex={choosing ? 0 : undefined}
          aria-activedescendant={at >= 0 ? rowId(at) : undefined}
          aria-busy={loading || undefined}
          onKeyDown={
            choosing
              ? (event) => {
                  if (event.target === event.currentTarget) run(event, true);
                }
              : undefined
          }
          className="w-full text-left text-body tabular-nums focus-visible:-outline-offset-2"
        >
          <caption className="sr-only">{caption}</caption>
          <TableHead columns={columns} sort={sort} onSort={onSort} sticky={scroll} />
          <tbody className={cn("divide-y transition-opacity", loading && rows.length > 0 && "opacity-60")}>
            {rows.length === 0 && (loading || choosing) ? (
              <tr>
                <td colSpan={columns.length} className="px-3 py-6 text-center text-body text-muted-foreground">
                  {loading ? <Spinner label={loadingLabel} showLabel /> : (empty ?? "Nothing to show.")}
                </td>
              </tr>
            ) : (
              rows.map((row, index) => {
                const key = rowKey(row);
                const chosen = choosing && selection.selected != null && key === selection.selected;
                return (
                  <tr
                    key={key}
                    id={choosing ? rowId(index) : undefined}
                    aria-selected={choosing ? chosen : undefined}
                    onClick={choosing ? (event) => click(event, index) : undefined}
                    className={cn(
                      "transition-colors",
                      choosing && selection.onSelect !== undefined && "cursor-pointer",
                      chosen ? "bg-info/10" : index === at ? "bg-raised" : "hover:bg-muted/40",
                    )}
                  >
                    {columns.map((column, c) => (
                      <td key={column.id} className={cellClass(column, "px-3 py-2 align-top", c === 0 && index === at && CURSOR_BAR)}>
                        {column.cell(row)}
                      </td>
                    ))}
                  </tr>
                );
              })
            )}
          </tbody>
        </table>
      </div>
      {count || more ? <LoadMore noun="row" count={rows.length} hasMore={more} loading={loadingMore === true} onMore={onLoadMore ?? (() => undefined)} /> : null}
    </div>
  );
}
