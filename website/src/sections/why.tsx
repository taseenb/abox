import { why } from "../copy-sections";
import { Compare } from "../parts/blocks";
import { Prose, Section } from "../parts/text";

/** Why now: the headline, two paragraphs, then the table of problems solved, the column's
 * whole width. No figure. */
export function Why() {
  const table = (
    <>
      <h3 className="text-[22px]">{why.problems.title}</h3>
      <div className="mt-6">
        <Compare head={why.problems.head} rows={why.problems.rows} />
      </div>
    </>
  );
  return (
    <Section id="why" label={why.label} title={why.title} after={table}>
      <Prose paras={why.body} />
    </Section>
  );
}
