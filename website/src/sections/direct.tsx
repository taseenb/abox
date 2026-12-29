import { copy } from "../copy";
import { direct } from "../copy-sections";
import { Code } from "../parts/blocks";
import { Figure } from "../parts/figure";
import { Prose, RichText, Section } from "../parts/text";

/**
 * Direct mode, the partner of "Autonomous run": the `session` figure, the column's whole width, then the three steps of a
 * session, each beside its command from 768 px (a harness's own in a tab).
 */
export function Direct() {
  return (
    <Section id="direct" label={direct.label} title={direct.title}
      figure={<Figure name="session" label={copy.figures.session}><RichText text={direct.caption} /></Figure>}
      after={
        <ol className="abox-numbered space-y-8 text-ink">
          {direct.steps.map((step, i) => (
            <li key={step.lead}>
              <span>{i + 1}</span>
              <div className="grid min-w-0 flex-1 gap-4 md:grid-cols-2 md:gap-12">
                <p className="max-w-[30rem]"><strong className="font-semibold">{step.lead}</strong> <RichText text={step.text} /></p>
                <div className="min-w-0">
                  {"code" in step ? <Code lines={step.code} /> : <Code name={`direct-${i + 1}`} byHarness={step.byHarness} />}
                </div>
              </div>
            </li>
          ))}
        </ol>
      }>
      <Prose paras={direct.body} />
    </Section>
  );
}
