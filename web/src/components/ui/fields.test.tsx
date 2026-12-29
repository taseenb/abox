import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { Button } from "./button";
import { NativeSelect, OptionSelect, SyncedInput, TextInput } from "./fields";
import { Meter } from "./meter";

describe("OptionSelect", () => {
  const options = [["a", "Alpha"], ["b", "Beta"]] as const;

  it("offers 'any' first, then the options, and reports a choice", () => {
    const onChange = vi.fn();
    render(<OptionSelect aria-label="Pick" anyLabel="Any letter" value="" onChange={onChange} options={options} />);
    expect([...screen.getByLabelText("Pick").querySelectorAll("option")].map((o) => o.textContent)).toEqual(["Any letter", "Alpha", "Beta"]);
    fireEvent.change(screen.getByLabelText("Pick"), { target: { value: "b" } });
    expect(onChange).toHaveBeenCalledTimes(1);
  });

  it("keeps showing a value the list does not have (a pasted link) instead of reading as 'any'", () => {
    render(<OptionSelect aria-label="Pick" anyLabel="Any letter" value="zeta" onChange={() => undefined} options={options} />);
    expect(screen.getByLabelText("Pick")).toHaveValue("zeta");
    expect([...screen.getByLabelText("Pick").querySelectorAll("option")].map((o) => o.textContent)).toEqual(["Any letter", "zeta", "Alpha", "Beta"]);
  });
});

describe("SyncedInput", () => {
  function Harness() {
    const [url, setUrl] = useState("first");
    return (
      <form
        onSubmit={(event) => {
          event.preventDefault();
          setUrl(String(new FormData(event.currentTarget).get("q")));
        }}
      >
        <SyncedInput aria-label="Words" name="q" value={url} />
        <button type="button" onClick={() => setUrl("from the back button")}>
          move the URL
        </button>
        <p data-testid="url">{url}</p>
      </form>
    );
  }

  it("holds what is typed until the form submits it", async () => {
    render(<Harness />);
    const input = screen.getByLabelText("Words");
    await userEvent.clear(input);
    await userEvent.type(input, "typed");
    expect(input).toHaveValue("typed");
    expect(screen.getByTestId("url")).toHaveTextContent("first");
  });

  it("keeps the focus and the caret when Enter submits it (the input is not replaced)", async () => {
    render(<Harness />);
    const input = screen.getByLabelText("Words");
    await userEvent.clear(input);
    await userEvent.type(input, "typed{Enter}");
    expect(screen.getByTestId("url")).toHaveTextContent("typed");
    expect(screen.getByLabelText("Words")).toBe(input); // the same element
    expect(input).toHaveFocus();
  });

  it("takes the outside value again when it moves, dropping what was typed", async () => {
    render(<Harness />);
    const input = screen.getByLabelText("Words");
    await userEvent.type(input, " and more");
    fireEvent.click(screen.getByRole("button", { name: "move the URL" }));
    expect(input).toHaveValue("from the back button");
  });
});

describe("Meter", () => {
  it("is a progress bar with a name, clamped to 0 to 100", () => {
    const { rerender } = render(<Meter value={46.4} label="Spend" />);
    expect(screen.getByRole("progressbar", { name: "Spend" })).toHaveAttribute("aria-valuenow", "46");
    rerender(<Meter value={250} label="Spend" />);
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "100");
    rerender(<Meter value={-5} label="Spend" />);
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "0");
  });
  it("colours the fill by tone", () => {
    const { rerender } = render(<Meter value={50} label="x" tone="danger" />);
    expect(screen.getByRole("progressbar").firstElementChild).toHaveClass("bg-destructive");
    rerender(<Meter value={50} label="x" tone="warning" />);
    expect(screen.getByRole("progressbar").firstElementChild).toHaveClass("bg-warning");
  });
});

describe("the edge of a control", () => {
  it("uses the input border (3:1), not the faint divider colour, on the text input, the select and the outline button", () => {
    render(
      <div>
        <TextInput aria-label="Text" />
        <NativeSelect aria-label="Pick" />
        <Button variant="outline">Clear</Button>
        <Button variant="ghost">Quiet</Button>
      </div>,
    );
    for (const element of [screen.getByLabelText("Text"), screen.getByLabelText("Pick"), screen.getByRole("button", { name: "Clear" })]) {
      expect(element.className).toMatch(/(^| )border-input( |$)/);
    }
    expect(screen.getByRole("button", { name: "Quiet" }).className).not.toMatch(/(^| )border( |-|$)/);
  });
});
