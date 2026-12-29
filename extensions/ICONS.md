# The first-party extensions' icons

Every extension names an icon: a PNG of exactly 256 × 256 pixels (square), at most 64 KiB (the rule and
its advice: [the icon](https://abox.my/docs/guide/model/#the-icon)). This file records where each of the six first-party icons came from and the terms it ships
under. It is the authors' record, not part of the release tree (`.gitattributes`).

Each official mark is used unaltered: drawn by headless Chrome from the owner's own file, centred on a white rounded
tile (so a black mark shows in the dark theme), on a transparent 256 × 256 canvas. abox's own icons are drawn from the
SVG sources in `brand/icons/`: the same white tile and a plain glyph in the dark theme's ground.

| Extension | Icon | Source (fetched 2026-12-14) | Terms |
|---|---|---|---|
| `github` | GitHub's mark (the Invertocat) | `mark-github-24.svg` of [primer/octicons](https://github.com/primer/octicons) | [brand.github.com](https://brand.github.com): the logo may show that a project integrates with GitHub, unaltered, no larger than the project's own mark |
| `opencode` | OpenCode's logo, light, square | `opencode-logo-light-square.svg` from [opencode.ai/brand](https://opencode.ai/brand) | A trademark of Anomaly: no endorsement implied, never recoloured, the two-tone logo not put on a coloured background |
| `mise` | mise's logo | `logo.svg` from [mise.jdx.dev](https://mise.jdx.dev) | MIT ([jdx/mise](https://github.com/jdx/mise)); no brand rules published |
| `hindsight` | Hindsight's icon | `icon.png` (512 × 512) from hindsight.ai | MIT ([vectorize-io/hindsight](https://github.com/vectorize-io/hindsight)); no brand rules published |
| `docker` | abox's own: a container (`brand/icons/container.svg`) | none: Docker's mark is not used | Docker's [trademark guidelines](https://www.docker.com/legal/trademark-guidelines/) require Docker's prior written approval for any use of its logo |
| `claude-code` | abox's own: a terminal prompt (`brand/icons/terminal.svg`) | none: Anthropic's mark is not used | Anthropic's [trademark guidelines](https://www.anthropic.com/legal/trademark-guidelines) require Anthropic's prior written approval for any use of its logo |

Docker's and Claude's official marks can replace abox's own once their owners approve in writing: one file each,
`extensions/docker/icon.png` and `extensions/claude-code/icon.png`, made as the official marks above, and a new row
here.

## Making one

- An official mark: an HTML page holding the mark's file in an `<img>` (`object-fit: contain`, about 160 to 190 px)
  inside a 240 × 240 white tile with a 56 px radius and a 2 px `#dcdfe5` inner edge, at 8 px from each side; then
  `"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --headless=new --force-device-scale-factor=1
  --allow-file-access-from-files --window-size=256,256 --default-background-color=00000000 --screenshot=icon.png
  PAGE.html`.
- abox's own: the same command on a page holding the SVG at 256 × 256.
- Check the result with `abox ext validate extensions/ID`: it names the rule when the icon breaks it.
