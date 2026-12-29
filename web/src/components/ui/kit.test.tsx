import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { Pencil, Trash2 } from "lucide-react";
import { createRef, useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { DataTable } from "@/components/data-table";
import { CodeBlock, LogPane } from "@/components/ui/code";
import { EmptyState, FilterBar, IconButton, Kbd, Switch } from "@/components/ui/controls";
import { Grid, Page, Section, ViewTabs } from "@/components/ui/layout";
import { Description, DescriptionList, List, Row } from "@/components/ui/list";
import { Menu, Tooltip } from "@/components/ui/overlay";
import { Sheet } from "@/components/ui/sheet";
import { StatusBadge, StatusDot } from "@/components/ui/status";
import { KIND_ICONS } from "@/lib/icons";
import { RouterProvider } from "@/lib/router";
import { auditTone, checkTone, outcomeTone, TONE_NAMES, TONES, unitTone } from "@/lib/tones";

/** The kit: slots, names and keyboard; the look itself is checked on /look and in the screenshots. */

afterEach(() => vi.useRealTimers());

describe("a list's rows", () => {
  it("put the status, the value and the actions in their own column, and the lead icon first", () => {
    render(
      <List label="Services">
        <Row icon={KIND_ICONS.unit} title="abox-agentd" meta="the daemon" status={<StatusBadge tone="ok">active</StatusBadge>} value="2 h" actions={<button type="button">Restart</button>} />
        <Row title="abox-web" />
      </List>,
    );
    const list = screen.getByRole("list", { name: "Services" });
    expect(list).toHaveClass("kit-list", "kit-bordered");
    const [first, second] = within(list).getAllByRole("listitem");
    expect(first?.querySelector(".kit-slot-lead svg")).not.toBeNull();
    expect(within(first as HTMLElement).getByText("active").closest(".kit-slot-status")).not.toBeNull();
    expect(within(first as HTMLElement).getByText("2 h").closest(".kit-slot-value")).not.toBeNull();
    expect(within(first as HTMLElement).getByRole("button", { name: "Restart" }).closest(".kit-slot-actions")).not.toBeNull();
    expect(within(first as HTMLElement).getByText("the daemon")).toBeInTheDocument();
    // a row with nothing on its side has no side slots: the columns stay where the other rows put them
    expect(second?.querySelector(".kit-slot-side")).toBeNull();
  });

  it("are an ordered list when their order is the content's", () => {
    render(
      <List label="Steps" ordered className="overflow-hidden">
        <Row title="first" />
        <Row title="second" />
      </List>,
    );
    const list = screen.getByRole("list", { name: "Steps" });
    expect(list.tagName).toBe("OL");
    expect(list).toHaveClass("kit-list", "kit-divided", "kit-bordered", "overflow-hidden");
  });

  it("describe label and value pairs in one list", () => {
    render(
      <DescriptionList label="agentd">
        <Description label="State">paused</Description>
        <Description label="Queue">3</Description>
      </DescriptionList>,
    );
    expect(screen.getByText("State").tagName).toBe("DT");
    expect(screen.getByText("State").nextElementSibling).toHaveTextContent("paused");
  });
});

describe("a log pane", () => {
  it("is a bordered pane of code's text that scrolls, and hands its element to a ref", () => {
    const ref = createRef<HTMLDivElement>();
    const onScroll = vi.fn();
    render(
      <LogPane ref={ref} onScroll={onScroll} aria-label="The journal">
        <ol aria-label="Lines">
          <li>one</li>
        </ol>
      </LogPane>,
    );
    const pane = screen.getByRole("list", { name: "Lines" }).parentElement as HTMLElement;
    expect(ref.current).toBe(pane);
    expect(pane).toHaveClass("kit-bordered", "h-pane", "overflow-auto", "font-mono", "text-label");
    fireEvent.scroll(pane);
    expect(onScroll).toHaveBeenCalledTimes(1);
  });

  it("is a named region that takes the keyboard's focus, so its lines scroll from the keyboard", () => {
    render(
      <LogPane aria-label="The journal">
        <ol aria-label="Lines">
          <li>one</li>
        </ol>
      </LogPane>,
    );
    const pane = screen.getByRole("region", { name: "The journal" });
    expect(pane).toHaveAttribute("tabindex", "0");
    pane.focus();
    expect(pane).toHaveFocus();
  });
});

describe("a block of code", () => {
  it("that scrolls is a named region that takes the keyboard's focus; one that does not is a plain block", () => {
    render(
      <>
        <CodeBlock scrolls aria-label="The change" className="max-h-72 overflow-auto">
          {"+ a line"}
        </CodeBlock>
        <CodeBlock>{"sudo abox web"}</CodeBlock>
      </>,
    );
    const block = screen.getByRole("region", { name: "The change" });
    expect(block.tagName).toBe("PRE");
    expect(block).toHaveAttribute("tabindex", "0");
    block.focus();
    expect(block).toHaveFocus();
    const plain = screen.getByText("sudo abox web");
    expect(plain).not.toHaveAttribute("tabindex");
    expect(plain).not.toHaveAttribute("role");
  });
});

describe("the status system", () => {
  it("gives every tone an icon, a colour, a badge and a dot", () => {
    for (const tone of TONE_NAMES) {
      expect(TONES[tone].icon).toBeDefined();
      for (const key of ["text", "badge", "dot"] as const) expect(TONES[tone][key]).not.toBe("");
    }
  });

  it("says a state with an icon and a word, never colour alone", () => {
    render(
      <>
        <StatusBadge tone="error">failed</StatusBadge>
        <StatusDot tone="running" hideLabel>
          building
        </StatusDot>
      </>,
    );
    const badge = screen.getByText("failed").parentElement as HTMLElement;
    expect(badge).toHaveAttribute("data-tone", "error");
    expect(badge.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByText("building")).toHaveClass("sr-only");
  });

  it("maps the box's words onto the tones", () => {
    expect(outcomeTone("delivered")).toBe("ok");
    expect(outcomeTone("blocked")).toBe("error");
    expect(outcomeTone("running")).toBe("running");
    expect(outcomeTone("something new")).toBe("neutral");
    expect(outcomeTone("change-merged")).toBe("ok");
    expect(outcomeTone("pull-merged")).toBe("neutral"); // a word the page does not know
    expect(unitTone("failed")).toBe("error");
    // Health lists only the always-on services: a stopped one is a warning, as its warning line says
    expect(unitTone("inactive")).toBe("warn");
    expect(unitTone("deactivating")).toBe("warn");
    expect(checkTone("plan")).toBe("info");
    expect(auditTone("refused")).toBe("warn");
  });
});

describe("a page", () => {
  it("has a header with its title and the current tab marked", () => {
    render(
      <RouterProvider>
        <Page icon={KIND_ICONS.health} title="Health" description="Whether it runs." tabs={[{ to: "/a", label: "A" }, { to: "/b", label: "B" }]} current="/b">
          <Section icon={KIND_ICONS.unit} title="Services" description="The units." actions={<button type="button">Refresh</button>} footer="A note.">
            <p>body</p>
          </Section>
        </Page>
      </RouterProvider>,
    );
    expect(screen.getByRole("heading", { level: 1, name: "Health" })).toBeInTheDocument();
    expect(within(screen.getByRole("navigation", { name: "Health" })).getByRole("link", { name: "B" })).toHaveAttribute("aria-current", "page");
    const section = screen.getByRole("region", { name: "Services" });
    expect(within(section).getByRole("button", { name: "Refresh" })).toBeInTheDocument();
    expect(within(section).getByText("A note.")).toBeInTheDocument();
    expect(screen.queryByRole("banner")).toBeNull();
  });

  it("switches its in-page views with a click and with the arrows, one tab in the Tab order", () => {
    function Views() {
      const [view, setView] = useState<"journal" | "files">("journal");
      return <ViewTabs label="Logs" tabs={[{ id: "journal", label: "Journal" }, { id: "files", label: "Files" }]} current={view} onSelect={setView} />;
    }
    render(<Views />);
    const list = screen.getByRole("tablist", { name: "Logs" });
    const journal = within(list).getByRole("tab", { name: "Journal" });
    const files = within(list).getByRole("tab", { name: "Files" });
    expect(journal).toHaveAttribute("aria-selected", "true");
    expect([journal.tabIndex, files.tabIndex]).toEqual([0, -1]);
    fireEvent.click(files);
    expect(files).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(files, { key: "ArrowRight" });
    expect(journal).toHaveAttribute("aria-selected", "true");
    expect(journal).toHaveFocus();
    fireEvent.keyDown(journal, { key: "End" });
    expect(files).toHaveAttribute("aria-selected", "true");
  });

  it("folds its grid's columns on a narrow screen", () => {
    render(<Grid cols={3} data-testid="grid" />);
    expect(screen.getByTestId("grid")).toHaveClass("grid-cols-1", "md:grid-cols-2", "xl:grid-cols-3");
  });
});

describe("the menu", () => {
  it("opens on its button, moves with the arrows, picks with a click and gives the focus back", () => {
    const edit = vi.fn();
    const remove = vi.fn();
    render(
      <Menu
        label="More for abox-web"
        items={[
          { label: "Edit", icon: Pencil, onSelect: edit },
          { label: "Remove", icon: Trash2, onSelect: remove, danger: true },
        ]}
      />,
    );
    const button = screen.getByRole("button", { name: "More for abox-web" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(button);
    const menu = screen.getByRole("menu", { name: "More for abox-web" });
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(within(menu).getByRole("menuitem", { name: "Edit" })).toHaveFocus();
    fireEvent.keyDown(menu, { key: "ArrowDown" });
    expect(within(menu).getByRole("menuitem", { name: "Remove" })).toHaveFocus();
    fireEvent.keyDown(menu, { key: "ArrowDown" });
    expect(within(menu).getByRole("menuitem", { name: "Edit" })).toHaveFocus();
    fireEvent.click(within(menu).getByRole("menuitem", { name: "Remove" }));
    expect(remove).toHaveBeenCalledOnce();
    expect(edit).not.toHaveBeenCalled();
    expect(screen.queryByRole("menu")).toBeNull();
    expect(button).toHaveFocus();
  });

  it("closes on Escape and on a press outside", () => {
    render(
      <>
        <Menu label="More" items={[{ label: "Edit", onSelect: () => undefined }]} />
        <p>outside</p>
      </>,
    );
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(screen.getByRole("button", { name: "More" })).toHaveFocus();
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    fireEvent.pointerDown(screen.getByText("outside"));
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("closes on Tab and gives the focus back to its button, not to the page", () => {
    render(<Menu label="More" items={[{ label: "Edit", onSelect: () => undefined }]} />);
    const button = screen.getByRole("button", { name: "More" });
    fireEvent.click(button);
    expect(screen.getByRole("menuitem", { name: "Edit" })).toHaveFocus();
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: "Tab" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(button).toHaveFocus();
  });
});

describe("the tooltip", () => {
  it("shows a tooltip after a pause, hidden from screen readers (the name is the element's)", () => {
    vi.useFakeTimers();
    render(<IconButton icon={Pencil} label="Edit the prompt" />);
    const button = screen.getByRole("button", { name: "Edit the prompt" });
    fireEvent.focus(button);
    expect(document.querySelector("[data-tooltip]")).toBeNull();
    act(() => vi.advanceTimersByTime(500));
    expect(document.querySelector("[data-tooltip]")).toHaveTextContent("Edit the prompt");
    expect(document.querySelector("[data-tooltip]")).toHaveAttribute("aria-hidden", "true");
    fireEvent.blur(button);
    expect(document.querySelector("[data-tooltip]")).toBeNull();
  });

  it("puts a bare tooltip around any element", () => {
    render(
      <Tooltip content="hello">
        <span>x</span>
      </Tooltip>,
    );
    expect(screen.getByText("x")).toBeInTheDocument();
  });
});

describe("the controls", () => {
  it("switches on and off", () => {
    function On() {
      const [on, setOn] = useState(false);
      return <Switch checked={on} onChange={setOn} label="Pause the agents" />;
    }
    render(<On />);
    const toggle = screen.getByRole("switch", { name: "Pause the agents" });
    expect(toggle).toHaveAttribute("aria-checked", "false");
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-checked", "true");
  });

  it("opens a sheet that Escape closes, with the focus back where it was", () => {
    function Host() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>
            Ask
          </button>
          {open ? (
            <Sheet title="Ask abox" icon={KIND_ICONS.ask} onClose={() => setOpen(false)}>
              <input data-autofocus aria-label="Question" />
            </Sheet>
          ) : null}
        </>
      );
    }
    render(<Host />);
    const ask = screen.getByRole("button", { name: "Ask" });
    ask.focus();
    fireEvent.click(ask);
    const sheet = screen.getByRole("dialog", { name: "Ask abox" });
    expect(within(sheet).getByLabelText("Question")).toHaveFocus();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(ask).toHaveFocus();
  });

  it("says what is empty and what to do, lays filters on one grid, and draws a key", () => {
    render(
      <>
        <EmptyState icon={KIND_ICONS.runs} title="No run yet" action={<button type="button">Add a repository</button>}>
          Mention the bot on an issue.
        </EmptyState>
        <FilterBar label="Filter the runs" actions={<button type="submit">Apply</button>}>
          <input aria-label="Repository" />
        </FilterBar>
        <Kbd>Enter</Kbd>
      </>,
    );
    expect(screen.getByText("No run yet")).toBeInTheDocument();
    expect(screen.getByRole("search", { name: "Filter the runs" })).toHaveClass("kit-filters");
    expect(screen.getByText("Enter").tagName).toBe("KBD");
  });
});

describe("the data table", () => {
  it("gives a column its width and alignment in the header", () => {
    render(
      <DataTable
        caption="Runs"
        rows={[{ id: "a", cost: 1 }]}
        rowKey={(row) => row.id}
        columns={[
          { id: "id", header: "Run", width: "12rem", cell: (row) => row.id },
          { id: "cost", header: "Cost", align: "right", cell: (row) => row.cost },
        ]}
      />,
    );
    expect(screen.getByRole("columnheader", { name: "Run" }).style.width).toBe("12rem");
    expect(screen.getByRole("columnheader", { name: "Cost" })).toHaveClass("text-right");
  });
});
