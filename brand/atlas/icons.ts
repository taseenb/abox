// The marks. In a drawing each is on a plate with a border, which stands in the scene (paint.ts). Each is one path in a
// field of 24 by 24, filled or drawn as a line. `icons/` has the same ones as files, for a page to use alone
// (gallery/icons.mjs writes them, and a test holds that they agree). Pure.
//
// GitHub's is its own mark (octicons, MIT): only to say "GitHub", unaltered, and in the page's ink alone. The bot is
// abox's own. The others are Lucide's (ISC).

export interface Icon {
  d: string;
  /** Filled, or a line two units wide. */
  fill: boolean;
}

export const ICONS = {
  /** abox's event listener: it sees a new trigger and starts the run. */
  bot: { fill: true, d: "M11 1h2v4h6a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2h6zM7 10v5h3v-5zM14 10v5h3v-5zM0 10h2v6H0zM22 10h2v6h-2z" },
  github: { fill: true, d: "M10.226 17.284c-2.965-.36-5.054-2.493-5.054-5.256 0-1.123.404-2.336 1.078-3.144-.292-.741-.247-2.314.09-2.965.898-.112 2.111.36 2.83 1.01.853-.269 1.752-.404 2.853-.404 1.1 0 1.999.135 2.807.382.696-.629 1.932-1.1 2.83-.988.315.606.36 2.179.067 2.942.72.854 1.101 2 1.101 3.167 0 2.763-2.089 4.852-5.098 5.234.763.494 1.28 1.572 1.28 2.807v2.336c0 .674.561 1.056 1.235.786 4.066-1.55 7.255-5.615 7.255-10.646C23.5 6.188 18.334 1 11.978 1 5.62 1 .5 6.188.5 12.545c0 4.986 3.167 9.12 7.435 10.669.606.225 1.19-.18 1.19-.786V20.63a2.9 2.9 0 0 1-1.078.224c-1.483 0-2.359-.808-2.987-2.313-.247-.607-.517-.966-1.034-1.033-.27-.023-.359-.135-.359-.27 0-.27.45-.471.898-.471.652 0 1.213.404 1.797 1.235.45.651.921.943 1.483.943.561 0 .92-.202 1.437-.719.382-.381.674-.718.944-.943" },
  draft: { fill: false, d: "M15 18a3 3 0 1 0 6 0a3 3 0 1 0-6 0M3 6a3 3 0 1 0 6 0a3 3 0 1 0-6 0M18 6V5M18 11v-1M6 9v12" },
  check: { fill: false, d: "M20 6 9 17l-5-5" },
  cross: { fill: false, d: "M18 6 6 18M6 6l12 12" },
} as const satisfies Record<string, Icon>;
export type IconName = keyof typeof ICONS;

/** An icon as a file of its own, in the colour of the text round it. */
export const iconFile = ({ d, fill }: Icon): string =>
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path ${fill ? 'fill="currentColor" fill-rule="evenodd"' : 'fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"'} d="${d}"/></svg>\n`;

/** The marks in a line of a caption, in a field of 10 by 10 and in the line's colour: a bullet, the ring of a wait and a cross before it, and a branch (Lucide's) before its name. */
export const ROW_MARKS = {
  dot: '<path fill="currentColor" d="M3 3h4v4H3z"/>',
  run: '<path fill="currentColor" d="M2 .8l7 4.2l-7 4.2z"/>',
  cross: '<path fill="none" stroke="currentColor" stroke-width="1.6" d="M1.5 1.5l7 7M8.5 1.5l-7 7"/>',
  branch: '<path transform="scale(.417)" fill="none" stroke="currentColor" stroke-width="2.8" d="M6 3v12M15 6a3 3 0 1 0 6 0a3 3 0 1 0-6 0M3 18a3 3 0 1 0 6 0a3 3 0 1 0-6 0M18 9a9 9 0 0 1-9 9"/>',
  wait: Array.from({ length: 8 }, (_none, n) => {
    const [x, y] = [Math.sin((n * Math.PI) / 4), -Math.cos((n * Math.PI) / 4)].map((v) => (r: number): string => (5 + r * v).toFixed(1)) as [(r: number) => string, (r: number) => string];
    return `<path fill="none" stroke="currentColor" stroke-width="1.3" stroke-opacity="${(0.3 + 0.1 * n).toFixed(1)}" d="M${x(2.2)} ${y(2.2)}L${x(4.8)} ${y(4.8)}"/>`;
  }).join(""),
} as const;
