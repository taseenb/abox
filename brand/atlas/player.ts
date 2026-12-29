// Plays the atlas in a page: a canvas, its captions as text over it, what the pointer is on, and the way from one view to
// the next. At most 30 frames a second, and none while the figure is off screen, the tab is hidden, or it is held and
// nothing moves. With less motion asked for, a change of view is a cut.
import { type Eye, eyeBetween, eyeOn, type P, type Projection, projectionOf } from "./camera.ts";
import { platesOf } from "./captions.ts";
import { lineColour, type Palette, paletteOf } from "./colour.ts";
import type { Drawing, Link, Spot } from "./draw.ts";
import { angleOf, EVERY, type Figure, NARROW, nearOf } from "./figure.ts";
import { ease } from "./math.ts";
import { canvasPen, paint } from "./paint.ts";
import { hitOf } from "./pointer.ts";
import { ROW_MARKS } from "./icons.ts";
import { type Focus, holdsOf, roomOf, sceneOf } from "./scene.ts";
import { barOf, beforeBranch, matrixOf, type Plate, sizeAt, toneOfRow, TYPE } from "./plates.ts";
import { panelOf } from "./status.ts";
import { Tooltip } from "./tooltip.ts";

/** Sixty frames a second, and thirty where a frame takes long to draw. */
const [FRAME, SLOW, LONG] = [1000 / 60, 1000 / 30, 5];
/** Seconds from one view to the next. */
const TRAVEL = 1.1;

export interface Options extends Figure {
  /** A press on something: `box:NAME`, `run:ID`. */
  onOpen?(what: string): void;
  /** Each frame, for a bar beside the figure. */
  onClock?(clock: number): void;
}
export interface Player {
  set(next: Partial<Options>): void;
  go(focus: Focus): void;
  seek(clock: number): void;
  clock(): number;
  destroy(): void;
}
const calm = matchMedia("(prefers-reduced-motion: reduce)");
const system = matchMedia("(prefers-color-scheme: dark)");

export function mount(host: HTMLElement, first: Options): Player {
  let options = first;
  const canvas = document.createElement("canvas");
  canvas.className = "atlas-canvas";
  canvas.setAttribute("aria-hidden", "true");
  const words = document.createElement("div");
  words.className = "atlas-words";
  host.append(canvas, words);
  const g = canvas.getContext("2d");
  let palette: Palette = colours();
  let [width, height, ratio] = [0, 0, 1];
  let clock = first.still;
  let beat = options.beat ?? 0;
  let takes = 0;
  let [last, booked, seen] = [0, 0, false];

  // The way between two views: what is drawn (`shown`) is the nearer of the two until the eye is there.
  let focus: Focus = first.focus ?? EVERY;
  let shown = focus;
  let [near, from, travel] = [nearOf(focus), nearOf(focus), 1];
  let [eye, left]: [Eye | null, Eye | null] = [null, null];
  let picture: { scene: Drawing; projection: Projection } | null = null;
  const took = new Map<string, number>();
  /** What the pointer is on, or was last tapped; and where the pointer is on the canvas. */
  const tip = new Tooltip();
  let pointer: P | null = null;
  /** A finger asked last: a mouse that is somewhere on the page does not take it back. */
  let finger = false;

  function colours(): Palette {
    const styles = getComputedStyle(host);
    return paletteOf((name) => styles.getPropertyValue(name));
  }

  function draw(): void {
    if (!g || width < 40 || height < 40) return;
    const world = options.world(clock);
    const goal = nearOf(focus);
    const k = ease(0, 1, travel);
    near = from + (goal - from) * k;
    if (travel >= 1) shown = focus;
    const angle = angleOf(options.angle, focus, width, height);
    const status = (options.labels ?? "few") !== "none" && options.status !== false;
    const to = eyeOn(holdsOf(world, focus), angle, width, height, status ? roomOf(focus) : undefined);
    eye = travel < 1 && left ? eyeBetween(left, to, k) : to;
    const scene = sceneOf(world, shown, near, { states: options.states ?? true, status, labels: options.labels ?? "few", brief: width < NARROW, beat, asked: tip.id, zoom: eye.zoom });
    const projection = projectionOf(eye, width, height);
    g.setTransform(ratio, 0, 0, ratio, 0, 0);
    g.clearRect(0, 0, width, height);
    paint(scene, projection, canvasPen(g, palette));
    const found = tip.in(scene);
    if (status) {
      // Among many boxes, the status is of the one the pointer is on.
      const on = focus.box ? undefined : world.boxes.find(({ name, runs }) => found?.opens === `box:${name}` || runs.some((run) => found?.opens === `run:${run.id}`));
      scene.panel = panelOf(world, on ? { box: on.name, run: null } : focus);
    }
    const plates = platesOf(scene, projection, took, found, tip.held).filter((plate) => travel >= 1 || plate.id === "status" || (plate.bare && !plate.of));
    // A service's name has its row for as long as it is there, and no longer.
    for (const id of took.keys()) if (id.startsWith("service-")) took.delete(id);
    for (const { id, took: place } of plates) if (id !== tip.id) took.set(id, place);
    tip.keep(plates);
    lead(g, plates);
    caption(plates);
    reach(travel < 1 ? [] : scene.links, projection);
    picture = { scene, projection };
    host.classList.add("atlas-on");
    host.dataset["travels"] = String(travel < 1);
    options.onClock?.(clock);
    // Its thing has gone from under a pointer that is still: what is there now has its turn.
    if (tip.id && !found) ask(pointer && hitOf(scene, projection, pointer));
  }

  /** The lines from the captions to what they name. */
  function lead(g: CanvasRenderingContext2D, plates: Plate[]): void {
    g.setLineDash([]);
    g.lineWidth = 1;
    for (const { leader, tone, lit, large, alpha = 1 } of plates) {
      if (!leader) continue;
      g.globalAlpha = alpha;
      const quiet = tone === "ink" && !lit;
      g.strokeStyle = g.fillStyle = quiet ? (palette.dark ? "rgba(255,255,255,.4)" : "rgba(0,0,0,.4)") : lineColour(palette, lit ? "ink" : tone, 1, 1);
      const [[x, y]] = leader as [P];
      if (!large) g.fillRect(x - 1.5, y - 1.5, 3, 3);
      g.beginPath();
      for (const at of leader) g.lineTo(...at);
      g.stroke();
    }
    g.globalAlpha = 1;
  }

  const kept = new Map<string, HTMLElement>();
  const icon = (name: keyof typeof ROW_MARKS): string => `<svg viewBox="0 0 10 10" aria-hidden="true">${ROW_MARKS[name]}</svg>`;
  /** A link to a page outside, in a tab of its own. */
  const linkTo = (to: string, words = ""): HTMLAnchorElement => Object.assign(document.createElement("a"), { href: to, target: "_blank", rel: "noreferrer noopener", textContent: words });
  const icons = new Map<string, HTMLAnchorElement>();
  /** The icons that are links: each has a real one over it, and the pointer on that is on the icon. */
  function reach(links: readonly Link[], p: Projection): void {
    for (const one of icons.values()) one.hidden = true;
    for (const { id, at, size, to } of links) {
      const key = `${id} ${to}`;
      let one = icons.get(key);
      if (!one) {
        icons.set(key, (one = linkTo(to)));
        one.className = "atlas-link";
        one.ariaLabel = to;
        one.addEventListener("pointerenter", (event) => { if (event.pointerType !== "touch") ask(picture?.scene.spots.find((spot) => spot.id === id) ?? null); });
        one.addEventListener("pointerleave", leave);
        words.prepend(one);
      }
      const [[x, y], side] = [p.at(...at), sizeAt(size, p.zoom)];
      one.hidden = false;
      one.style.cssText = `transform:translate(${x - side / 2}px,${y - side / 2}px);width:${side}px;height:${side}px`;
    }
  }
  /** A caption's words, made again only when they change. */
  function fill(one: HTMLElement, { title, rows, card, links }: Plate): void {
    const says = JSON.stringify([title, rows, card, links, options.states, palette.dark]);
    if (one.dataset["says"] === says) return;
    one.dataset["says"] = says;
    const name = document.createElement("b");
    name.append(...title.split(" + ").flatMap((part, n) => [n ? " + " : "", links?.[part] ? linkTo(links[part], part) : part]));
    if (card?.type) name.append(Object.assign(document.createElement("i"), { textContent: card.type }));
    one.replaceChildren(name, ...rows.map((row, n) => {
      const line = document.createElement("span");
      if (row.mark) {
        line.className = "atlas-row";
        if (row.more) line.style.paddingLeft = `${TYPE.mark}px`;
        else line.innerHTML = icon(row.mark);
      }
      const tone = toneOfRow(row, options.states ?? true);
      if (tone !== "ink") line.style.color = lineColour(palette, tone, 1, 1);
      line.append(row.branch ? beforeBranch(row) : row.text);
      if (row.branch) {
        line.insertAdjacentHTML("beforeend", icon("branch"));
        line.append(row.branch);
      }
      if (card?.caret?.[0] === n) line.append(document.createElement("i"));
      return line;
    }));
  }
  /** The status's lines scroll in it where they are more than it has room for, with a bar of its own: the browser's is hidden. */
  const [body, bar] = [document.createElement("div"), document.createElement("div")];
  [body.className, bar.className] = ["atlas-body", "atlas-bar"];
  let [high, whole] = [0, 0];
  const follow = (): void => {
    bar.hidden = whole <= high;
    if (bar.hidden) return;
    const { long, at } = barOf(high, whole, body.scrollTop);
    bar.style.cssText = `height:${long}px;transform:translateY(${at}px)`;
  };
  body.addEventListener("scroll", follow, { passive: true });
  bar.addEventListener("pointerdown", (event) => {
    event.preventDefault();
    bar.setPointerCapture(event.pointerId);
    const [y, top] = [event.clientY, body.scrollTop];
    const { long } = barOf(high, whole, 0);
    bar.onpointermove = (to) => { body.scrollTop = top + ((to.clientY - y) * (whole - high)) / (high - 8 - long); };
    bar.onlostpointercapture = () => { bar.onpointermove = null; };
  });
  /** The element of a caption, made once: a press opens what it names, and the pointer on a name is on what it names. */
  function elementOf({ id, opens, of }: Plate): HTMLElement {
    const had = kept.get(id);
    if (had) return had;
    const one: HTMLElement = document.createElement(opens && options.onOpen ? "button" : "div");
    if (opens) one.addEventListener("click", () => options.onOpen?.(opens));
    if (of) {
      // The caption is tied to where the name's segment ends.
      const spot = (): Spot | null => picture?.scene.spots.find((one) => one.id === of) ?? null;
      const on = (): void => ask(spot(), picture?.scene.names.find((name) => name.id === of)?.by.at(-1));
      one.addEventListener("pointerenter", (event) => { if (event.pointerType !== "touch") on(); });
      // A press on a name does what a press on the thing does.
      one.addEventListener("click", (event) => {
        const touch = (event as PointerEvent).pointerType === "touch";
        const [first, what] = [touch && tip.id !== of, spot()?.opens];
        finger = touch;
        on();
        if (what && !first) options.onOpen?.(what);
      });
      one.addEventListener("pointerleave", leave);
    }
    if (id === "status") one.append(body, bar);
    words.append(one);
    kept.set(id, one);
    return one;
  }
  function caption(plates: Plate[]): void {
    for (const [id, one] of kept) if (!plates.some((plate) => plate.id === id)) one.hidden = true;
    for (const plate of plates) {
      const { id, w, h, tone, alpha = 1, bare, small, large, lit, of, card } = plate;
      const one = elementOf(plate);
      one.hidden = false;
      const is = { status: id === "status", scrolls: plate.whole, bare, ink: large || lit, large, small, of, card, opens: options.onOpen && of && picture?.scene.spots.some((spot) => spot.id === of && spot.opens) };
      one.className = ["plate", ...Object.entries(is).flatMap(([name, so]) => (so ? [name] : []))].map((name) => `atlas-${name}`).join(" ");
      one.dataset["asked"] = String(id === tip.id);
      one.style.cssText = `transform:${matrixOf(plate)};width:${w}px;height:${h}px${alpha < 1 ? `;opacity:${alpha.toFixed(2)}` : ""}${tone === "ink" ? "" : `;border-color:${lineColour(palette, tone, 1, 1)}`}`;
      fill(id === "status" ? body : one, plate);
      if (id === "status" && (high !== h || whole !== (plate.whole ?? 0))) {
        [high, whole] = [h, plate.whole ?? 0];
        follow();
      }
    }
  }

  function under(event: MouseEvent): Spot | null {
    if (!picture) return null;
    const rect = canvas.getBoundingClientRect();
    pointer = [event.clientX - rect.left, event.clientY - rect.top];
    return hitOf(picture.scene, picture.projection, pointer, (event as PointerEvent).pointerType === "touch" ? 16 : 9);
  }
  function ask(on: Spot | null, tie = on?.tie): void {
    if (tip.ask(on, tie)) draw();
  }
  const move = (event: PointerEvent): void => {
    if (event.pointerType === "touch") return;
    finger = false;
    const on = under(event);
    canvas.style.cursor = on?.opens && options.onOpen ? "pointer" : "";
    ask(on);
  };
  const leave = (event: PointerEvent): void => {
    pointer = null;
    if (event.pointerType !== "touch" && !finger) ask(null);
  };
  /** A finger has nothing to hover with: its first tap says what a thing is, and the next one opens it. */
  const press = (event: MouseEvent): void => {
    const touch = (event as PointerEvent).pointerType === "touch";
    // A mouse opens what its caption says: a click's place is rounded, and may be just past the edge of it.
    const on = (touch ? null : picture?.scene.spots.find((one) => one.id === tip.id)) ?? under(event);
    const first = touch && on?.id !== tip.id;
    finger = touch;
    ask(on);
    if (on?.opens && !first) options.onOpen?.(on.opens);
  };

  const plays = (): boolean => (options.speed ?? 1) !== 0 && !calm.matches;
  const moves = (): boolean => seen && !document.hidden && (plays() || travel < 1);
  function frame(now: number): void {
    booked = 0;
    if (!moves()) return;
    const gone = now - last;
    if (gone >= (takes > LONG ? SLOW : FRAME) - 2) {
      const step = gone > 500 ? SLOW / 1000 : gone / 1000;
      last = now;
      if (plays()) {
        beat += step;
        clock += step * (options.speed ?? 1);
      }
      if (travel < 1) travel = Math.min(travel + step / TRAVEL, 1);
      const began = performance.now();
      draw();
      takes += (performance.now() - began - takes) * 0.1;
    }
    booked = requestAnimationFrame(frame);
  }
  const wake = (): void => {
    if (!booked && moves()) booked = requestAnimationFrame(frame);
  };
  function fit(): void {
    const rect = host.getBoundingClientRect();
    [width, height, ratio] = [Math.round(rect.width), Math.round(rect.height), Math.min(devicePixelRatio || 1, 2)];
    canvas.width = width * ratio;
    canvas.height = height * ratio;
    took.clear();
    tip.held = undefined;
    draw();
  }
  const sized = new ResizeObserver(fit);
  const inView = new IntersectionObserver((entries) => {
    seen = entries[entries.length - 1]?.isIntersecting ?? false;
    wake();
  });
  const recolour = (): void => {
    palette = colours();
    draw();
  };
  const themed = new MutationObserver(recolour);

  sized.observe(host);
  inView.observe(host);
  themed.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-theme"] });
  const listens = new AbortController();
  const { signal } = listens;
  calm.addEventListener("change", wake, { signal });
  system.addEventListener("change", recolour, { signal });
  document.addEventListener("visibilitychange", wake, { signal });
  canvas.addEventListener("click", press);
  canvas.addEventListener("pointermove", move);
  canvas.addEventListener("pointerleave", leave);

  return {
    set(next) {
      const turned = "angle" in next && next.angle !== options.angle;
      options = { ...options, ...next };
      if (turned) {
        took.clear();
        tip.held = undefined;
      }
      draw();
      wake();
    },
    go(to) {
      if (to.box === focus.box && to.run === focus.run && to.part === focus.part) return;
      left = eye;
      from = near;
      // On the way out the thing that is left is still drawn near; from one run to another, the box is on the way.
      shown = nearOf(to) >= nearOf(focus) ? to : focus;
      focus = to;
      travel = calm.matches ? 1 : 0;
      tip.ask(null);
      took.clear();
      draw();
      wake();
    },
    seek(to) {
      clock = to;
      draw();
    },
    clock: () => clock,
    destroy() {
      cancelAnimationFrame(booked);
      sized.disconnect();
      inView.disconnect();
      themed.disconnect();
      listens.abort();
      canvas.remove();
      words.remove();
      host.classList.remove("atlas-on");
    },
  };
}
