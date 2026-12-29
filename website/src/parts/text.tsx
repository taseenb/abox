import type { ReactNode } from "react";

import roles from "@brand/roles.json";
import { Role } from "@brand/parts/role";
import type { Rich, Role as RoleId } from "../copy";
import type { Point } from "../copy-sections";

/** A role's name, `brand/roles.json`'s: a rename is one value there. */
function nameOf(role: RoleId): string {
  const found = roles.roles.find((r) => r.role === role);
  if (!found) throw new Error(`no role ${role} in brand/roles.json`);
  return found.name;
}

const CODE = "code-run";
/** A `Rich` text of `copy.ts`: its strings as they are, its code runs in mono, a role as its square and name. */
export function RichText({ text }: { text: Rich }) {
  return (
    <>
      {text.map((run, i) => {
        if (typeof run === "string") return run;
        if ("code" in run) return <code key={i} className={CODE}>{run.code}</code>;
        if ("role" in run) return <Role key={i} role={run.role} name={nameOf(run.role)} className="text-ink" />;
        return (
          <strong key={i} className="font-semibold text-ink">
            {run.strong}
          </strong>
        );
      })}
    </>
  );
}

/** A link styled as a button: in the ink, or outlined. A link, never a script. */
export function Button({ kind, href, children }: { kind: "main" | "outline"; href: string; children: ReactNode }) {
  const look =
    kind === "main"
      ? "bg-ink text-bg hover:opacity-85"
      : "border border-edge text-ink hover:border-ink";
  return (
    <a href={href} className={`inline-flex items-center rounded-control px-4 py-2 text-[15px] font-medium no-underline ${look}`}>
      {children}
    </a>
  );
}

/** The status chip: mono type in small capitals, a hairline, and a still dot in the ink. */
export function Chip({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex items-center gap-2 rounded-control border border-line px-2 py-0.5 font-mono text-[12px] uppercase tracking-wider text-muted">
      <span className="inline-block size-1.5 rounded-full bg-ink" aria-hidden="true" />
      {children}
    </span>
  );
}

/**
 * A section after the hero: its anchor, its name as a small label,
 * its headline (`<h2>`, balanced so that no line strands a word), its body and its figure, with the
 * spacing between sections and the rise on first view. From 1200 px the head is two columns: the
 * label and the headline on the left five, the body's first part (`children`: the lede and the prose) on the right
 * seven; the figure and `after` (the tables, the run's steps) span the column under them. With `beside`, the headline and
 * `children` sit beside the figure from 1200 px, and `after` runs the whole width under both (Control's list).
 */
export function Section({ id, label, title, figure, beside = false, after, children }:
  { id: string; label?: string; title: string; figure?: ReactNode; beside?: boolean; after?: ReactNode; children?: ReactNode }) {
  const heading = (
    <div>
      {label ? <p className="font-mono text-[12px] tracking-wide text-muted">{label}</p> : null}
      <h2 id={`${id}-title`} className="mt-2 max-w-[40rem] text-balance text-[24px] leading-[1.1] md:text-[30px] lg:text-[38px]">
        {title}
      </h2>
    </div>
  );
  const inner = beside && figure ? (
    <div className="grid gap-10 lg:grid-cols-12 lg:items-center lg:gap-12">
      <div className="lg:col-span-6">
        {heading}
        <div className="mt-6">{children}</div>
      </div>
      <div className="lg:col-span-6">{figure}</div>
    </div>
  ) : (
    <div className="lg:grid lg:grid-cols-12 lg:gap-x-12">
      <div className="lg:col-span-5">{heading}</div>
      {children ? <div className="mt-8 lg:col-span-7 lg:mt-0 lg:pt-8">{children}</div> : null}
    </div>
  );
  return (
    <section id={id} aria-labelledby={`${id}-title`} className="wrap scroll-mt-20 py-8 md:py-12 lg:py-16">
      <div className="abox-rise">
        {inner}
        {!beside && figure ? <div className="mt-10">{figure}</div> : null}
        {after ? <div className="mt-12">{after}</div> : null}
      </div>
    </section>
  );
}

/** Points, each ruled on its left (styles.css) with its lead in bold: in a column, or in two from 768 px with `wide` (three from 1200 px with `thirds`). */
export function Points({ points, wide = false, thirds = false, className = "" }: { points: readonly Point[]; wide?: boolean; thirds?: boolean; className?: string }) {
  return (
    <ul className={`abox-points text-ink ${wide ? `grid gap-x-12 gap-y-6 md:grid-cols-2${thirds ? " lg:grid-cols-3 lg:gap-y-10" : ""}` : "space-y-3"} ${className}`.trim()}>
      {points.map((point) => <li key={point.lead}><strong>{point.lead}</strong> <RichText text={point.text} /></li>)}
    </ul>
  );
}

/** Paragraphs of `Rich` text, in the reading measure. */
export function Prose({ paras }: { paras: readonly Rich[] }) {
  return (
    <div className="max-w-[40rem] space-y-4 text-[16px] text-ink lg:text-[18px]">
      {paras.map((p, i) => (
        <p key={i}>
          <RichText text={p} />
        </p>
      ))}
    </div>
  );
}
