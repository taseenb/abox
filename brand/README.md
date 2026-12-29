# brand

The one source of abox's look. Nothing here runs on a box (`.gitattributes`: `/brand/** export-ignore`); only the generated marks
(`marks/gen/` and `marks/readme/`) ship in the release tree, for the README's logo and picture.

| File | What |
|---|---|
| `tokens.json` | The source: the colours of both themes, the agents' colours and the motion (`look`: the breath, the pulse, the entry, the hover, the frame rate and the easing), and what the docs site and the website use (`brand`: the type and its scale, and the radii). Edit colours here only. The website's rise as a section comes into view has no token: it is tied to the scroll (`entry 0% entry 15%`), not to a time. |
| `voice.md` | The voice guide: the positioning, the voice, the glossary, the taglines (with the social card's line), the roles and the drawings, and the words to keep out. The website's copy and the docs follow it; `tests/docs.test.sh` and `website/words.deny` check the words to keep out. |
| `roles.json` | The four roles, in order: `role`, `name` (lower case, the role's only name) and `colour` (a key of the look's agents). |
| `marks/` | The wordmark, `abox` in Geist Mono (weight 500, tracking -0.045 em), as outlines: the logo. The badge: a box from its corner, a solid cube in a hexagon's outline, for a favicon and other small places. Both in `currentColor`; the SVG is the source. |
| `marks/gen/` | Generated: the wordmark in each theme's ink, for a page with no CSS (`-dark` is for a dark ground), `logo-*.svg`, the badge beside it, for the README, and `favicon.svg`, the badge in the dark theme's ink on a dark rounded square, for a light tab and a dark one. The docs site's build copies the wordmark's two (its logo), the favicon, and `fonts/` with their licences (`site/src/theme.mjs`). |
| `marks/readme/` | Generated: the README's picture of a box, a still of `atlas/` for each theme. |
| `icons/` | The SVG sources of the extension icons that abox draws itself: `container.svg`, `extension.svg` and `terminal.svg`. `extensions/ICONS.md` says which icon uses which and how to make the PNG. |
| `text/art.json` | The terminal's drawings, version 3: the badge as text (`rows`, three rows of 7 columns). `build.mjs` copies them, with `roles.json`, to `cli/internal/look/art.json`. |
| `fonts/` | Geist for text, and Geist Mono for display and code: one upright variable `.woff2` each (Latin), its OFL 1.1 licence, and `fonts.json` (each family's roles, where it came from, its SHA-256). |
| `css/tokens.css` | Generated: every token as a CSS variable (`--look-*`, `--agent-*`, `--motion-*` as the web UI's kit names them, `--neon-*` and `--brand-*`). Light by default; dark under `data-theme="dark"`, or on a dark system with no choice. |
| `css/fonts.css` | Generated: the fonts' `@font-face` rules, with paths relative to `css/`. |
| `css/parts.css` | Written by hand: the classes of `parts/`, in the tokens' variables only. |
| `parts/` | The React parts that the surfaces share through their `@brand` alias: `Wordmark`, `Badge` and `Role` (a role's square and name). A part imports only `react` or a relative path, sets no `style` attribute, takes its data as props and its classes from `css/parts.css`. |
| `gen/` | The maths of the signal line: `wave.ts` draws values as steps, or a line from a seed (`rng.ts`). The same input gives the same bytes. The web UI's `Wave` (`web/src/components/look/wave.tsx`) draws it. |
| `atlas/` | How every surface draws abox's runs: one set of parts and one data format for a drawing of many boxes, one box or one run ("The atlas", below), with its CSS and its `gallery/`. |
| `build.mjs` | Writes every generated file. Plain Node, no dependency. |
| `brand.test.mjs`, `parts.test.mjs`, `gen.test.mjs`, `atlas-*.test.mjs` | Its tests (the atlas's share `atlas-fixtures.mjs`): `bash tests/fast.sh brand`. |

After an edit of `tokens.json`, `fonts/fonts.json`, `roles.json`, `text/art.json` or a mark:

```sh
node brand/build.mjs                 # writes cli/internal/look/tokens.json and art.json, css/, marks/gen/ and marks/readme/
(cd web && npm run build)            # the web UI's tokens, and its build
node scripts/dev/kit.mjs             # the page kit's copy in the client
```

Commit the source and every generated file together. `node brand/build.mjs --check` and the Go tests
`TestTheTokensAreTheBrands` and `TestTheArtIsTheBrands` (`cli/internal/look`) fail when a generated file differs. Never
edit `cli/internal/look/tokens.json` or `art.json` by hand.

The neutrals have no tint, and colour is for the agents and the states only: focus, links, the main button and `info` take
the ink (`focus` equals `ink`), so a link in running text is underlined. Each role has two colours for each theme. A line
or a word takes `--agent-ROLE`, which has the contrast for it. A solid takes `--neon-ROLE`, the dark theme's colour, on both grounds.

The colours are in OKLCH (`oklch(L C h)`), opaque and inside sRGB. `cli/internal/look`'s tests check their contrast,
their distances (also under protan and deutan colour vision) and their gamut. `go test ./internal/look -run Palette -v`
(in `cli/`) prints each colour's sRGB value and contrast.

## The atlas

The atlas draws abox's work with parts that any surface can put together, at three distances: **many boxes**,
**one box** and **one run**. The web UI, the website, the docs and the README draw with it. Its gallery has every figure of each surface, every part and every state: `./scripts/dev/atlas-gallery.sh`.

A surface gives it three things: a **world** (the boxes, with their runs and sessions, at one moment), a **focus** (nothing, a box, a run, or a
run's gate, or a box's session) and an **angle** (from the corner, from above, or as on a phone). It never places a part by hand.

**Movement.** Nothing appears, goes or jumps in one frame: a part knows how long ago a thing happened, and `atlas/motion.ts` turns that into how much of
it is there. A new part takes its movement from that file. A test plays every story and fails when a solid or an outline jumps.

| Mark | Meaning |
|---|---|
| A solid in an agent's colour | That agent, over the file it is on. Each role has its own shape too |
| A cell, in a plot | A file, in its folder. A changed file stands up. One plain block is code whose files nobody lists |
| A bundle, then a block | What a run made: the files leave the code one after another and come together at the end of the lane. agentd tests them there, and one block, the commit, goes out |
| The area at the end of the lanes | The secrets proxy. It lights only while something passes. A secret joins a request there: the request is a string that goes through a slot, some of its letters slide up or down, and others come in their place. The answer goes back the same way. The letters are of no secret (`cipher.ts`). A change that goes to GitHub only crosses the area: agentd has scanned it before, at the end of its own place |
| A plane over the code | The reviewer reads the change. What it finds gets a frame in its colour as the plane passes |
| A sheet of paper in the reviewer's colour | A review. It is written while the change is read, and goes to the beginning of the lane, to the ones before it. It is bright while something that it sent back is still to do, and dim after that. The one that approves has a tick |
| A bubble on the road, with a card tied to it | The task that starts a run. The bubble's lines and the card's words are typed together. The card has its thread, its type and a person's words, and stands in the same plane as the icons. With no room for it the bubble is alone |
| GitHub's mark, or a globe that turns slowly | Where a task comes from and where the result goes. GitHub's mark is only for GitHub. A service outside is a globe too: it is straight on from the middle of the lane that asks it, and the request stays on that line. The road to GitHub is always beside the lanes |
| The head | The event listener: the part of abox that sees a new trigger and starts the run. What a run delivers leaves by the same head, which has no label there |
| A border | A project, and a lighter one inside it round the lane of each run, which is one branch of one repository. The names stand outside the box, each in its own place |
| A frame with a ring, or with a cross | A run that waits, or a run that is blocked. A line ties it to the station where the run stopped |
| A rack behind the lanes | Memory: a section for the project, and one for each repository. Only where Memory is installed |
| A laptop, and a terminal on a plate of its own | A person's computer, and a session of theirs on the box. The plate is outside the agents' room: a session is no run, it has no lane, and it is in no project's border. The laptop stands outside the box, and one low, straight line goes from it through a port on the box's side and under the terminal to the harness, and on to the code. What goes along it is a conversation of 10.75 seconds: a prompt is typed and sent, the harness goes to the code, the code is taken down cell by cell and built again, and the reply streams back while a faint wave goes over the code. The laptop and the terminal show the same at every moment, and a port lights up as something goes through it. In an example, a session can ask a service (`calls`): the turn is 5 seconds longer, and after the code is built a request goes straight on from it, through the secrets proxy to a globe and back. The proxy's area is there only for that long, or always in the picture of a session alone (the focus's part `session`), which has its piece of the box and no lane. The loop is the same for every session: it is no data, and there the four agents' colours name no agent. A session of a real box stands still, because the box says that it is open and not what goes on in it |
| A cable with a port | The laptop reaches that box. A cube on it: a person works there now. On a real box the cable is only lighter, for an open session. Dashed, with no port: the box does not answer |

| File | What |
|---|---|
| `data.ts`, `tape.ts` | The data format: a world at one moment, and a run over time as a list of agentd's events |
| `stories.ts` | The example runs and boxes, written in that format |
| `adapt.ts` | A box's live answer and a finished run's record, turned into that format |
| `scene.ts`, `parts/` | What to draw. Each part draws itself far, at a middle distance and near |
| `draw.ts` | What a part draws with: solids, outlines, lines, captions, and places for the pointer |
| `status.ts` | Every word of the status and of the captions (`voice.md`, "The roles and the drawings") |
| `camera.ts` | The parallel projection, the angles, and the way from one view to another |
| `captions.ts`, `plates.ts` | Where each label stands, and the size and plane of a caption and an icon |
| `tooltip.ts`, `pointer.ts` | What a thing says while the pointer is on it, and where that stands; and what the pointer is on |
| `cipher.ts` | The string in the secrets proxy: which letters are in its slot at a moment, and where. It holds no state |
| `icons.ts`, `icons/` | The marks, for the painter and as SVG files. After a change: `node brand/atlas/gallery/icons.mjs` |
| `order.ts`, `colour.ts`, `paint.ts` | What is painted first, the tokens' colours, and the painter: a canvas, or an SVG |
| `figure.ts` | One moment of a figure at a size (`pictureOf`): the player and every still use the same eye, so a still is the player's first frame |
| `figures.ts` | The figures of every surface, with their sizes: the website, the docs, the README and the gallery read this one table |
| `player.ts`, `atlas.css` | Plays a figure in a page: `mount(host, options)`. The only file with a clock |
| `pause.ts` | The button that holds a figure, for a page with no controls of its own |
| `math.ts` | The small functions that every file uses |
| `standing.test.json` | Where a live run stands: the cases for this rule and for the terminal's (`cli/internal/lane`) |

- **`null` means that nobody says it.** It is not zero and not "none": the drawing leaves the thing out.
- **A drawing says "Example data" unless a box gave all of it.** Only `adapt.ts` marks a run and a box as real. No option turns the words off.
- **A state is a shape first**, so it reads in greys. The states' colours are on by default; `states: false` turns them off.
- **The status is at the bottom left**, with one width and a highest height, and scrolls past that. `status: false` hides it and gives its corner to the drawing.
- **An icon stands in the scene, on a plate with a border** (`skewOf` in `plates.ts`): what moves, comes or goes. GitHub's mark and the bot never move, so they have none, and no opaque square either: a line goes up to the icon, and what moves passes behind it. GitHub's mark faces the reader, because nobody may skew it.
- **An icon's caption is over it**, on a short line from the middle of the top of its square.
- **A tooltip takes its place once** (`tooltip.ts`), as the pointer comes, and has it until the pointer leaves. It is straight up over its thing, and its line touches no icon and no word. It goes with a lane that slides, and with nothing else. It grows and never shrinks, and no label makes room for it. Only where the picture has no room over its thing does it go down or to a side. What changes while one looks gives it a point over all of it (`Spot.over`, `Spot.root`).
- **An agent hangs still over the middle of its code**, and only comes and goes. Its line goes from file to file, and what the line touches lights up as it lands (`LANDS` in `motion.ts`). The reviewer is at the corner of its scan.
- **An icon's size is in pixels**, from 15 to 34 in every figure, whatever the zoom. What only passes by is smaller than what stays.
- **A new or changed part goes into the gallery** too (`gallery/sheet.ts`), in the same commit.
- **Few labels** are there at all times. A still has no pointer, so its figure names the labels that it needs.
- The same moment gives the same bytes. A still is 60 kB at most, and 12 kB gzipped. The player is 112 kB at most in each surface, which that surface's test holds: in the web UI with the adapter, the page's glue and the replay of a run, and in the docs and on the website with the example stories.
- When a role, a phase or a step of a run changes in abox, `atlas-format.test.mjs` fails until the format has it.

## The work it draws

A piece of work, a run or a question, has a **lane**. A lane has four **stations**, one for each role, in the order a run meets them: the
triager, the lead, the builder, the reviewer. After them is the place of **agentd's step**: it runs the tests, looks for secrets and opens
the draft pull request. The code stands at the station of the agent that works on it, so where the code is says how far the run is. A lane
is there as long as its run. It opens before the code comes, and closes when the code is gone. A lane is one run on one branch, so no two lanes share one, and an example shows a repository once: a box runs a
repository's tasks one at a time unless its limit is raised. A person's session has no lane. A question is no run: the explorer answers it, and it takes no slot.

| Kind of work | Its way |
|---|---|
| A feature | All four stations. The reviewer sends findings back once. Then agentd's step, and a draft pull request leaves |
| A fix | The same way, with a short stop at the lead and one review |
| A plan | It stops at the lead. agentd looks for secrets in the plan and runs no tests. A draft pull request with the plan leaves, and the plan waits for a person |
| A question | It goes straight to the explorer, at the first station. The answer leaves as a comment, with no step by agentd |
| A correction | It starts at the lead. One more commit leaves for the same draft pull request |

A figure is a still first: the build writes the SVG, and the player takes over where there is a script.
The terminal draws a lane as a row of text (`cli/internal/lane`): `■ ── ■ ── ▣ ── □ ┃ ○`.
