# website

abox's website: one static page that scrolls, prerendered with React at the build and never hydrated. `scripts/site.sh` joins it
with the docs (`site/`, at `/docs/`), previews both and publishes them (`scripts/site.sh`). Nothing here ships in a release (`.gitattributes`:
`/website export-ignore`) or reaches a box. Its figures are the brand's (`brand/README.md`, "The atlas").

```sh
cd website && npm ci
npm run dev        # the licences, the favicon, the figures and the social card from brand/, then Vite on http://127.0.0.1:5174
npm run build      # the same, the typecheck, the CSS, then the page rendered to dist/index.html
npm run preview    # dist/ on http://127.0.0.1:4174 (without the docs)
npm run card       # the link preview's picture, with Chrome, when the card changed
bash ../tests/fast.sh website   # the build and the page's rules
```

| Where | What |
|---|---|
| `src/copy.ts`, `src/copy-sections.ts` | Every word of the page: the header, the hero, the figures' labels and the footer; the eight sections. The sections and parts hold none. |
| `site.config.json` | The menu's links, the status chip, the harnesses' names and the site's address. |
| `src/page.tsx`, `src/sections/`, `src/parts/` | The page, its eight sections in order (`how`, `autonomous`, `direct`, `boxes`, `why`, `control`, `quickstart`, `faq`), the website's own parts: `header.tsx`, `footer.tsx`, `harness.tsx` (the harness that the reader chose: its switch, and what is one harness's), `text.tsx` (`RichText`, `Button`, `Chip`, `Section`, `Prose`) and `blocks.tsx` (`Code`, `Compare`, `Steps`, `Faq`). |
| `../brand/parts/` | The parts it shares (`@brand`): the wordmark, the badge and `Role` (a role's square in its colour, and its name from `brand/roles.json`). |
| `src/figures.ts` | Which of the brand's figures (`../brand/atlas/figures.ts`) the page shows, and the moment of the run that each step of "Autonomous run" tells. |
| `src/stills.ts`, `src/parts/figure.tsx` | The stills. A figure's drawing is a file for each theme and width (`/figures/NAME-WIDTH-THEME.svg`), and the browser loads the one it shows. Its captions are text in the page. |
| `src/enhance/figures.ts` | The one enhancement, a second input of the build (`assets/figures-HASH.js`, a module from the page's own origin, 112 kB at most): the brand's player takes the place of each still, at the same size and from the same moment. It marks the step of "How it works" that plays, and a press on a step takes the figure there. Without it the page is whole. |
| `scripts/assets.mjs` | Before each build: copies the fonts' licences and the favicon into `public/` (gitignored), draws the figures' stills into `public/figures/`, and writes the social card, `social-card.svg`: the hero's box in the dark theme, with the wordmark, the tagline and that its data is an example. The link preview shows its picture, `card/social-card.png`, which `scripts/card.mjs` takes. |
| `scripts/prerender.mjs` | After the build: renders the page into `dist/index.html`, names the player's script, adds its Content-Security-Policy and the link preview's tags (whole addresses, from `siteUrl`), and `404.html` (`src/missing.tsx`). |
| `words.deny` | The words the page never says (`brand/voice.md`, "Words to keep out"): one a line, whole and in any case; `=WORD` in its own case. |
| `public/theme.js`, `public/site.js` | The page's other scripts: the theme (the docs' key, so both parts have one) and the chosen harness before the first paint; the toggle, the harness's switches, the menu and the code blocks' copy buttons (shown only where the clipboard can be written). |

The page has five figures, in this order. `hero` shows a whole box, `how` one run, `boxes` the boxes of one laptop,
`session` a person's own session, and `control` a request that gets its secret in the proxy. On a phone, the box is seen from above and the run goes down the page. The hero's figure is under
its words. The box is in the first screen on a desktop (1440 by 800), and most of it on a phone (390 by 664).
A figure moves only while it is on screen, in a tab that is shown, and it has a button that pauses it. The other motion
is CSS (`src/styles.css`): each section rises as it comes into view, where the browser has scroll-driven animations.
Under reduced motion nothing moves, and every figure shows its still's moment.

The rules (`tests/website.test.sh`): nothing loads from another origin; no inline style or script; no raster file but the link preview's picture;
every link has its target; the first load, the hero's drawing included, stays under 250 kB, with no React in it,
`index.html` under 80 kB and the player's script, which runs after the first paint, under 112 kB; the page reads
without JavaScript (each section's label and headline, the FAQ's questions, the problem rows, the roles' names); no
copy button shows without JavaScript; the social card is in `dist/`; each figure is labelled, its drawings are
`brand/atlas`'s and 60 kB at most (12 kB gzipped), and its captions are in the page; the player stops where it must;
each step has its moment of the run; every headline is balanced. And the facts gate: every `abox ...` line of the
page's code is a command, verb or flag of the CLI (the client's own registry, built for the test); the cost limits,
the stall window and the supported systems are the code's (read from it at each run); the release is `VERSION`'s; no
word of `words.deny`; under reduced motion nothing moves. Change a fact in the code and the page must follow.
