import { faq } from "../copy-sections";
import { Faq as Question } from "../parts/blocks";
import { Section } from "../parts/text";

/** FAQ: nine questions that open without JavaScript. */
export function Faq() {
  return (
    <Section id="faq" title={faq.title}>
      <div className="border-t border-line">
        {faq.items.map((item) => (
          <Question key={item.q} q={item.q} a={item.a} />
        ))}
      </div>
    </Section>
  );
}
