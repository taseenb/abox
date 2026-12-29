import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { nextChoice, RadioGroup, type ChoiceOption } from "./radio-group";

type Variant = "" | "low" | "high" | "max";
const VARIANTS: ReadonlyArray<ChoiceOption<Variant>> = [
  { value: "", label: "The model's own default", description: "high, for this model" },
  { value: "low", label: "low" },
  { value: "high", label: "high", disabled: true },
  { value: "max", label: "max", description: "The most reasoning, the slowest" },
];

function Harness({ start = "", onChange }: { start?: Variant | null; onChange?: (value: Variant) => void }) {
  const [value, setValue] = useState<Variant | null>(start);
  return (
    <RadioGroup
      label="Variant"
      options={VARIANTS}
      value={value}
      onChange={(next) => {
        setValue(next);
        onChange?.(next);
      }}
    />
  );
}

describe("RadioGroup", () => {
  it("is a radio group named by its legend, a radio per option named by its label and described by its description", () => {
    render(<Harness start="max" />);
    const group = screen.getByRole("radiogroup", { name: "Variant" });
    expect(group).toBeInTheDocument();
    expect(screen.getAllByRole("radio").map((radio) => radio.getAttribute("value"))).toEqual(["", "low", "high", "max"]);
    expect(screen.getByRole("radio", { name: "max" })).toBeChecked();
    expect(screen.getByRole("radio", { name: "max" })).toHaveAccessibleDescription("The most reasoning, the slowest");
    expect(screen.getByRole("radio", { name: "low" })).not.toHaveAttribute("aria-describedby");
    expect(screen.getByRole("radio", { name: "high" })).toBeDisabled();
  });

  it("reports a click, and checks nothing for a null value", () => {
    const onChange = vi.fn();
    render(<Harness start={null} onChange={onChange} />);
    expect(screen.getAllByRole("radio").filter((radio) => (radio as HTMLInputElement).checked)).toHaveLength(0);
    fireEvent.click(screen.getByText("low"));
    expect(onChange).toHaveBeenLastCalledWith("low");
    expect(screen.getByRole("radio", { name: "low" })).toBeChecked();
  });

  it("moves and chooses with the arrow keys, past a disabled option, wrapping; Home and End too", () => {
    const onChange = vi.fn();
    render(<Harness start="low" onChange={onChange} />);
    const radio = (name: string) => screen.getByRole("radio", { name });
    fireEvent.keyDown(radio("low"), { key: "ArrowDown" });
    expect(radio("max")).toBeChecked(); // "high" is disabled
    expect(radio("max")).toHaveFocus();
    fireEvent.keyDown(radio("max"), { key: "ArrowRight" });
    expect(radio("The model's own default")).toBeChecked(); // wraps
    fireEvent.keyDown(radio("The model's own default"), { key: "ArrowUp" });
    expect(radio("max")).toBeChecked();
    fireEvent.keyDown(radio("max"), { key: "Home" });
    expect(radio("The model's own default")).toHaveFocus();
    fireEvent.keyDown(radio("The model's own default"), { key: "End" });
    expect(radio("max")).toBeChecked();
    expect(onChange.mock.calls.map((call) => call[0])).toEqual(["max", "", "max", "", "max"]);
    fireEvent.keyDown(radio("max"), { key: "a" });
    fireEvent.keyDown(radio("max"), { key: "ArrowDown", metaKey: true });
    expect(onChange).toHaveBeenCalledTimes(5);
  });

  it("disables every choice when the group is disabled", () => {
    render(<RadioGroup label="Variant" options={VARIANTS} value="" onChange={() => undefined} disabled />);
    for (const radio of screen.getAllByRole("radio")) expect(radio).toBeDisabled();
  });
});

describe("nextChoice", () => {
  const options = [{ value: "a", label: "a", disabled: true }, { value: "b", label: "b" }, { value: "c", label: "c" }];
  it("skips the disabled, wraps, and has nothing for an unknown key or no enabled choice", () => {
    expect(nextChoice(options, 2, "ArrowDown")).toBe(1);
    expect(nextChoice(options, 1, "ArrowUp")).toBe(2);
    expect(nextChoice(options, -1, "ArrowDown")).toBe(1); // nothing chosen yet
    expect(nextChoice(options, 2, "Home")).toBe(1);
    expect(nextChoice(options, 1, "End")).toBe(2);
    expect(nextChoice(options, 1, "Enter")).toBe(-1);
    expect(nextChoice([{ value: "a", label: "a", disabled: true }], 0, "ArrowDown")).toBe(-1);
  });
});
