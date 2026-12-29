// The button that holds a figure, for a page with no controls of its own. Its CSS hides it where the system asks for less
// motion: nothing moves there. It stays in the page, so it is there when that choice changes.
import type { Player } from "./player.ts";

export function pauseButton(host: HTMLElement, player: Player, speed = 1): HTMLButtonElement {
  const button = document.createElement("button");
  let paused = false;
  const say = (): void => {
    button.ariaLabel = paused ? "Play" : "Pause";
    button.classList.toggle("atlas-paused", paused);
  };
  button.type = "button";
  button.className = "atlas-pause";
  button.addEventListener("click", () => {
    paused = !paused;
    player.set({ speed: paused ? 0 : speed });
    say();
  });
  say();
  host.append(button);
  return button;
}
