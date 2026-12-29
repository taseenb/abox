import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AskProvider } from "@/components/ask/ask-state";
import { ApiFailure } from "@/lib/api";
import { renderView } from "@/test-render";
import { fakeBodyStreams } from "@/test-stream";

import { AskPage } from "./ask";

/** The Ask page against a fake `api.stream`: no network; fake timers count the seconds waited. */

const ANSWER = { text: "Run `abox repos add OWNER/NAME`, then sync.", model: "acme/model-large", costUSD: 0.0123, unpriced: false };
const CANCELLED = () => new ApiFailure("http", "cancelled", 409, undefined, undefined, "cancelled");

async function openPage(): Promise<HTMLElement> {
  renderView(
    <AskProvider>
      <AskPage />
    </AskProvider>,
    "/ask",
  );
  return screen.findByRole("heading", { level: 1, name: "Ask abox" });
}

const field = () => screen.getByRole("textbox", { name: "Question" });
const type = (text: string) => fireEvent.change(field(), { target: { value: text } });
const thread = () => screen.getByRole("list", { name: "Questions and answers" });

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
});
afterEach(() => {
  vi.useRealTimers();
});

describe("the Ask page", () => {
  it("starts empty with three questions to ask: one picked goes in the box, not to the box", async () => {
    const calls = fakeBodyStreams();
    await openPage();
    await waitFor(() => expect(field()).toHaveFocus());
    expect(screen.queryByRole("button", { name: "Clear" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Which model does each role use?" }));
    expect(field()).toHaveValue("Which model does each role use?");
    expect(field()).toHaveFocus();
    expect(calls).toHaveLength(0);
  });

  it("asks with Enter (Shift+Enter is a new line, an input method's Enter its own), waits with the seconds, then draws the answer", async () => {
    const calls = fakeBodyStreams();
    await openPage();
    type("How do I add a repository?");
    fireEvent.keyDown(field(), { key: "Enter", shiftKey: true });
    fireEvent.keyDown(field(), { key: "Enter", isComposing: true });
    expect(calls).toHaveLength(0);
    fireEvent.keyDown(field(), { key: "Enter" });
    expect(calls.map((call) => call.args)).toEqual([{ question: "How do I add a repository?" }]);
    expect(field()).toHaveValue("");
    expect(within(thread()).getByRole("status")).toHaveTextContent("Asking abox");
    act(() => vi.advanceTimersByTime(2000));
    expect(within(thread()).getByText("2 s")).toBeInTheDocument();

    await act(async () => calls[0]?.resolve(ANSWER));
    expect(within(thread()).queryByRole("status")).toBeNull();
    expect(within(thread()).getByText("abox repos add OWNER/NAME").tagName).toBe("CODE");
    expect(within(thread()).getByText("model acme/model-large · $0.0123")).toBeInTheDocument();
    // Ctrl/Cmd+Enter sends too, as in the panel
    type("and then?");
    fireEvent.keyDown(field(), { key: "Enter", metaKey: true });
    expect(calls).toHaveLength(2);
  });

  it("stops a question with Stop: it says so, its request is cancelled, and Ask comes back once the box let it go", async () => {
    const calls = fakeBodyStreams();
    await openPage();
    type("Why does no run start?");
    fireEvent.click(screen.getByRole("button", { name: "Ask" }));
    expect(screen.queryByRole("button", { name: "Ask" })).toBeNull();
    type("another");
    fireEvent.keyDown(field(), { key: "Enter" });
    expect(calls).toHaveLength(1);

    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(calls[0]?.signal?.aborted).toBe(true);
    expect(within(thread()).getByText("Stopped before the answer")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop" })).toBeDisabled();
    await act(async () => calls[0]?.reject(CANCELLED()));
    expect(within(thread()).getByText("Stopped before the answer")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Ask again" }));
    expect(calls.map((call) => call.args)).toEqual([{ question: "Why does no run start?" }, { question: "Why does no run start?" }]);

    // stopped after some of the answer: the text stays, marked incomplete
    act(() => calls[1]?.delta("The queue is paused"));
    expect(await within(thread()).findByText("The queue is paused")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(within(thread()).getByText("The queue is paused")).toBeInTheDocument();
    expect(within(thread()).getByText("Stopped. The answer is incomplete.")).toBeInTheDocument();
  });

  it("shows a failure in the operation's words, refuses a question over 4000 characters, and masks a pasted key", async () => {
    const calls = fakeBodyStreams();
    await openPage();
    type("error");
    fireEvent.keyDown(field(), { key: "Enter" });
    await act(async () => calls[0]?.reject(new ApiFailure("http", "the model did not answer: the provider answered 529 (overloaded)", 502, undefined, undefined, "failed")));
    const failed = within(thread()).getByRole("alert");
    expect(failed).toHaveTextContent("the model did not answer: the provider answered 529 (overloaded)");
    expect(within(failed).getByRole("button", { name: "Ask again" })).toBeEnabled();

    type("x".repeat(4001));
    fireEvent.keyDown(field(), { key: "Enter" });
    expect(screen.getByText("The question is longer than 4000 characters. Ask a shorter one.")).toBeInTheDocument();
    expect(calls).toHaveLength(1);

    type(`why does ${"sk-" + "ant-api03-" + "Ab3_x-".repeat(16)} fail?`);
    fireEvent.keyDown(field(), { key: "Enter" });
    expect(calls[1]?.args).toEqual({ question: "why does [masked] fail?" });
    await act(async () => calls[1]?.resolve(ANSWER));
    expect(within(thread()).getByText("1 value that looked like a key was masked before it was sent.")).toBeInTheDocument();
  });

  it("clears the thread from beside Ask, cancelling the question being answered, and scrolls back to the top", async () => {
    const calls = fakeBodyStreams();
    const scrolled = vi.spyOn(window, "scrollTo");
    await openPage();
    type("first");
    fireEvent.keyDown(field(), { key: "Enter" });
    await act(async () => calls[0]?.resolve(ANSWER));
    // the form's, beside Ask: the header has none
    const form = field().closest("form") as HTMLElement;
    expect(within(form).getByRole("button", { name: "Clear" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Clear" })).toHaveLength(1);
    type("second");
    fireEvent.keyDown(field(), { key: "Enter" });
    fireEvent.click(within(form).getByRole("button", { name: "Clear" }));
    expect(calls[1]?.signal?.aborted).toBe(true);
    expect(screen.queryByRole("list", { name: "Questions and answers" })).toBeNull();
    expect(screen.getByText("Ask about abox or this box")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Clear" })).toBeNull();
    // the examples where the thread was: the page's top, not the scroll a long thread left
    expect(scrolled).toHaveBeenLastCalledWith({ top: 0 });
  });

  it("brings a new question and its answer into view, unless the reader scrolled up meanwhile", async () => {
    const calls = fakeBodyStreams();
    // the page's foot this far below the window's: 0 is the thread's end, more is a reader who scrolled up
    let behind = 0;
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
      const bottom = window.innerHeight + behind;
      return { top: bottom - 100, bottom, left: 0, right: 0, width: 0, height: 100, x: 0, y: bottom - 100, toJSON: () => ({}) } as DOMRect;
    });
    const scrolled = vi.spyOn(window, "scrollTo");
    await openPage();

    // asked: followed, whatever the scroll
    behind = 300;
    type("first");
    fireEvent.keyDown(field(), { key: "Enter" });
    expect(scrolled).toHaveBeenCalledTimes(1);
    // the reader scrolls up while it is answered: the answer stays where it lands
    fireEvent.scroll(window);
    await act(async () => calls[0]?.resolve(ANSWER));
    expect(scrolled).toHaveBeenCalledTimes(1);

    // back at the end: the next answer is followed
    behind = 0;
    fireEvent.scroll(window);
    behind = 200;
    type("second");
    fireEvent.keyDown(field(), { key: "Enter" });
    await act(async () => calls[1]?.resolve(ANSWER));
    expect(scrolled).toHaveBeenCalledTimes(3);
  });

  it("follows an answer as it grows while the reader is at its end, and stops when they scroll up", async () => {
    const calls = fakeBodyStreams();
    let behind = 0;
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
      const bottom = window.innerHeight + behind;
      return { top: bottom - 100, bottom, left: 0, right: 0, width: 0, height: 100, x: 0, y: bottom - 100, toJSON: () => ({}) } as DOMRect;
    });
    const scrolled = vi.spyOn(window, "scrollTo");
    await openPage();
    behind = 50;
    type("first");
    fireEvent.keyDown(field(), { key: "Enter" });
    expect(scrolled).toHaveBeenCalledTimes(1);

    // a piece drawn: the answer's end is brought to the box again
    behind = 120;
    act(() => calls[0]?.delta("The first piece"));
    expect(await within(thread()).findByText("The first piece")).toBeInTheDocument();
    await waitFor(() => expect(scrolled).toHaveBeenCalledTimes(2));
    // the reader scrolls up: the next piece stays where it lands
    behind = 300;
    fireEvent.scroll(window);
    act(() => calls[0]?.delta(", then the second."));
    expect(await within(thread()).findByText("The first piece, then the second.")).toBeInTheDocument();
    expect(scrolled).toHaveBeenCalledTimes(2);
  });
});
