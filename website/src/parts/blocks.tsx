import { Fragment } from "react";

import { copy, HARNESSES, type Rich } from "../copy";
import type { Step } from "../copy-sections";
import { HarnessSwitch } from "./harness";
import { RichText } from "./text";

/**
 * A command block: mono, scrolling sideways inside itself so the page never does, and a copy
 * button that `public/site.js` shows and runs, above the code (styles.css). Hidden in the HTML: without JavaScript, or
 * without the clipboard, no dead button shows. With `byHarness`, the block has a tab for each harness, beside the copy button, and shows
 * the chosen one's lines. A line that starts with "#" is a comment: muted, and left out of the copy (zsh takes none that is pasted).
 */
export function Code(props: { lines: readonly string[] } | { name: string; byHarness: Record<(typeof HARNESSES)[number], readonly string[]> }) {
  const look = "overflow-x-auto p-4 text-[14px] leading-relaxed text-ink";
  return (
    <div className="abox-code relative rounded-panel border border-line bg-surface">
      {"lines" in props ? <pre className={look}><code>{props.lines.map((line, i) => <Fragment key={i}>{i > 0 ? "\n" : null}{line.startsWith("#") ? <i>{line}</i> : line}</Fragment>)}</code></pre> : (
        <>
          <HarnessSwitch name={props.name} />
          {HARNESSES.map((id) => <pre key={id} data-for={id} className={look}><code>{props.byHarness[id].join("\n")}</code></pre>)}
        </>
      )}
      <button type="button" hidden data-copy data-label-copy={copy.copyButton.copy} data-label-copied={copy.copyButton.copied}
        aria-live="polite">
        {copy.copyButton.copy}
      </button>
    </div>
  );
}

/**
 * Rows of cells (the problems of "Why now"): a table from 768 px; below, each row a card, each cell
 * under its column's name (`data-label`, drawn by CSS).
 */
export function Compare({ head, rows }: { head: readonly string[]; rows: readonly (readonly Rich[])[] }) {
  return (
    <table className="abox-compare w-full border-collapse text-left">
      <thead>
        <tr>
          {head.map((h, i) => (
            <th key={i} scope="col" className="border-b border-edge px-4 py-3 font-mono text-[12px] font-normal text-muted">
              {h}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {rows.map((row, r) => (
          <tr key={r} className="border-b border-line">
            {row.map((cell, c) => (
              <td key={c} data-label={head[c]} className={`px-4 py-4 align-top ${c === 0 ? "text-ink" : "text-muted"}`}>
                <RichText text={cell} />
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/**
 * Numbered steps. `show` names the button each number becomes once a script plays the figure beside them
 * (`enhance/figures.ts`), which also marks the step that plays (styles.css).
 */
export function Steps({ steps, show }: { steps: readonly Step[]; show: string }) {
  return (
    <ol className="abox-numbered space-y-5 text-ink" data-steps={show}>
      {steps.map((step, i) => (
        <li key={i}>
          <span>{i + 1}</span>
          <p>
            <RichText text={step.text} />
          </p>
        </li>
      ))}
    </ol>
  );
}

/** A question and its answer: a `<details>`, so it opens without JavaScript; the question is an `<h3>`. */
export function Faq({ q, a }: { q: string; a: Rich }) {
  return (
    <details className="group border-b border-line py-4">
      <summary className="flex cursor-pointer list-none items-start justify-between gap-4 [&::-webkit-details-marker]:hidden">
        <h3 className="text-[18px] text-ink">{q}</h3>
        <span aria-hidden="true" className="font-mono text-[18px] text-muted group-open:rotate-45">+</span>
      </summary>
      <p className="mt-3 max-w-[40rem] text-ink">
        <RichText text={a} />
      </p>
    </details>
  );
}
