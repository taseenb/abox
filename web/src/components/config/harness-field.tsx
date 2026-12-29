import { Field, NativeSelect } from "@/components/ui/fields";
import { useHarnesses } from "@/lib/settings";

/**
 * The harness a repository's or project's runs start on (`repos.set`'s and `projects.set`'s `harness`): none of its
 * own ("") or an installed harness. Shown only when the box has more than one harness installed, or when the entry
 * names one already (so it can be taken away); one the box no longer holds is still shown, marked.
 */
export function HarnessField({ id, value, onChange, fallback }: { id: string; value: string; onChange: (value: string) => void; fallback: string }) {
  const query = useHarnesses();
  const harnesses = query.data?.harnesses ?? [];
  const installed = harnesses.filter((h) => h.installed);
  if (installed.length < 2 && value === "") return null;
  const name = (h: { id: string; name: string }) => (h.name !== "" && h.name !== h.id ? `${h.name} (${h.id})` : h.id);
  const current = harnesses.find((h) => h.default);
  return (
    <Field label="Harness" htmlFor={id}>
      <NativeSelect id={id} value={value} onChange={(event) => onChange(event.target.value)}>
        <option value="">{current !== undefined ? `${fallback}: ${current.name !== "" ? current.name : current.id}` : fallback}</option>
        {installed.map((h) => (
          <option key={h.id} value={h.id}>
            {name(h)}
          </option>
        ))}
        {value !== "" && !installed.some((h) => h.id === value) ? <option value={value}>{value} (not installed)</option> : null}
      </NativeSelect>
    </Field>
  );
}
