import { copy } from "../copy";
import { boxes } from "../copy-sections";
import { Figure } from "../parts/figure";
import { Prose, Section } from "../parts/text";

/** The boxes that one laptop reaches, with the figure of them across the page. */
export function Boxes() {
  return (
    <Section id="boxes" label={boxes.label} title={boxes.title} figure={<Figure name="boxes" label={copy.figures.boxes} />}>
      <Prose paras={boxes.body} />
    </Section>
  );
}
