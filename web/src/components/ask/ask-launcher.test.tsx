import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { RouterProvider } from "@/lib/router";
import { fakeBodyStreams } from "@/test-stream";

import type * as Form from "./ask-form";
import { AskLauncher } from "./ask-launcher";
import { AskProvider } from "./ask-state";

/**
 * The panel is drawn by the header, above the page's error boundary: one of its own keeps a failed draw inside it. The
 * thread outlives the panel, so an answer that cannot be drawn has a boundary of its own, which Clear gets past.
 */

const broken = vi.hoisted(() => ({ form: false }));

vi.mock("@/lib/markdown", () => ({
  Markdown: ({ text }: { text: string }) => {
    if (text === "boom") throw new Error("the answer could not be drawn");
    return <p>{text}</p>;
  },
}));

vi.mock("./ask-form", async (original) => {
  const { AskForm } = await original<typeof Form>();
  return {
    AskForm: (props: Parameters<typeof AskForm>[0]) => {
      if (broken.form) throw new Error("the form could not be drawn");
      return <AskForm {...props} />;
    },
  };
});

function renderPage() {
  render(
    <RouterProvider>
      <AskProvider>
        <p>the page</p>
        <AskLauncher />
      </AskProvider>
    </RouterProvider>,
  );
}

describe("the ask panel's error boundaries", () => {
  it("shows a panel that failed to draw in a dialog and keeps the page; closing it lets the panel open again", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    broken.form = true;
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Ask abox" }));
    const failed = await screen.findByRole("dialog", { name: "Ask abox could not be shown" });
    expect(failed).toHaveTextContent("the form could not be drawn");
    expect(screen.getByText("the page")).toBeInTheDocument();
    fireEvent.click(within(failed).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    broken.form = false;
    fireEvent.click(screen.getByRole("button", { name: "Ask abox" }));
    expect(await screen.findByRole("dialog", { name: "Ask abox" })).toBeInTheDocument();
  });

  it("shows an answer that failed to draw in the panel, and its thread's Clear gets past it", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const calls = fakeBodyStreams();
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Ask abox" }));
    const sheet = await screen.findByRole("dialog", { name: "Ask abox" });
    fireEvent.change(within(sheet).getByRole("textbox", { name: "Question" }), { target: { value: "Why?" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    await act(async () => calls[0]?.resolve({ text: "boom", model: "acme/model-large", costUSD: 0, unpriced: true }));

    const failed = within(sheet).getByRole("alert");
    expect(failed).toHaveTextContent("An answer could not be shown");
    expect(failed).toHaveTextContent("the answer could not be drawn");
    expect(screen.getByRole("dialog", { name: "Ask abox" })).toBe(sheet);
    fireEvent.click(within(failed).getByRole("button", { name: "Clear the thread" }));
    expect(within(sheet).queryByRole("alert")).toBeNull();
    expect(within(sheet).getByText("Ask about abox or this box")).toBeInTheDocument();

    fireEvent.change(within(sheet).getByRole("textbox", { name: "Question" }), { target: { value: "And now?" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    await act(async () => calls[1]?.resolve({ text: "fine", model: "acme/model-large", costUSD: 0, unpriced: true }));
    expect(within(sheet).getByText("fine")).toBeInTheDocument();
  });
});
