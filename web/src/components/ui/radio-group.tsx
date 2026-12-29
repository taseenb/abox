import { useId, type KeyboardEvent, type ReactNode } from "react";

import { cn } from "@/lib/cn";

export interface ChoiceOption<V extends string = string> {
  value: V;
  label: ReactNode;
  /** A line under the label, read out as the choice's description. */
  description?: ReactNode;
  disabled?: boolean;
}

export interface ChoiceGroupProps<V extends string> {
  /** The group's legend: a small muted line above the choices, or only read out with `hideLabel`. */
  label: string;
  hideLabel?: boolean;
  options: ReadonlyArray<ChoiceOption<V>>;
  /** Vertical (the default): a row per choice, the chosen one raised. Horizontal: the choices in a wrapping line. */
  orientation?: "vertical" | "horizontal";
  disabled?: boolean;
  className?: string;
}

/** The frame and the rows both groups share: a fieldset, a legend, a label per choice (its name) and its description. */
export function ChoiceFrame({
  role,
  label,
  hideLabel = false,
  orientation = "vertical",
  disabled = false,
  className,
  onKeyDown,
  children,
}: Omit<ChoiceGroupProps<string>, "options"> & { role?: "radiogroup"; onKeyDown?: (event: KeyboardEvent<HTMLFieldSetElement>) => void; children: ReactNode }) {
  return (
    <fieldset role={role} disabled={disabled} onKeyDown={onKeyDown} className={cn("min-w-0", disabled && "opacity-50", className)}>
      <legend className={cn("mb-1.5 text-label text-muted-foreground", hideLabel && "sr-only")}>{label}</legend>
      <div className={orientation === "horizontal" ? "flex flex-wrap gap-x-4 gap-y-2" : "flex flex-col gap-0.5"}>{children}</div>
    </fieldset>
  );
}

export function ChoiceRow({
  id,
  option,
  checked,
  orientation = "vertical",
  control,
}: {
  id: string;
  option: ChoiceOption;
  checked: boolean;
  orientation?: "vertical" | "horizontal" | undefined;
  control: ReactNode;
}) {
  const vertical = orientation === "vertical";
  return (
    <label
      htmlFor={id}
      className={cn(
        "flex min-w-0 cursor-pointer items-start gap-2.5 text-meta",
        vertical && "rounded-lg px-2.5 py-2 transition-colors hover:bg-raised",
        vertical && checked && "bg-raised",
        option.disabled === true && "cursor-not-allowed opacity-50 hover:bg-transparent",
      )}
    >
      {control}
      <span className="min-w-0">
        <span id={`${id}-label`} className="block leading-4 text-foreground">
          {option.label}
        </span>
        {option.description !== undefined ? (
          <span id={`${id}-description`} className="mt-0.5 block text-label text-muted-foreground">
            {option.description}
          </span>
        ) : null}
      </span>
    </label>
  );
}

/** The control's name is its label only; the description is read as its description. */
export const choiceAria = (id: string, option: ChoiceOption) => ({
  "aria-labelledby": `${id}-label`,
  "aria-describedby": option.description !== undefined ? `${id}-description` : undefined,
});

const STEP: Record<string, number> = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 };

/** The next enabled choice from `from` (wrapping), or the first or last one for Home and End; -1 when none is enabled. */
export function nextChoice(options: ReadonlyArray<ChoiceOption>, from: number, key: string): number {
  const enabled = options.flatMap((option, index) => (option.disabled === true ? [] : [index]));
  if (enabled.length === 0) return -1;
  if (key === "Home") return enabled[0] as number;
  if (key === "End") return enabled[enabled.length - 1] as number;
  const step = STEP[key];
  if (step === undefined) return -1;
  for (let i = 1; i <= options.length; i++) {
    const at = (((from + step * i) % options.length) + options.length) % options.length;
    if (options[at]?.disabled !== true) return at;
  }
  return -1;
}

/** One choice of a few, native radios. The arrow keys move and choose (wrapping, past a disabled choice); Home and End too. */
export function RadioGroup<V extends string>({
  options,
  value,
  onChange,
  name,
  ...frame
}: ChoiceGroupProps<V> & { value: V | null; onChange: (value: V) => void; name?: string }) {
  const base = useId();
  const group = name ?? base;
  const onKeyDown = (event: KeyboardEvent<HTMLFieldSetElement>) => {
    const target = event.target;
    if (!(target instanceof HTMLInputElement) || target.type !== "radio" || event.altKey || event.ctrlKey || event.metaKey) return;
    const from = options.findIndex((option) => option.value === target.value);
    const next = nextChoice(options, from, event.key);
    const option = options[next];
    if (option === undefined) return;
    event.preventDefault();
    onChange(option.value);
    event.currentTarget.querySelectorAll<HTMLInputElement>('input[type="radio"]')[next]?.focus();
  };
  return (
    <ChoiceFrame role="radiogroup" onKeyDown={onKeyDown} {...frame}>
      {options.map((option, index) => {
        const id = `${base}-${index}`;
        const checked = option.value === value;
        return (
          <ChoiceRow
            key={option.value}
            id={id}
            option={option}
            checked={checked}
            orientation={frame.orientation}
            control={
              <input
                id={id}
                type="radio"
                name={group}
                value={option.value}
                checked={checked}
                disabled={option.disabled}
                onChange={() => onChange(option.value)}
                {...choiceAria(id, option)}
                className="size-4 shrink-0 cursor-[inherit] appearance-none rounded-full border border-input bg-card shadow-xs transition-[border-color,border-width] duration-150 checked:border-[5px] checked:border-foreground"
              />
            }
          />
        );
      })}
    </ChoiceFrame>
  );
}
