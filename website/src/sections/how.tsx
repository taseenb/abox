import { copy } from "../copy";
import { how } from "../copy-sections";
import { Figure } from "../parts/figure";
import { Points, Prose, RichText, Section } from "../parts/text";

/**
 * How it works: "What is abox" as the lede, with what it is good for as points; the two modes, side by side from 768 px, at the same
 * weight, each with its lane as a figure of the same size. Each mode has a section of its own next.
 */
export function How() {
  const both = (
      <div className="grid gap-10 md:grid-cols-2 md:gap-12">
        {how.modes.map((mode) => (
          <div key={mode.title}>
            <h3 className="text-[22px]">{mode.title}</h3>
            <p className="mt-3 text-[16px] text-ink lg:text-[18px]"><RichText text={mode.text} /></p>
            <div className="my-6">
              <Figure name={mode.figure} label={copy.figures[mode.figure]} />
            </div>
            <Points points={mode.points} />
          </div>
        ))}
      </div>
  );
  return (
    <Section id="how" label={how.label} title={how.title} after={both}>
      <Prose paras={how.lede} />
      <Points points={how.points} className="mt-6 max-w-[40rem] text-[16px] lg:text-[18px]" />
    </Section>
  );
}
