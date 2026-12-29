import { Check } from "lucide-react";
import { useId } from "react";

import { ChoiceFrame, ChoiceRow, choiceAria, type ChoiceGroupProps } from "./radio-group";

/** Any number of choices, native checkboxes. `onChange` gets the new set in the options' order. */
export function CheckboxGroup<V extends string>({ options, value, onChange, ...frame }: ChoiceGroupProps<V> & { value: ReadonlyArray<V>; onChange: (value: V[]) => void }) {
  const base = useId();
  const toggle = (toggled: V) => onChange(options.filter((option) => (option.value === toggled) !== value.includes(option.value)).map((option) => option.value));
  return (
    <ChoiceFrame {...frame}>
      {options.map((option, index) => {
        const id = `${base}-${index}`;
        const checked = value.includes(option.value);
        return (
          <ChoiceRow
            key={option.value}
            id={id}
            option={option}
            checked={checked}
            orientation={frame.orientation}
            control={
              <span className="grid shrink-0">
                <input
                  id={id}
                  type="checkbox"
                  value={option.value}
                  checked={checked}
                  disabled={option.disabled}
                  onChange={() => toggle(option.value)}
                  {...choiceAria(id, option)}
                  className="peer col-start-1 row-start-1 size-4 cursor-[inherit] appearance-none rounded-sm border border-input bg-card shadow-xs transition-colors duration-150 checked:border-foreground checked:bg-foreground"
                />
                <Check aria-hidden="true" strokeWidth={3} className="pointer-events-none col-start-1 row-start-1 hidden size-3 place-self-center text-primary-foreground peer-checked:block" />
              </span>
            }
          />
        );
      })}
    </ChoiceFrame>
  );
}
