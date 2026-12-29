// Paints a scene, back to front (order.ts), with a pen: on a canvas, or as SVG text. Every colour is one of a set of steps (a
// tone, how much of it, how lit), so a still names each once and one still serves both themes. A still has few of them, to be
// small; on a canvas the steps are too small to be seen, so light comes and goes smoothly. Pure but for the canvas it is handed.
import { platesOf, signsOf, slotAt } from "./captions.ts";
import { barOf, beforeBranch, marksOf, matrixOf, padOf, type Plate, type Skew, skewOf, toneOfRow, TYPE } from "./plates.ts";
import { type Letter, lettersOf, LINE, WIDE } from "./cipher.ts";
import { baseColour, faceColour, hairColour, lineColour, type Palette, washColour } from "./colour.ts";
import { item } from "./math.ts";
import { bound, type Drawing, type Mark, type Solid, type Tone, type Wire } from "./draw.ts";
import { globeLines } from "./globe.ts";
import { type Icon, ICONS, ROW_MARKS } from "./icons.ts";
import { ordered } from "./order.ts";
import { EXAMPLE } from "./status.ts";
import { type P, type Projection, standingAt } from "./camera.ts";

/** How much light falls on the top of a solid, its side to +x and its side to +z; then the steps between, for the sides of one that is turned. */
const LIGHT: readonly number[] = [1, 0.56, 0.3, 0.51, 0.46, 0.41, 0.35, 0.25, 0.2];
/** The side that has the light of one that looks this far to +x, -1 … 1. */
const sideOf = (x: number): number => {
  const light = 0.3 + x * Math.abs(x) * (x > 0 ? 0.26 : 0.1);
  return LIGHT.reduce((best, one, n) => (n > 0 && Math.abs(one - light) < Math.abs(item(LIGHT, best) - light) - 1e-9 ? n : best), 1);
};
const LETTERS: Record<Tone, string> = { ink: "i", triage: "t", lead: "l", builder: "b", reviewer: "r", ok: "o", warn: "w", error: "e" };
const TONES = Object.fromEntries(Object.entries(LETTERS).map(([tone, letter]) => [letter, tone])) as Record<string, Tone>;

/**
 * A style's name: what it is (`F` a face, `L` a line, `D` a dashed line, `B` a bold line, `W` a wash, `G` a glow,
 * `I` a filled icon, `S` one of lines, `N` the page itself), the tone, how much of it in eighths, the light or the opacity in
 * hundredths (two digits of base 36), and for a face which side it is. `fine`: each step, and not one in two and one in five.
 */
function styleOf(fine: boolean, kind: string, tone: Tone, share: number, much: number, side = ""): string {
  const mix = tone === "ink" ? 0 : fine ? Math.round(share * 8) : 2 * Math.round(share * 4);
  // What is faint keeps its own light also in a still.
  const lit = bound(fine || much < 0.1 ? Math.round(much * 100) : 5 * Math.round(much * 20), 1, 100);
  return `${kind}${LETTERS[tone]}${mix}${lit.toString(36).padStart(2, "0")}${side}`;
}

export interface Style {
  fill: string | null;
  stroke: string | null;
  width: number;
  dash: boolean;
}

const known = new WeakMap<Palette, Map<string, Style>>();
/** The colours a style's name stands for in a palette. */
export function styleIn(palette: Palette, name: string): Style {
  let styles = known.get(palette);
  if (!styles) known.set(palette, (styles = new Map()));
  const had = styles.get(name);
  if (had) return had;
  const tone = item(Object.values([TONES[name.charAt(1)] ?? "ink"]), 0);
  const share = Number(name.charAt(2)) / 8;
  const much = parseInt(name.slice(3, 5), 36) / 100;
  const kind = name.charAt(0);
  const style: Style =
    kind === "F" ? { fill: faceColour(palette, tone, share, much, item(LIGHT, Number(name.charAt(5)))), stroke: hairColour(palette, tone, share, much), width: 0.7, dash: false }
    : kind === "N" ? { fill: baseColour(palette), stroke: null, width: 0, dash: false }
    : kind === "I" ? { fill: lineColour(palette, tone, share, much), stroke: null, width: 0, dash: false }
    : kind === "W" || kind === "G" ? { fill: washColour(palette, tone, share, much), stroke: null, width: 0, dash: false }
    : { fill: null, stroke: lineColour(palette, tone, share, much), width: kind === "B" ? 1.5 : 1, dash: kind === "D" };
  styles.set(name, style);
  return style;
}

export interface Pen {
  /** Its colours have every step. */
  fine: boolean;
  shape(points: P[], closed: boolean, style: string): void;
  glow(at: P, radius: number, style: string): void;
  /** An icon in a square of the picture, or skewed with its plate. */
  icon(icon: Icon, at: P, sides: Skew, style: string): void;
  /** Letters in a slot of the picture, `half` its sides in its own plane: what is over its edge is cut off. */
  letters(letters: readonly (Letter & { style: string })[], at: P, sides: Skew, half: P): void;
}
const SPOKES = 8;
/** How much of its plate an icon takes: more where it has no border. */
const INSIDE = { plate: 0.66, bare: 0.86 };
/** In shares of a mark's sides, from its middle: the bot's head, a bubble, and how long each line of its text is. */
const HEAD: readonly P[] = [[-0.31, -0.24], [0.31, -0.24], [0.31, 0.31], [-0.31, 0.31]];
const BUBBLE: readonly P[] = [[-0.5, -0.45], [0.5, -0.45], [0.5, 0.31], [-0.14, 0.31], [-0.34, 0.5], [-0.34, 0.31], [-0.5, 0.31]];
const TEXT = [0.64, 0.64, 0.38] as const;
/** A sheet with a corner folded down, the lines on it, and the tick that is there in their place. */
const PAPER: readonly P[] = [[-0.38, -0.5], [0.14, -0.5], [0.38, -0.26], [0.38, 0.5], [-0.38, 0.5]];
const FOLD: readonly P[] = [[0.14, -0.5], [0.14, -0.26], [0.38, -0.26]];
const WRITTEN = [0.28, 0.5, 0.36, 0.46] as const;
const TICK: readonly P[] = [[-0.2, 0.06], [-0.05, 0.22], [0.21, -0.1]];
const onPaper = (name: Mark["name"]): name is "paper" | "approval" => name === "paper" || name === "approval";
const inBubble = (name: Mark["name"]): name is "message" | "comment" => name === "message" || name === "comment";

/** Draws the scene without its captions. */
export function paint(scene: Drawing, p: Projection, pen: Pen): void {
  const style = (kind: string, tone: Tone, share: number, much: number, side?: string): string => styleOf(pen.fine, kind, tone, share, much, side);
  const line = (points: number[], kind: string, tone: Tone, share: number, alpha: number): void => {
    const path: P[] = [];
    for (let n = 0; n + 2 < points.length; n += 3) path.push(p.at(item(points, n), item(points, n + 1), item(points, n + 2)));
    pen.shape(path, false, style(kind, tone, share, alpha));
  };
  const flat = (x: number, y: number, z: number, a: number, c: number): P[] => [p.at(x - a, y, z - c), p.at(x + a, y, z - c), p.at(x + a, y, z + c), p.at(x - a, y, z + c)];
  /** The twelve edges of a box: the three that meet at its hidden corner are fainter. From above, a rectangle. */
  const box = (x: number, y: number, z: number, a: number, h: number, c: number, tone: Tone, share: number, alpha: number, kind = "L"): void => {
    const top = flat(x, y + h, z, a, c);
    pen.shape(top, true, style(kind, tone, share, alpha));
    if (!p.sees.x && !p.sees.z) return;
    const low = flat(x, y - h, z, a, c);
    const [near, hidden] = [style(kind, tone, share, alpha), style(kind, tone, share, alpha * 0.4)];
    pen.shape([item(low, 1), item(low, 2), item(low, 3)], false, near);
    for (const n of [1, 2, 3]) pen.shape([item(top, n), item(low, n)], false, near);
    pen.shape([item(low, 3), item(low, 0), item(low, 1)], false, hidden);
    pen.shape([item(top, 0), item(low, 0)], false, hidden);
  };

  for (const one of scene.lines) if (one.floor) line(one.at, one.dash ? "D" : "L", one.tone, 1, one.alpha);
  const pads = scene.wires.filter((wire) => wire.sy === 0 && wire.sx > 0 && wire.y < 0.1);
  const wires = scene.wires.filter((wire) => !wire.under && !pads.includes(wire));
  for (const wire of pads) {
    const pad = flat(wire.x, wire.y, wire.z, wire.sx / 2, wire.sz / 2);
    if (wire.fill > 0) pen.shape(pad, true, style("W", wire.tone, wire.mix, wire.fill));
    pen.shape(pad, true, style(wire.dash ? "D" : wire.bold ? "B" : "L", wire.tone, wire.mix, wire.alpha));
  }
  /** A plate that stands across the lane: a scan, or what is shut. */
  const plate = (w: Wire): void => {
    const [h, c] = [w.sy / 2, w.sz / 2];
    const shape = [p.at(w.x, w.y - h, w.z - c), p.at(w.x, w.y + h, w.z - c), p.at(w.x, w.y + h, w.z + c), p.at(w.x, w.y - h, w.z + c)];
    if (w.fill > 0) pen.shape(shape, true, style("W", w.tone, w.mix, w.alpha * w.fill));
    pen.shape(shape, true, style(w.dash ? "D" : "L", w.tone, w.mix, w.alpha));
  };
  for (const w of scene.wires) if (w.under) {
    if (w.sx === 0) plate(w);
    else box(w.x, w.y, w.z, w.sx / 2, w.sy / 2, w.sz / 2, w.tone, w.mix, w.alpha, w.dash ? "D" : "L");
  }

  const around = ([x, y]: P, r: number, sides: number): P[] => Array.from({ length: sides }, (_none, n) => [x + r * Math.sin((2 * Math.PI * n) / sides), y - r * Math.cos((2 * Math.PI * n) / sides)]);
  /** A point of a plate, from its middle and in shares of its sides. */
  const on = ([x, y]: P, [[ax, ay], [bx, by]]: Skew, a: number, b: number): P => [x + a * ax + b * bx, y + a * ay + b * by];
  const cornersOf = (at: P, sides: Skew): P[] => ([[-0.5, -0.5], [0.5, -0.5], [0.5, 0.5], [-0.5, 0.5]] as const).map(([a, b]) => on(at, sides, a, b));
  /** The shape of a mark, and what of the scene it hides: the bot's head and the disc of GitHub's mark without their holes, a bubble, or its plate. */
  const shapeOf = (name: Mark["name"], at: P, sides: Skew): P[] => {
    const own = name === "bot" ? HEAD : name === "github" ? around([0, 0], 0.4, 24) : inBubble(name) ? BUBBLE : onPaper(name) ? PAPER : null;
    return own ? own.map(([a, b]) => on(at, sides, a, b)) : cornersOf(at, sides);
  };
  // The page's own colour is under a plate, so no line runs through it; under the solids too, so what goes into an icon is whole.
  const marks = marksOf(scene, p).map((one) => ({ ...one, sides: skewOf(p, one.side, one.mark.name) }));
  const clear = (moves: boolean): void => marks.forEach(({ mark, middle, sides }) => mark.moves === moves && !mark.bare && pen.shape(shapeOf(mark.name, middle, sides), true, style("N", "ink", 0, 1)));
  clear(false);

  /** A solid that is turned: the sides that look at the eye, whose corners go round the other way on the picture than those of the ones behind, then its top. */
  const turned = (s: Solid, by: number, face: (points: P[], side: number) => void): void => {
    const [cos, sin] = [Math.cos(by), Math.sin(by)];
    const corner = (n: number, up: number): P => {
      const [a, c] = [((n + 1) % 4 < 2 ? 1 : -1) * s.sx * 0.5, (n % 4 < 2 ? 1 : -1) * s.sz * 0.5];
      return p.at(s.x + a * cos - c * sin, s.y + up * s.sy * 0.5, s.z + a * sin + c * cos);
    };
    for (let n = 0; n < 4; n++) {
      const side = [corner(n, 1), corner(n + 1, 1), corner(n + 1, -1), corner(n, -1)] as const;
      if ((side[1][0] - side[0][0]) * (side[3][1] - side[0][1]) - (side[1][1] - side[0][1]) * (side[3][0] - side[0][0]) < -1e-6) face([...side], sideOf(Math.cos(by + ((n + 1) * Math.PI) / 2)));
    }
    face([0, 1, 2, 3].map((n) => corner(n, 1)), 0);
  };
  for (const s of ordered(scene.solids, p)) {
    const [a, h, c] = [s.sx / 2, s.sy / 2, s.sz / 2];
    const top = flat(s.x, s.y + h, s.z, a, c);
    const face = (points: P[], side: number): void => pen.shape(points, true, style("F", s.tone, s.mix, s.lit, String(side)));
    if (s.turn) {
      turned(s, s.turn, face);
      continue;
    }
    if (p.sees.z && !(s.covered & 4)) face([item(top, 3), item(top, 2), p.at(s.x + a, s.y - h, s.z + c), p.at(s.x - a, s.y - h, s.z + c)], 2);
    if (p.sees.x && !(s.covered & 2)) face([item(top, 2), item(top, 1), p.at(s.x + a, s.y - h, s.z - c), p.at(s.x + a, s.y - h, s.z + c)], 1);
    if (!(s.covered & 1)) face(top, 0);
  }

  for (const glow of scene.glows) pen.glow(p.at(...glow.at), glow.r * p.zoom, style("G", glow.tone, 1, glow.alpha));
  for (const w of wires) {
    const [a, h, c] = [w.sx / 2, w.sy / 2, w.sz / 2];
    if (w.sx === 0) {
      plate(w);
      continue;
    }
    if (w.fill > 0) pen.shape(flat(w.x, w.y + h, w.z, a, c), true, style("W", w.tone, w.mix, w.alpha * w.fill));
    if (w.sy === 0) pen.shape(flat(w.x, w.y, w.z, a, c), true, style("B", w.tone, w.mix, w.alpha));
    else box(w.x, w.y, w.z, a, h, c, w.tone, w.mix, w.alpha, w.dash ? "D" : "L");
  }
  for (const one of scene.lines) if (!one.floor) line(one.at, one.dash ? "D" : one.tone === "ink" ? "L" : "B", one.tone, 1, one.alpha);

  for (const { at, thing } of scene.standing) paint(thing, standingAt(at, p), pen);

  const icon = (name: keyof typeof ICONS, at: P, sides: Skew, share: number, tone: Tone, alpha: number): void => pen.icon(ICONS[name], at, sides.map(([x, y]) => [x * share, y * share]) as [P, P], style(ICONS[name].fill ? "I" : "S", tone, 1, alpha));
  /** A globe, over all that is behind it. */
  const ball = (at: P, r: number, tone: Tone, alpha: number): void => {
    const edge = around(at, r, 28);
    pen.shape(edge, true, style("N", "ink", 0, 1));
    for (const path of globeLines(scene.look.beat)) pen.shape(path.map(([x, y]): P => [at[0] + x * r, at[1] + y * r]), false, style("L", tone, 1, alpha * 0.55));
    pen.shape(edge, true, style("B", tone, 1, alpha * 0.95));
  };
  // What goes through a slot is behind it.
  for (const one of scene.slots) {
    const { middle, half, sides } = slotAt(one, p);
    const frame = cornersOf(middle, sides.map(([x, y], n) => [x * 2 * half[n]!, y * 2 * half[n]!]) as unknown as Skew);
    pen.shape(frame, true, style("N", "ink", 0, 1));
    pen.letters(lettersOf(one).map((letter) => ({ ...letter, style: style("I", "ink", 1, letter.lit * one.alpha) })), middle, sides, half);
    pen.shape(frame, true, style("L", "ink", 1, 0.75 * one.alpha));
  }
  clear(true);
  // What moves goes behind the others: into the bot, and out of it.
  for (const { mark, middle, side, sides } of [...marks].sort((a, b) => Number(b.mark.moves) - Number(a.mark.moves))) {
    const { name, tone, alpha, bare, typed } = mark;
    if (name === "globe") {
      ball(middle, side / 2, tone, alpha);
      continue;
    }
    if (onPaper(name)) {
      // Each hides the ones behind it.
      const sheet = shapeOf(name, middle, sides);
      const put = (points: readonly P[], much: number): void => pen.shape(points.map(([a, b]) => on(middle, sides, a, b)), false, style("L", tone, 1, alpha * much));
      pen.shape(sheet, true, style("N", "ink", 0, 1));
      pen.shape(sheet, true, style("W", tone, 1, alpha * 0.22));
      pen.shape(sheet, true, style("L", tone, 1, alpha));
      put(FOLD, 0.8);
      if (name === "approval") pen.shape(TICK.map(([a, b]) => on(middle, sides, a, b)), false, style("B", tone, 1, alpha));
      else WRITTEN.forEach((long, n) => {
        const much = bound(typed * WRITTEN.length - n, 0, 1);
        if (much > 0) put([[-0.25, n * 0.18 - 0.24], [-0.25 + long * much, n * 0.18 - 0.24]], 1);
      });
      continue;
    }
    // With no border, only the icon itself hides what is behind it: a line goes up to it, and none shows through its holes.
    pen.shape(shapeOf(name, middle, sides), true, bare ? style("N", "ink", 0, 1) : style("L", tone, 1, alpha * 0.8));
    if (!inBubble(name)) {
      icon(name, middle, sides, INSIDE[bare ? "bare" : "plate"], tone, alpha);
      continue;
    }
    // Its lines are typed one after the other, with a block where the next letter goes.
    let more = typed * TEXT.reduce((all, long) => all + long, 0);
    TEXT.forEach((long, n) => {
      const [y, end] = [n * 0.18 - 0.25, Math.min(long, more) - 0.32];
      if (more > 0) pen.shape([on(middle, sides, -0.32, y), on(middle, sides, end, y)], false, style("B", tone, 1, alpha));
      if (typed < 1 && more >= 0 && more < long) pen.shape([[0, -0.07], [0.09, -0.07], [0.09, 0.07], [0, 0.07]].map(([a, b]) => on(middle, sides, end + a!, y + b!)), true, style("I", tone, 1, alpha));
      more -= long;
    });
  }
  for (const { sign, middle, side } of signsOf(scene, p)) {
    const { name, tone, alpha } = sign;
    // It grows as it comes, so its ground never covers anything at once.
    const sides = skewOf(p, side * Math.max(alpha, 0.05));
    if (sign.tied) {
      const thing = p.at(...sign.at);
      pen.shape([thing, on(middle, sides, 0, 0.5)], false, style("B", tone, 1, alpha));
      pen.shape(around(thing, 2.2, 8), true, style("I", tone, 1, alpha));
    }
    const frame = cornersOf(middle, sides);
    pen.shape(frame, true, style("N", "ink", 0, 1));
    pen.shape(frame, true, style("B", tone, 1, alpha * 0.9));
    if (name !== "wait") {
      icon(name, middle, sides, 0.7, tone, alpha);
      continue;
    }
    // The ring everyone knows: one spoke is lit, and the light goes round. Held still, its fade says the same.
    const head = Math.floor(scene.look.beat * SPOKES);
    for (let n = 0; n < SPOKES; n++) {
      const lit = 1 - ((((head - n) % SPOKES) + SPOKES) % SPOKES) / SPOKES;
      const [across, up] = [Math.sin((2 * Math.PI * n) / SPOKES), -Math.cos((2 * Math.PI * n) / SPOKES)];
      const spoke = (long: number, wide: number): P => on(middle, sides, long * across - wide * up, long * up + wide * across);
      pen.shape([spoke(0.15, -0.045), spoke(0.34, -0.045), spoke(0.34, 0.045), spoke(0.15, 0.045)], true, style("I", tone, 1, alpha * (0.3 + 0.7 * lit * lit)));
    }
  }
}

const drawn = new Map<string, Path2D>();
const pathOf = (d: string): Path2D => {
  let path = drawn.get(d);
  if (!path) drawn.set(d, (path = new Path2D(d)));
  return path;
};

/** The typeface, and from the middle of a line to the foot of its smallest letters. */
const FACE = '"Geist Mono",ui-monospace,SFMono-Regular,Menlo,monospace';
const DROP = TYPE.least * 0.36;
/** A pen on a canvas. The context is scaled to CSS pixels already. */
export function canvasPen(g: CanvasRenderingContext2D, palette: Palette): Pen {
  return {
    fine: true,
    shape(points, closed, name) {
      const style = styleIn(palette, name);
      g.beginPath();
      points.forEach(([x, y], n) => (n ? g.lineTo(x, y) : g.moveTo(x, y)));
      if (closed) g.closePath();
      if (style.fill) {
        g.fillStyle = style.fill;
        g.fill();
      }
      if (style.stroke) {
        g.strokeStyle = style.stroke;
        g.lineWidth = style.width;
        g.setLineDash(style.dash ? [4, 5] : []);
        g.stroke();
      }
    },
    glow([x, y], radius, name) {
      if (!palette.dark) return;
      const fill = styleIn(palette, name).fill ?? "";
      const light = g.createRadialGradient(x, y, 0, x, y, radius);
      light.addColorStop(0, fill);
      light.addColorStop(1, fill.replace(/[\d.]+\)$/, "0)"));
      g.fillStyle = light;
      g.fillRect(x - radius, y - radius, 2 * radius, 2 * radius);
    },
    icon({ d }, [x, y], [[ax, ay], [bx, by]], name) {
      const { fill, stroke } = styleIn(palette, name);
      g.save();
      g.transform(ax / 24, ay / 24, bx / 24, by / 24, x - (ax + bx) / 2, y - (ay + by) / 2);
      g.setLineDash([]);
      [g.lineWidth, g.lineCap, g.lineJoin] = [2, "round", "round"];
      if (fill) {
        g.fillStyle = fill;
        g.fill(pathOf(d), "evenodd");
      }
      if (stroke) {
        g.strokeStyle = stroke;
        g.stroke(pathOf(d));
      }
      g.restore();
    },
    letters(letters, [x, y], [[ax, ay], [bx, by]], [wide, high]) {
      g.save();
      g.transform(ax, ay, bx, by, x, y);
      g.beginPath();
      g.rect(-wide, -high, 2 * wide, 2 * high);
      g.clip();
      [g.font, g.textAlign, g.textBaseline] = [`500 ${TYPE.least}px ${FACE}`, "center", "alphabetic"];
      for (const one of letters) {
        g.fillStyle = styleIn(palette, one.style).fill ?? "";
        g.fillText(one.text, one.x * TYPE.least * WIDE, one.y * TYPE.least + DROP);
      }
      g.restore();
    },
  };
}

const near = (v: number): string => String(+v.toFixed(1)).replace(/^(-?)0\./, "$1.");

export interface Still {
  /** The drawing: paths with a class each. */
  drawing: string;
  /** Its captions, which stand over it. */
  captions: string;
  /** The styles it names. */
  styles: string[];
  plates: Plate[];
}

/** The scene as SVG elements. */
export function still(scene: Drawing, p: Projection): Still {
  /** A path of a style, or text that is whole already. */
  const paths: { name: string; d: string; text?: string }[] = [];
  const glows: string[] = [];
  const names = new Set<string>();
  const pen: Pen = {
    fine: false,
    shape(points, closed, name) {
      names.add(name);
      let [px, py] = [0, 0];
      const d = points.map(([x, y], n) => {
        // Each point from the last one, rounded where it lands, so no error adds up.
        const [rx, ry] = [Math.round(x * 10) / 10, Math.round(y * 10) / 10];
        const step = n ? [rx - px, ry - py] : [rx, ry];
        [px, py] = [rx, ry];
        const [sx, sy] = [near(step[0] as number), near(step[1] as number)];
        return `${n === 0 ? "M" : n === 1 ? "l" : sx.startsWith("-") ? "" : " "}${sx}${sy.startsWith("-") ? "" : " "}${sy}`;
      }).join("") + (closed ? "z" : "");
      const last = paths[paths.length - 1];
      // Shapes of one style that follow each other are one path. Not washes: where two lie over each other they add up.
      if (last?.name === name && !name.startsWith("W")) last.d += d;
      else paths.push({ name, d });
    },
    glow([x, y], radius, name) {
      names.add(name);
      const id = `atlas-${name}`;
      if (!glows.some((one) => one.includes(`"${id}"`))) glows.push(`<radialGradient id="${id}"><stop class="${name}"/><stop class="${name} o" offset="1"/></radialGradient>`);
      paths.push({ name: `g" fill="url(#${id})`, d: `M${near(x - radius)} ${near(y)}a${near(radius)} ${near(radius)} 0 1 0 ${near(2 * radius)} 0a${near(radius)} ${near(radius)} 0 1 0 ${near(-2 * radius)} 0` });
    },
    icon({ d }, [x, y], [[ax, ay], [bx, by]], name) {
      names.add(name);
      paths.push({ name: `${name}" transform="matrix(${[ax, ay, bx, by].map((v) => +(v / 24).toFixed(3)).join(" ")} ${near(x - (ax + bx) / 2)} ${near(y - (ay + by) / 2)})`, d });
    },
    letters(letters, [x, y], [[ax, ay], [bx, by]], [wide]) {
      // A file has no slot to cut a letter with: of two that slide it has the one that is nearer, whole.
      const lines = new Map<string, Letter[]>();
      for (const one of letters) if (Math.abs(one.y) <= LINE / 2 && Math.abs(one.x) * TYPE.least * WIDE + 2 < wide) {
        const line = `class="${one.style} z${TYPE.least}" y="${near(bound(one.y, -0.15, 0.15) * TYPE.least + DROP)}"`;
        names.add(one.style);
        lines.set(line, [...(lines.get(line) ?? []), one]);
      }
      const text = [...lines].map(([line, ones]) => `<text ${line} text-anchor="middle" x="${ones.map((one) => near(one.x * TYPE.least * WIDE)).join(" ")}">${ones.map((one) => one.text).join("")}</text>`).join("");
      if (text) paths.push({ name: "", d: "", text: `<g transform="matrix(${[ax, ay, bx, by].map((v) => +v.toFixed(3)).join(" ")} ${near(x)} ${near(y)})">${text}</g>` });
    },
  };
  paint(scene, p, pen);
  const plates = platesOf(scene, p);
  const drawing = `${glows.length ? `<defs>${glows.join("")}</defs>` : ""}${paths.map(({ name, d, text }) => text ?? `<path class="${name}" d="${d}"/>`).join("")}`;
  return { drawing, captions: plates.map((plate) => plateSvg(scene, plate)).join(""), styles: [...names].sort(), plates };
}

const escaped = (text: string): string => text.replaceAll("&", "&amp;").replaceAll("<", "&lt;");

/** Round the type of a task on its card: small capitals. */
const CHIP = 4;
/** A frame or a line in its colour, by its letter. */
const toned = (tone: Tone): string => (tone === "ink" ? "" : LETTERS[tone]);
function plateSvg(scene: Drawing, plate: Plate): string {
  const { x, y, w, h, title, rows, tone, leader, bare, tilt, large, small, lit, card, alpha = 1 } = plate;
  const [size, high] = card || small ? [TYPE.small, TYPE.low] : [TYPE.size, TYPE.line];
  const [padX, padY] = padOf(bare ?? false);
  const text = (words: string, row: number, name: string, dx = 0): string =>
    `<text class="${name}${size === TYPE.size ? "" : ` z${size}`}" x="${x + padX + dx}" y="${y + padY + (row + 0.72) * high}" textLength="${+(words.length * size * TYPE.advance).toFixed(1)}">${escaped(words)}</text>`;
  const lead = leader ? `<path class="n" d="M${leader.map((at) => at.map(near).join(" ")).join("L")}"/>` : "";
  if (tilt) return `${lead}<g transform="${matrixOf(plate, " ")}"${alpha < 1 ? ` opacity="${alpha.toFixed(2)}"` : ""}>${plateSvg(scene, { ...plate, x: 0, y: 0, tilt: undefined, leader: null })}</g>`;
  // A picture does not scroll: it has the lines there is room for, and the bar.
  const lines = rows.slice(0, plate.whole ? Math.floor((h - 2 * padY) / high) - 1 : undefined).map((row, n) => {
    if (row.branch) {
      const from = beforeBranch(row);
      const dx = from.length * TYPE.size * TYPE.advance;
      return `${from ? text(from.trimEnd(), n + 1, "s") : ""}<g class="s" transform="translate(${near(x + padX + dx)} ${y + padY + (n + 1) * TYPE.line + 3})">${ROW_MARKS.branch}</g>${text(row.branch, n + 1, "s", dx + TYPE.mark)}`;
    }
    const name = `h${toned(toneOfRow(row, scene.look.states))}`;
    if (!row.mark) return text(row.text, n + 1, name === "h" ? "s" : name);
    return `${row.more ? "" : `<g class="${name}" transform="translate(${x + TYPE.padX} ${y + TYPE.padY + (n + 1) * TYPE.line + 3})">${ROW_MARKS[row.mark]}</g>`}${text(row.text, n + 1, name, TYPE.mark)}`;
  });
  if (card) {
    const { type, caret } = card;
    const [word, right] = [type === null ? 0 : type.length * TYPE.tiny * TYPE.advance, x + w - padX];
    const chip = type === null ? "" : `<rect class="c" x="${near(right - word - 2 * CHIP)}" y="${y + padY + 1.5}" width="${near(word + 2 * CHIP)}" height="11" rx="2"/><text class="h z${TYPE.tiny}" x="${near(right - word - CHIP)}" y="${y + padY + 9.8}" textLength="${near(word)}">${type.toUpperCase()}</text>`;
    const typed = caret ? `<rect class="h" x="${near(x + padX + caret[1] * size * TYPE.advance + 1)}" y="${y + padY + (caret[0] + 1) * high + 2}" width="5" height="10"/>` : "";
    return `<rect class="k" x="${x + 0.5}" y="${y + 0.5}" width="${w - 1}" height="${h - 1}" rx="3"/>${text(title, 0, "s")}${chip}${rows.map((row, n) => (row.text ? text(row.text, n + 1, "h") : "")).join("")}${typed}`;
  }
  const { long, at } = barOf(h, plate.whole ?? h + 1, 0);
  const bar = plate.whole ? `<rect class="s" x="${x + w - 6}" y="${near(y + at)}" width="3" height="${near(long)}" rx="1.5"/>` : "";
  const back = `${lead}<rect class="q" x="${x}" y="${y}" width="${w}" height="${h}"/>`;
  if (large) return `${back}<text class="h z${TYPE.large}" x="${x + padX}" y="${y + padY + 12.5}" textLength="${+(title.length * TYPE.large * TYPE.advance).toFixed(1)}">${escaped(title)}</text>`;
  if (bare) return `${small ? "" : back}${text(title, 0, lit ? "h" : "s")}${lines.join("")}`;
  return `${lead}<rect class="p${toned(tone)}" x="${x + 0.5}" y="${y + 0.5}" width="${w - 1}" height="${h - 1}" rx="2"/>${text(title, 0, "h")}${lines.join("")}${bar}`;
}

/** The rules of a still's styles in a palette. `scope` goes before each selector. */
export function styleRules(styles: readonly string[], palette: Palette, scope = ""): string {
  const rules = styles.map((name) => {
    const { fill, stroke } = styleIn(palette, name);
    if (name.startsWith("G")) return `${scope}.${name}{stop-color:${palette.dark ? fill : "transparent"}}`;
    return `${scope}.${name}{${fill ? `fill:${fill}` : ""}${fill && stroke ? ";" : ""}${stroke ? `stroke:${stroke}` : ""}}`;
  });
  const c = (tone: "bg" | "ink", alpha: number): string => {
    const [r, g, b] = palette[tone].map((v) => Math.round(v * 255));
    return `rgba(${r},${g},${b},${alpha})`;
  };
  // A plate and its words, and after a name the letter of its colour: an agent's or a state's.
  const [box, words] = [`fill:${c("bg", 0.94)};stroke:`, (colour: string): string => `{fill:${colour};color:${colour}}`];
  const held = Object.entries(TONES).slice(1).map(([letter, tone]) => {
    const colour = lineColour(palette, tone, 1, 1);
    return `${scope}.p${letter}{${box}${colour}}${scope}.h${letter}${words(colour)}`;
  });
  return `${rules.join("")}${scope}.p{${box}${c("ink", palette.dark ? 0.18 : 0.24)}}${scope}.k{fill:${c("bg", 1)};stroke:${c("ink", 0.6)}}${scope}.c{fill:${c("ink", 0.2)}}${scope}.q{fill:${c("bg", 0.94)}}${scope}.n{stroke:${c("ink", 0.4)}}${scope}.h${words(c("ink", 1))}${scope}.s${words(c("ink", 0.66))}${held.join("")}`;
}

/** The rules that are the same in both themes. A glow has its fill as an attribute, which any rule for `path` would undo. */
export const SHARED_RULES = `path{stroke-linejoin:round}path:where(:not([fill])){fill:none}[class^=F]{stroke-width:.7}[class^=B]{stroke-width:1.5}[class^=D]{stroke-dasharray:4 5}[class^=I]{fill-rule:evenodd}[class^=S]{stroke-width:2;stroke-linecap:round}.o{stop-opacity:0}text{font:500 ${TYPE.size}px ${FACE};white-space:pre}${[TYPE.least, TYPE.tiny, TYPE.small, TYPE.large].map((size) => `.z${size}{font-size:${size}px}`).join("")}`;

/** A whole SVG file, in one theme's colours. Its label says too when its data is an example. */
export function svgFile(scene: Drawing, p: Projection, palette: Palette, label: string): string {
  const { drawing, captions, styles } = still(scene, p);
  return svgOf({ body: drawing + captions, styles }, p, palette, scene.example ? `${label} (${EXAMPLE.toLowerCase()})` : label);
}
export function svgOf({ body, styles }: { body: string; styles: readonly string[] }, p: Projection, palette: Palette, label: string): string {
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${p.width} ${p.height}" width="${p.width}" height="${p.height}" role="img" aria-label="${escaped(label)}"><style>${SHARED_RULES}${styleRules(styles, palette)}</style>${body}</svg>\n`;
}
