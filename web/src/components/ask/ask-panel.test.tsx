import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiFailure } from "@/lib/api";
import { RouterProvider } from "@/lib/router";
import { fakeBodyStreams } from "@/test-stream";

import { AskLauncher } from "./ask-launcher";
import { AskProvider } from "./ask-state";

/** The ask panel against a fake `api.stream`: no network; fake timers count the seconds waited. */

/** The launcher as the shell has it: inside the router and under this tab's thread. */
const renderLauncher = (before: ReactNode = null) =>
  render(
    <RouterProvider>
      <AskProvider>
        {before}
        <AskLauncher />
      </AskProvider>
    </RouterProvider>,
  );

const ANSWER = { text: "## Add a repository\n\nRun `abox repos add OWNER/NAME`, then:\n\n- sync the configuration\n", model: "acme/model-large", costUSD: 0.0123, unpriced: false };

async function openPanel(): Promise<HTMLElement> {
  renderLauncher();
  fireEvent.click(screen.getByRole("button", { name: "Ask abox" }));
  return screen.findByRole("dialog", { name: "Ask abox" });
}

const field = (sheet: HTMLElement) => within(sheet).getByRole("textbox", { name: "Question" });
const type = (sheet: HTMLElement, text: string) => fireEvent.change(field(sheet), { target: { value: text } });

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
});
afterEach(() => {
  vi.useRealTimers();
});

describe("the ask panel", () => {
  it("opens from the header's button and from the ? key, never from a ? typed in a field, with a modifier or over a dialog", async () => {
    renderLauncher(<input aria-label="Elsewhere" />);
    const button = screen.getByRole("button", { name: "Ask abox" });
    const elsewhere = screen.getByLabelText("Elsewhere");
    elsewhere.focus();
    fireEvent.keyDown(elsewhere, { key: "?" });
    fireEvent.keyDown(document.body, { key: "?", ctrlKey: true });
    expect(button).toHaveAttribute("aria-expanded", "false");

    fireEvent.keyDown(document.body, { key: "?" });
    expect(button).toHaveAttribute("aria-expanded", "true");
    const sheet = await screen.findByRole("dialog", { name: "Ask abox" });
    // the chunk arrives outside an event: its effects (the focus) run after the dialog is in the page
    await waitFor(() => expect(field(sheet)).toHaveFocus());
    fireEvent.keyDown(document.body, { key: "?" }); // over the panel itself: no second one
    expect(screen.getAllByRole("dialog")).toHaveLength(1);

    fireEvent.click(within(sheet).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    // over another dialog (any aria-modal one): the key is that dialog's
    const other = document.createElement("div");
    other.setAttribute("aria-modal", "true");
    document.body.append(other);
    fireEvent.keyDown(document.body, { key: "?" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    other.remove();
    fireEvent.click(button);
    expect(await screen.findByRole("dialog", { name: "Ask abox" })).toBeInTheDocument();
  });

  it("asks with the button, counts the seconds waited, then draws the answer and its model and cost", async () => {
    const calls = fakeBodyStreams();
    const sheet = await openPanel();
    type(sheet, "  How do I add a repository?  ");
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    expect(calls.map((call) => [call.name, call.args])).toEqual([["abox.ask_stream", { question: "How do I add a repository?" }]]);
    expect(field(sheet)).toHaveValue("");
    const thread = within(sheet).getByRole("list", { name: "Questions and answers" });
    expect(within(thread).getByText("How do I add a repository?")).toBeInTheDocument();
    expect(within(thread).getByRole("status")).toHaveTextContent("Asking abox");
    expect(within(thread).getByText("0 s")).toBeInTheDocument();
    act(() => vi.advanceTimersByTime(3000));
    expect(within(thread).getByText("3 s")).toBeInTheDocument();

    await act(async () => calls[0]?.resolve(ANSWER));
    expect(within(thread).queryByRole("status")).toBeNull();
    expect(within(thread).getByRole("heading", { name: "Add a repository" })).toBeInTheDocument();
    expect(within(thread).getByText("abox repos add OWNER/NAME").tagName).toBe("CODE");
    expect(within(thread).getByText("model acme/model-large · $0.0123")).toBeInTheDocument();
  });

  it("draws the answer as it comes, under the question and over the seconds waited; Stop keeps it, marked incomplete", async () => {
    const calls = fakeBodyStreams();
    const sheet = await openPanel();
    type(sheet, "How do I add a repository?");
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    const thread = within(sheet).getByRole("list", { name: "Questions and answers" });
    act(() => calls[0]?.delta("## Add a repository\n\nRun `abox repos"));
    expect(await within(thread).findByRole("heading", { name: "Add a repository" })).toBeInTheDocument();
    expect(within(thread).getByRole("status")).toHaveTextContent("Asking abox");
    act(() => calls[0]?.delta(" add OWNER/NAME`"));
    expect(await within(thread).findByText("abox repos add OWNER/NAME")).toHaveProperty("tagName", "CODE");

    fireEvent.click(within(sheet).getByRole("button", { name: "Stop" }));
    expect(within(thread).queryByRole("status")).toBeNull();
    expect(within(thread).getByText("Stopped. The answer is incomplete.")).toBeInTheDocument();
    expect(within(thread).getByRole("heading", { name: "Add a repository" })).toBeInTheDocument();
    expect(within(thread).getByRole("button", { name: "Ask again" })).toBeInTheDocument();
  });

  it("masks a pasted key before it leaves the browser: the thread shows what was sent, the answer says so", async () => {
    const calls = fakeBodyStreams();
    const sheet = await openPanel();
    const key = "sk-" + "ant-api03-" + "Ab3_x-".repeat(16);
    type(sheet, `why does ${key} fail?`);
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    expect(calls.map((call) => call.args)).toEqual([{ question: "why does [masked] fail?" }]);
    const thread = within(sheet).getByRole("list", { name: "Questions and answers" });
    expect(within(thread).getByText("why does [masked] fail?")).toBeInTheDocument();
    expect(sheet.textContent).not.toContain(key);
    // the box masked one more (an older page's, or one the browser's list missed): the counts add up
    await act(async () => calls[0]?.resolve({ ...ANSWER, masked: 1 }));
    expect(within(thread).getByText("2 values that looked like keys were masked before they were sent.")).toBeInTheDocument();
    type(sheet, "and now?");
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    await act(async () => calls[1]?.resolve(ANSWER));
    expect(within(thread).getAllByText(/that looked like/)).toHaveLength(1);
  });

  it("asks with Ctrl+Enter or Cmd+Enter, never a plain Enter, and one question at a time: Stop in place of Ask meanwhile", async () => {
    const calls = fakeBodyStreams();
    const sheet = await openPanel();
    type(sheet, "first");
    fireEvent.keyDown(field(sheet), { key: "Enter" });
    expect(calls).toHaveLength(0);
    fireEvent.keyDown(field(sheet), { key: "Enter", ctrlKey: true });
    expect(calls).toHaveLength(1);

    type(sheet, "second");
    expect(within(sheet).queryByRole("button", { name: "Ask" })).toBeNull();
    expect(within(sheet).getByRole("button", { name: "Stop" })).toBeEnabled();
    fireEvent.keyDown(field(sheet), { key: "Enter", metaKey: true });
    expect(calls).toHaveLength(1);
    expect(field(sheet)).toHaveValue("second");

    await act(async () => calls[0]?.resolve({ text: "One.", model: "acme/model-large", costUSD: 0, unpriced: true }));
    expect(within(sheet).getByText("model acme/model-large · unpriced")).toBeInTheDocument();
    fireEvent.keyDown(field(sheet), { key: "Enter", metaKey: true });
    expect(calls.map((call) => call.args)).toEqual([{ question: "first" }, { question: "second" }]);

    // Stop: the question says so at once; Ask comes back once the box let it go
    fireEvent.click(within(sheet).getByRole("button", { name: "Stop" }));
    expect(within(sheet).getByText("Stopped before the answer")).toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: "Stop" })).toBeDisabled();
    await act(async () => calls[1]?.reject(new ApiFailure("http", "cancelled", 409, undefined, undefined, "cancelled")));
    expect(within(sheet).getByRole("button", { name: "Ask" })).toBeInTheDocument();
    expect(within(sheet).getByText("Stopped before the answer")).toBeInTheDocument();
  });

  it("refuses a question over 4000 characters in the form, in the CLI's words, and sends nothing", async () => {
    const calls = fakeBodyStreams();
    const sheet = await openPanel();
    type(sheet, "x".repeat(4001));
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    expect(within(sheet).getByRole("alert")).toHaveTextContent("The question is longer than 4000 characters. Ask a shorter one.");
    expect(field(sheet)).toHaveAttribute("aria-invalid", "true");
    expect(calls).toHaveLength(0);

    // characters, not UTF-16 units: 4000 of them is a question
    type(sheet, "😀".repeat(4000));
    expect(within(sheet).queryByRole("alert")).toBeNull();
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    expect(calls).toHaveLength(1);
  });

  it("shows a failed question as an alert in the operation's own words, with the next step, and asks it again", async () => {
    const calls = fakeBodyStreams();
    const sheet = await openPanel();
    type(sheet, "Why?");
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    await act(async () => calls[0]?.reject(new ApiFailure("http", "the model did not answer: the provider is overloaded", 502, undefined, undefined, "failed")));
    const failed = within(sheet).getByRole("alert");
    expect(failed).toHaveTextContent("the model did not answer: the provider is overloaded");

    fireEvent.click(within(failed).getByRole("button", { name: "Ask again" }));
    expect(calls.map((call) => call.args)).toEqual([{ question: "Why?" }, { question: "Why?" }]);
    // the next step is the one the box sends with its refusal, whatever the refusal's words
    const hint = "Choose a model for abox ask on the Models page in Settings.";
    await act(async () => calls[1]?.reject(new ApiFailure("http", "any words at all", 403, undefined, undefined, "refused", hint)));
    const refused = within(sheet).getAllByRole("alert")[1] as HTMLElement;
    expect(refused).toHaveTextContent("any words at all");
    expect(refused).toHaveTextContent(hint);
    expect(within(refused).queryByRole("button")).toBeNull();
  });

  it("adds no next step to a refusal that comes without one", async () => {
    const calls = fakeBodyStreams();
    const sheet = await openPanel();
    type(sheet, "Why?");
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    await act(async () => calls[0]?.reject(new ApiFailure("http", "no model answers abox ask", 403, undefined, undefined, "refused")));
    const refused = within(sheet).getByRole("alert");
    expect(refused).toHaveTextContent("no model answers abox ask");
    expect(refused).not.toHaveTextContent("Choose a model");
  });

  it("keeps the thread when the panel closes, a question still being answered too; Clear empties it", async () => {
    const calls = fakeBodyStreams();
    let sheet = await openPanel();
    expect(within(sheet).queryByRole("button", { name: "Clear" })).toBeNull();
    fireEvent.click(within(sheet).getByRole("button", { name: "How do I add a repository?" }));
    expect(calls.map((call) => call.args)).toEqual([{ question: "How do I add a repository?" }]);
    await act(async () => calls[0]?.resolve(ANSWER));
    fireEvent.click(within(sheet).getByRole("button", { name: "Clear" }));
    expect(within(sheet).queryByRole("list", { name: "Questions and answers" })).toBeNull();
    expect(within(sheet).getByText("Ask about abox or this box")).toBeInTheDocument();

    fireEvent.click(within(sheet).getByRole("button", { name: "Why does no run start?" }));
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    await act(async () => calls[1]?.resolve(ANSWER));
    fireEvent.click(screen.getByRole("button", { name: "Ask abox" }));
    sheet = await screen.findByRole("dialog", { name: "Ask abox" });
    expect(within(sheet).getByText("Why does no run start?")).toBeInTheDocument();
    expect(within(sheet).getByText("model acme/model-large · $0.0123")).toBeInTheDocument();
  });

  it("opens the thread as a page: the link goes to /ask and closes the panel", async () => {
    const sheet = await openPanel();
    fireEvent.click(within(sheet).getByRole("link", { name: "Open as a page" }));
    expect(window.location.pathname).toBe("/ask");
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
