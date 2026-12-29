import { config } from "../config";
import { copy, HARNESSES } from "../copy";

/**
 * The harness that the reader chose is one value for the whole page: `data-harness` on <html>. `public/theme.js` sets it before the
 * first paint, from the last visit or OpenCode's, and `public/site.js` when a switch is pressed, on every switch at once. What is
 * one harness's has its id in `data-for`, and CSS shows the chosen one's (styles.css). Without a script there is no value:
 * no switch shows, and all of what is a harness's does.
 */
export const nameOf = (id: string): string => config.harnessNames[id] ?? id;

/** Chooses the harness for the whole page, from the tabs of a command block (blocks.tsx, `Code`). `name`: one of its own for each switch. */
export function HarnessSwitch({ name }: { name: string }) {
  return (
    <fieldset className="abox-pick" aria-label={copy.harness.label}>
      {HARNESSES.map((id) => <label key={id}><input type="radio" name={name} value={id} />{nameOf(id)}</label>)}
    </fieldset>
  );
}
