import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useRef, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SearchField } from "@/components/ui/search-field";
import { useCursorRows } from "@/lib/cursor";

import { cursorOf, DataTable, nextSort, type Column, type DataTableHandle } from "./data-table";

interface Row {
  id: string;
  name: string;
  cost: number;
}
const COLUMNS: Array<Column<Row>> = [
  { id: "name", header: "Name", cell: (r) => r.name },
  { id: "cost", header: "Cost", align: "right", sortKey: "cost", cell: (r) => `$${r.cost}` },
];
const ROWS: Row[] = [
  { id: "a", name: "alpha", cost: 1 },
  { id: "b", name: "beta", cost: 2 },
];

describe("nextSort", () => {
  it("starts a column descending and then flips it", () => {
    expect(nextSort("-started", "cost")).toBe("-cost");
    expect(nextSort("-cost", "cost")).toBe("cost");
    expect(nextSort("cost", "cost")).toBe("-cost");
    expect(nextSort("", "cost")).toBe("-cost");
  });
});

describe("DataTable", () => {
  it("is a captioned table with a row per item", () => {
    render(<DataTable columns={COLUMNS} rows={ROWS} rowKey={(r) => r.id} caption="Runs" />);
    const table = screen.getByRole("table", { name: "Runs" });
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    expect(within(table).getByText("beta")).toBeInTheDocument();
    expect(screen.getByText("2 rows")).toBeInTheDocument();
    // its figures line up in every column, not only the right-aligned ones
    expect(table).toHaveClass("tabular-nums");
  });

  it("reports aria-sort and asks for the next sort when a sortable header is clicked", () => {
    const onSort = vi.fn();
    const { rerender } = render(<DataTable columns={COLUMNS} rows={ROWS} rowKey={(r) => r.id} caption="Runs" sort="-started" onSort={onSort} />);
    expect(screen.getByRole("columnheader", { name: "Cost" })).toHaveAttribute("aria-sort", "none");
    expect(screen.getByRole("columnheader", { name: "Name" })).not.toHaveAttribute("aria-sort");
    fireEvent.click(screen.getByRole("button", { name: "Cost" }));
    expect(onSort).toHaveBeenLastCalledWith("-cost");
    rerender(<DataTable columns={COLUMNS} rows={ROWS} rowKey={(r) => r.id} caption="Runs" sort="-cost" onSort={onSort} />);
    expect(screen.getByRole("columnheader", { name: "Cost" })).toHaveAttribute("aria-sort", "descending");
    fireEvent.click(screen.getByRole("button", { name: "Cost" }));
    expect(onSort).toHaveBeenLastCalledWith("cost");
    rerender(<DataTable columns={COLUMNS} rows={ROWS} rowKey={(r) => r.id} caption="Runs" sort="cost" onSort={onSort} />);
    expect(screen.getByRole("columnheader", { name: "Cost" })).toHaveAttribute("aria-sort", "ascending");
  });

  it("shows the empty slot instead of an empty table", () => {
    render(<DataTable columns={COLUMNS} rows={[]} rowKey={(r) => r.id} caption="Runs" empty={<p>nothing here</p>} />);
    expect(screen.getByText("nothing here")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("offers Load more only when there is a next cursor, and disables it while loading", () => {
    const onLoadMore = vi.fn();
    const { rerender } = render(<DataTable columns={COLUMNS} rows={ROWS} rowKey={(r) => r.id} caption="Runs" hasMore onLoadMore={onLoadMore} />);
    fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(onLoadMore).toHaveBeenCalledTimes(1);
    expect(screen.getByText("2 rows so far")).toBeInTheDocument();
    rerender(<DataTable columns={COLUMNS} rows={ROWS} rowKey={(r) => r.id} caption="Runs" hasMore onLoadMore={onLoadMore} loadingMore />);
    expect(screen.getByRole("button", { name: "Loading…" })).toBeDisabled();
    rerender(<DataTable columns={COLUMNS} rows={ROWS} rowKey={(r) => r.id} caption="Runs" />);
    expect(screen.queryByRole("button", { name: /Load more/ })).toBeNull();
  });
});

interface Model {
  ref: string;
  price: string;
}
const MODEL_COLUMNS: Array<Column<Model>> = [
  { id: "ref", header: "Model", cell: (m) => m.ref },
  { id: "price", header: "Price", align: "right", sortKey: "price", cell: (m) => m.price },
];
const MODELS: Model[] = [
  { ref: "deepseek/flash", price: "$0.15" },
  { ref: "groq/gpt-oss", price: "$0.10" },
  { ref: "bedrock/claude", price: "$3" },
];
const ref = (m: Model) => m.ref;

const grid = () => screen.getByRole("grid", { name: "Models" });
const cursorText = () => {
  const id = grid().getAttribute("aria-activedescendant");
  return id === null ? null : (document.getElementById(id)?.firstElementChild?.textContent ?? null);
};
const press = (target: Element, key: string, init: object = {}) => fireEvent.keyDown(target, { key, ...init });

describe("cursorOf", () => {
  it("takes the row asked for, else the selected one, else the first", () => {
    expect(cursorOf(["a", "b", "c"], "c", "b")).toBe("c");
    expect(cursorOf(["a", "b", "c"], "gone", "b")).toBe("b");
    expect(cursorOf(["a", "b", "c"], null, undefined)).toBe("a");
    expect(cursorOf([], "a", "a")).toBeNull();
  });
});

describe("DataTable's selection mode", () => {
  let scrolled: Element[] = [];
  beforeEach(() => {
    scrolled = [];
    // jsdom has no layout: record what the table asks to bring into view
    Element.prototype.scrollIntoView = function (this: Element) {
      scrolled.push(this);
    };
  });
  afterEach(() => {
    delete (Element.prototype as Partial<Element>).scrollIntoView;
  });

  it("is a grid named by its caption, its header kept, the selected row marked and the cursor's start", () => {
    const { rerender } = render(<DataTable columns={MODEL_COLUMNS} rows={MODELS} rowKey={ref} caption="Models" count={false} selection={{ selected: "groq/gpt-oss" }} sort="-price" onSort={() => undefined} />);
    expect(within(grid()).getAllByRole("row")).toHaveLength(4);
    expect(within(grid()).getByRole("columnheader", { name: "Price" })).toHaveAttribute("aria-sort", "descending");
    expect(within(grid()).getByRole("row", { selected: true })).toHaveTextContent("groq/gpt-oss");
    expect(cursorText()).toBe("groq/gpt-oss");
    expect(screen.queryByText("3 rows")).toBeNull(); // a picker says its own count
    rerender(<DataTable columns={MODEL_COLUMNS} rows={MODELS} rowKey={ref} caption="Models" selection={{}} />);
    expect(within(grid()).queryByRole("row", { selected: true })).toBeNull();
    expect(cursorText()).toBe("deepseek/flash");
    expect(scrolled).toEqual([]); // the page does not scroll to a cursor it was not moved to
  });

  it("moves the cursor with the arrow keys, Home and End, chooses with Enter and goes back with Esc", () => {
    const onSelect = vi.fn();
    const onEscape = vi.fn();
    const onWindowKey = vi.fn();
    window.addEventListener("keydown", onWindowKey);
    try {
      render(<DataTable columns={MODEL_COLUMNS} rows={MODELS} rowKey={ref} caption="Models" selection={{ onSelect, onEscape }} />);
      press(grid(), "ArrowDown");
      expect(cursorText()).toBe("groq/gpt-oss");
      expect(scrolled.map((row) => row.firstElementChild?.textContent)).toEqual(["groq/gpt-oss"]);
      press(grid(), "ArrowDown");
      press(grid(), "ArrowDown"); // stays on the last row
      expect(cursorText()).toBe("bedrock/claude");
      press(grid(), "Home");
      expect(cursorText()).toBe("deepseek/flash");
      press(grid(), "ArrowUp");
      expect(cursorText()).toBe("deepseek/flash");
      press(grid(), "End");
      press(grid(), "ArrowUp");
      press(grid(), "Enter");
      expect(onSelect).toHaveBeenCalledWith(MODELS[1]);
      press(grid(), "ArrowDown", { metaKey: true });
      expect(cursorText()).toBe("groq/gpt-oss");
      press(grid(), "Escape");
      expect(onEscape).toHaveBeenCalledTimes(1);
      expect(onWindowKey.mock.calls.map(([event]) => (event as KeyboardEvent).key)).not.toContain("Escape");
    } finally {
      window.removeEventListener("keydown", onWindowKey);
    }
  });

  it("chooses a clicked row, but leaves a click or a key on a control inside a cell to that control", () => {
    const onSelect = vi.fn();
    const onEdit = vi.fn();
    const columns: Array<Column<Model>> = [
      ...MODEL_COLUMNS,
      {
        id: "edit",
        header: "Edit",
        cell: (m) => (
          <button type="button" onClick={() => onEdit(m.ref)}>
            Edit {m.ref}
          </button>
        ),
      },
    ];
    render(<DataTable columns={columns} rows={MODELS} rowKey={ref} caption="Models" selection={{ onSelect }} />);
    fireEvent.click(screen.getByText("bedrock/claude"));
    expect(onSelect).toHaveBeenLastCalledWith(MODELS[2]);
    expect(cursorText()).toBe("bedrock/claude");
    fireEvent.click(screen.getByRole("button", { name: "Edit groq/gpt-oss" }));
    press(screen.getByRole("button", { name: "Edit groq/gpt-oss" }), "ArrowUp");
    expect(onEdit).toHaveBeenCalledWith("groq/gpt-oss");
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(cursorText()).toBe("bedrock/claude");
  });

  it("follows a parent that keeps the cursor, and falls back when the cursor's row is gone", () => {
    const onFocusChange = vi.fn();
    const { rerender } = render(<DataTable columns={MODEL_COLUMNS} rows={MODELS} rowKey={ref} caption="Models" selection={{ focused: "bedrock/claude", onFocusChange }} />);
    expect(cursorText()).toBe("bedrock/claude");
    press(grid(), "ArrowUp");
    expect(onFocusChange).toHaveBeenLastCalledWith("groq/gpt-oss");
    expect(cursorText()).toBe("bedrock/claude"); // the parent has not moved it
    rerender(<DataTable columns={MODEL_COLUMNS} rows={MODELS.slice(0, 2)} rowKey={ref} caption="Models" selection={{ focused: "bedrock/claude", onFocusChange }} />);
    expect(cursorText()).toBe("deepseek/flash");
  });

  it("says when it is empty or loading, under its header", () => {
    const onSelect = vi.fn();
    const { rerender } = render(<DataTable columns={MODEL_COLUMNS} rows={[]} rowKey={ref} caption="Models" selection={{ onSelect }} empty="No model matches." />);
    expect(within(grid()).getByRole("columnheader", { name: "Model" })).toBeInTheDocument();
    expect(within(grid()).getByText("No model matches.")).toBeInTheDocument();
    expect(grid()).not.toHaveAttribute("aria-activedescendant");
    press(grid(), "ArrowDown");
    press(grid(), "Enter");
    expect(onSelect).not.toHaveBeenCalled();
    rerender(<DataTable columns={MODEL_COLUMNS} rows={[]} rowKey={ref} caption="Models" selection={{}} loading loadingLabel="Reading the catalog…" />);
    expect(within(grid()).getByRole("status")).toHaveTextContent("Reading the catalog…");
    expect(grid()).toHaveAttribute("aria-busy", "true");
    rerender(<DataTable columns={MODEL_COLUMNS} rows={MODELS} rowKey={ref} caption="Models" selection={{}} loading />);
    expect(within(grid()).getAllByRole("row")).toHaveLength(4); // the rows stay while new ones come
    expect(within(grid()).queryByRole("status")).toBeNull();
  });

  it("is driven from a search field above it: ↑ ↓ Enter and Esc on an empty field, Home and End left to the field", () => {
    const onSelect = vi.fn();
    const onEscape = vi.fn();
    const taken: boolean[] = [];
    function Picker() {
      const table = useRef<DataTableHandle>(null);
      const [query, setQuery] = useState("");
      const rows = MODELS.filter((m) => m.ref.includes(query));
      return (
        <>
          <SearchField label="Search the models" value={query} onSearch={setQuery} delay={0} onKeyDown={(event) => taken.push(table.current?.keyDown(event) ?? false)} />
          <DataTable ref={table} columns={MODEL_COLUMNS} rows={rows} rowKey={ref} caption="Models" selection={{ onSelect, onEscape }} />
          <button type="button" onClick={() => table.current?.focus()}>
            to the table
          </button>
        </>
      );
    }
    render(<Picker />);
    const field = screen.getByRole("searchbox", { name: "Search the models" });
    press(field, "ArrowDown");
    press(field, "ArrowDown");
    expect(cursorText()).toBe("bedrock/claude");
    press(field, "Home");
    expect(cursorText()).toBe("bedrock/claude");
    press(field, "Enter");
    expect(onSelect).toHaveBeenCalledWith(MODELS[2]);
    press(field, "Escape");
    expect(onEscape).toHaveBeenCalledTimes(1);
    expect(taken).toEqual([true, true, false, true, true]);
    fireEvent.click(screen.getByRole("button", { name: "to the table" }));
    expect(grid()).toHaveFocus();
  });

  it("leaves a plain table out of it: no grid, no cursor, and the keys go by", () => {
    render(<DataTable columns={MODEL_COLUMNS} rows={MODELS} rowKey={ref} caption="Models" />);
    const table = screen.getByRole("table", { name: "Models" });
    expect(table).not.toHaveAttribute("tabindex");
    expect(table).not.toHaveAttribute("aria-activedescendant");
    expect(within(table).queryByRole("row", { selected: true })).toBeNull();
    expect(screen.queryByRole("grid")).toBeNull();
  });
});

interface Page {
  rows: Row[];
  next: string | null;
}
function Paged({ fetchPage }: { fetchPage: (cursor: string | undefined) => Promise<Page> }) {
  const paged = useCursorRows({ queryKey: ["rows"], fetchPage, items: (p: Page) => p.rows });
  return paged.loading ? (
    <p>loading</p>
  ) : (
    <DataTable columns={COLUMNS} rows={paged.rows} rowKey={(r) => r.id} caption="Rows" hasMore={paged.hasMore} onLoadMore={paged.loadMore} loadingMore={paged.loadingMore} />
  );
}
const wrap = (node: ReactNode) => (
  <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{node}</QueryClientProvider>
);

describe("useCursorRows over a cursor API", () => {
  it("appends each page's rows and stops at the last cursor", async () => {
    const fetchPage = vi.fn(async (cursor: string | undefined): Promise<Page> =>
      cursor === undefined
        ? { rows: [{ id: "a", name: "alpha", cost: 1 }], next: "c1" }
        : { rows: [{ id: "b", name: "beta", cost: 2 }], next: null },
    );
    render(wrap(<Paged fetchPage={fetchPage} />));
    expect(await screen.findByText("alpha")).toBeInTheDocument();
    expect(screen.queryByText("beta")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(() => expect(screen.getByText("beta")).toBeInTheDocument());
    expect(screen.getByText("alpha")).toBeInTheDocument();
    expect(fetchPage.mock.calls.map((call) => call[0])).toEqual([undefined, "c1"]);
    expect(screen.queryByRole("button", { name: /Load more/ })).toBeNull();
  });
});
