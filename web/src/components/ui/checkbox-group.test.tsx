import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { CheckboxGroup } from "./checkbox-group";
import type { ChoiceOption } from "./radio-group";

type Filter = "keyed" | "tools" | "free";
const FILTERS: ReadonlyArray<ChoiceOption<Filter>> = [
  { value: "keyed", label: "Key on the box", description: "A key sealed, or a sign-in" },
  { value: "tools", label: "Uses tools" },
  { value: "free", label: "Free", disabled: true },
];

describe("CheckboxGroup", () => {
  it("is a group named by its legend, a checkbox per option, checked from the value", () => {
    render(<CheckboxGroup label="Filters" options={FILTERS} value={["tools"]} onChange={() => undefined} orientation="horizontal" />);
    expect(screen.getByRole("group", { name: "Filters" })).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Uses tools" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Key on the box" })).not.toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Key on the box" })).toHaveAccessibleDescription("A key sealed, or a sign-in");
    expect(screen.getByRole("checkbox", { name: "Free" })).toBeDisabled();
  });

  it("adds and removes a choice, reporting the set in the options' order", () => {
    const onChange = vi.fn();
    function Harness() {
      const [value, setValue] = useState<Filter[]>(["tools"]);
      return (
        <CheckboxGroup
          label="Filters"
          hideLabel
          options={FILTERS}
          value={value}
          onChange={(next) => {
            setValue(next);
            onChange(next);
          }}
        />
      );
    }
    render(<Harness />);
    expect(screen.getByText("Filters")).toHaveClass("sr-only");
    fireEvent.click(screen.getByRole("checkbox", { name: "Key on the box" }));
    expect(onChange).toHaveBeenLastCalledWith(["keyed", "tools"]);
    fireEvent.click(screen.getByText("Uses tools"));
    expect(onChange).toHaveBeenLastCalledWith(["keyed"]);
    expect(screen.getByRole("checkbox", { name: "Uses tools" })).not.toBeChecked();
  });
});
