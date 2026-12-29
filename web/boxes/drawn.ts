import { glideWorld } from "@brand/atlas/adapt.ts";
import type { World } from "@brand/atlas/data.ts";
import { mount, type Player } from "@brand/atlas/player.ts";

/** Seconds from an answer until all that is new in it is there (`glideWorld`). */
export const SETTLES = 3.4;

export interface Drawn {
  /** What is new comes in slowly, and with less motion asked for (`calm`) at once. */
  show(next: World): void;
  /** Nobody reads the boxes any more: the picture stands still, as they were. */
  hold(): void;
}

/** Draws the boxes in a page. */
export function drawn(host: HTMLElement, onOpen: (what: string) => void, calm: () => boolean): Drawn {
  let [was, world, came]: [World | null, World, number] = [null, { client: "", boxes: [] }, -SETTLES];
  let player: Player | null = null;
  let clock = 0;
  /** Work moves, and so does what is new. All else is still, and costs nothing. */
  const moves = (): boolean => clock - came < SETTLES || world.boxes.some((box) => box.state === "on" && box.runs.some((run) => run.state === "working"));
  let plays = false;
  return {
    show(next) {
      if (player) was = calm() ? null : glideWorld(was, world, clock - came);
      // With less motion the clock stands still, so nothing may wait for it.
      [world, came] = [next, player && !calm() ? clock : clock - SETTLES];
      plays = moves();
      if (player) return player.set({ speed: plays ? 1 : 0 });
      player = mount(host, {
        world: (at) => glideWorld(was, world, (clock = at) - came), still: 0, focus: { box: null, run: null }, speed: plays ? 1 : 0, onOpen,
        onClock: () => {
          // `set` draws, and each drawing comes here: once is enough.
          if (!plays || moves()) return;
          plays = false;
          queueMicrotask(() => player?.set({ speed: 0 }));
        },
      });
    },
    hold() {
      [came, plays] = [Math.min(came, clock - SETTLES), false];
      player?.set({ speed: 0 });
    },
  };
}
