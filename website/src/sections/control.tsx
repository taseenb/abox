import { copy } from "../copy";
import { control } from "../copy-sections";
import { Figure } from "../parts/figure";
import { Points, Prose, RichText, Section } from "../parts/text";

/**
 * Security & Control: the headline and its lede beside the `control` figure (a request that gets its secret outside the
 * agents' reach), then the points under both, one list in columns.
 */
export function Control() {
  return (
    <Section id="control" label={control.label} title={control.title} beside
      figure={<Figure name="control" label={copy.figures.control}><RichText text={control.secrets} /></Figure>}
      after={<Points points={control.points} wide thirds />}>
      <Prose paras={[control.lede]} />
    </Section>
  );
}
