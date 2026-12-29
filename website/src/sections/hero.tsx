import { config, docsLink, status } from "../config";
import { copy } from "../copy";
import { Figure } from "../parts/figure";
import { Button, Chip, RichText } from "../parts/text";

/**
 * The hero: the words, and under them the `hero` figure, a whole box at work, which has the rest of the first screen. From
 * 768 px the headline and the status chip are at the left, and the sub-line and the two buttons at the right. The figure
 * has its own words in its top corners (the status and a task's card), so nothing of the page is over it. Under 768 px
 * the chip is under the figure.
 */
export function Hero() {
  const { hero } = copy;
  return (
    <section id="top" aria-labelledby="top-title" className="wrap grid pt-3 pb-4 md:grid-cols-[1fr_300px] md:grid-rows-[auto_1fr] md:pt-6 lg:grid-cols-[1fr_360px]">
      <h1 id="top-title" className="text-balance text-[clamp(24px,calc((100vw-40px)/12.9),30px)] leading-[1.1] md:max-w-[14ch] md:text-[40px] md:leading-[1.05] lg:text-[48px]">
        {hero.headline}
      </h1>
      <div className="z-1 mt-2 md:col-start-2 md:row-span-2 md:row-start-1 md:mt-1">
        <p className="text-pretty text-[15px] leading-[1.45] text-muted lg:text-[16px] lg:leading-[1.5]">
          <RichText text={hero.sub} />
        </p>
        <div className="mt-4 flex flex-wrap gap-3">
          <Button kind="main" href="#quickstart">{hero.install}</Button>
          <Button kind="outline" href={docsLink}>{hero.docs}</Button>
        </div>
      </div>
      {config.status.show ? (
        <p className="z-1 order-last mt-4 md:order-none md:mt-3">
          <Chip>{status}</Chip>
        </p>
      ) : null}
      <div className="mt-2 md:col-span-2 md:mt-0">
        <Figure name="hero" label={copy.figures.hero} />
      </div>
    </section>
  );
}
