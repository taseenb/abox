// The measures the parts share, in units of the floor. A run goes along x, from GitHub to GitHub, and nothing turns back:
//   GitHub · the trigger | abox's bot · the lanes' road | the room: four stations and agentd's cell | the secrets proxy ·
//   the road out · the bot | the change · GitHub
export const CELL = 1.1;
export const LANE = 4 * CELL;
export const STATION = 3 * CELL;
export const PAD = 3 * CELL - 0.1;
/** The height things move at. */
export const PORT = CELL / 2;

/** How wide the plate of each icon of the road is, in pixels (`sizeAt` in captions.ts). */
export const ICON = { github: 26, bot: 26, thread: 26, message: 24, sent: 20, globe: 22, paper: 23 } as const;

/** Clear floor between two steps at the end of a lane, so that each is seen alone: the review, agentd's tests and its scan, the secrets proxy, the bot. */
const CLEAR = 1.2;
/** The agents' room: the door a run comes in by, the stations, agentd's place, and where it ends. */
export const DOOR = -5.5;
const LAST = -2.75 + 3 * STATION;
/** Where agentd has what a run made, and tests it: the place's middle, and its side. */
export const PLACE = 2 * CELL;
export const GATE = LAST + STATION / 2 + CLEAR + PLACE / 2;
/** Where agentd scans the change for secrets: at the end of its place, before the secrets proxy. */
export const SCAN = GATE + PLACE / 2;
export const EDGE = SCAN + CLEAR;
export const stationX = (at: number): number => -2.75 + Math.min(at, 3) * STATION + Math.max(at - 3, 0) * (GATE - LAST);
/** A lane's own floor: whoever points at it means the run, or the session, that has it. */
export const GROUND: readonly [number, number, number][] = [[DOOR, 0, -1.5 * CELL], [EDGE, 0, -1.5 * CELL], [EDGE, 0, 1.5 * CELL], [DOOR, 0, 1.5 * CELL]];
/** The secrets proxy: an area where the room ends, and how deep it is. A request to a service has its secret swapped in it; a change only crosses it. */
export const PROXY = EDGE;
export const AREA = CELL;

/** On the computer, on both sides of the room: the road the lanes share, and the bot. */
export const ROAD_IN = DOOR - 0.9;
export const ROAD_OUT = PROXY + AREA + 0.6;
export const BOT_IN = ROAD_IN - 1.2;
export const BOT_OUT = ROAD_OUT + 1.8;
export const HULL = { x0: BOT_IN - 1.2, x1: BOT_OUT + 1.2, middle: (BOT_IN + BOT_OUT) / 2 };

/** Outside: what starts a run and what it leaves, then GitHub. */
export const TRIGGER = HULL.x0 - 4;
export const CHANGE = HULL.x1 + 1.9;
export const GITHUB_IN = TRIGGER - 5.4;
export const GITHUB_OUT = CHANGE + 3.6;
/** A service that a request goes to: straight on from the middle of its lane, half way between where a change lands and GitHub, so it is clear of the box and of both. */
export const SERVICE: readonly [number, number, number] = [(CHANGE + GITHUB_OUT) / 2, PORT, 0];
/** Near by, how far behind the lane's middle the road to GitHub is, at both ends: what is straight on from a lane is a service, as where the whole box is seen. */
export const SIDE_ROAD = 2.6;
