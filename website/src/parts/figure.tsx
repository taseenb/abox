import type { ReactNode } from "react";

import type { FigureName } from "../figures.ts";
import { draw, pathOf, sizesOf, THEMES } from "../stills.ts";

/**
 * One of the brand's figures as a still: for each width of the page the drawing in both themes, of which the browser
 * loads the one it shows (`lazy`), and its captions as text over it. `enhance/figures.ts` puts the player over the
 * still, by `data-plays`. `label` says what the figure shows, and `children` is a line under it.
 */
export function Figure({ name, label, children }: { name: FigureName; label: string; children?: ReactNode }) {
  return (
    <figure data-figure={name} aria-label={label}>
      <div className="atlas scroll-mt-20" data-plays={name}>
        {sizesOf(name).map(([at, [width, height]]) => (
          <div key={at} className={`abox-still abox-at-${at}`}>
            {THEMES.map((theme) => (
              <img key={theme} className={`abox-in-${theme}`} src={pathOf(name, at, theme)} alt="" width={width} height={height} loading="lazy" decoding="async" />
            ))}
            <svg viewBox={`0 0 ${width} ${height}`} height={height} dangerouslySetInnerHTML={{ __html: draw(name, [width, height]).captions }} />
          </div>
        ))}
      </div>
      {children ? <figcaption className="mt-4 text-[14px] text-muted">{children}</figcaption> : null}
    </figure>
  );
}
