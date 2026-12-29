// The player on the page's figures that play (brand/atlas/player.ts), over their stills. Player.astro loads it, and only
// on a page that has such a figure. A figure takes the size of its still, so the player follows the window by itself.
import { pauseButton } from "../../../brand/atlas/pause.ts";
import { mount } from "../../../brand/atlas/player.ts";
import { FIGURES } from "../figures.ts";

for (const host of document.querySelectorAll<HTMLElement>("[data-plays]")) {
  const figure = FIGURES[host.dataset["plays"] ?? ""];
  if (figure) pauseButton(host, mount(host, figure));
}
