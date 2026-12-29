import { copy } from "../copy";
import { autonomous } from "../copy-sections";
import { Steps } from "../parts/blocks";
import { Figure } from "../parts/figure";
import { Points, Prose, Section } from "../parts/text";

/**
 * Autonomous run: the six steps with each role by its square and name, beside the `how` figure from 1200 px and under it below that
 * (one run; on a phone the lane goes down the page), then many runs at the same time, then one task over several sessions.
 */
export function Autonomous() {
  return (
    <Section id="autonomous" label={autonomous.label} title={autonomous.title}
      after={
        <>
          <div className="lg:grid lg:grid-cols-[1fr_640px] lg:items-start lg:gap-12">
            <div className="lg:sticky lg:top-20 lg:order-last">
              <Figure name="how" label={copy.figures.how} />
            </div>
            <div className="mt-8 min-w-0 lg:mt-0">
              <Steps steps={autonomous.steps} show={autonomous.show} />
            </div>
          </div>
          <h3 className="mt-16 text-[22px]">{autonomous.parallel.title}</h3>
          <div className="mt-6"><Points points={autonomous.parallel.points} wide /></div>
          <h3 className="mt-14 text-[22px]">{autonomous.long.title}</h3>
          <div className="mt-6"><Points points={autonomous.long.points} wide /></div>
        </>
      }>
      <Prose paras={autonomous.body} />
    </Section>
  );
}
