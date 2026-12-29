/** The box's capacity (`/etc/abox/capacity.json`; the CLI owns the formula) and the live headroom a new run needs. */
import { readFileSync, statfsSync } from "node:fs";

import { MAX_PARALLEL_RUNS } from "./config.js";
import { errorMessage } from "./util.js";

const GIB = 1024 ** 3;
const HEADROOM_MEM_BYTES = 3 * GIB;
const HEADROOM_DISK_BYTES = 10 * GIB;

export interface CapacityInfo {
  slots: number;
  computed: number | null;
  /** `cpu`, `ram` or `disk`: what limited `computed`. */
  limited_by: string | null;
  /** `limits.max_parallel_runs` when set; it sets `slots`. */
  override: number | null;
  problem?: string;
}

const fallback = (problem: string): CapacityInfo => ({ slots: 1, computed: null, limited_by: null, override: null, problem });

/** No capacity.json: one slot, and why. */
export function missingCapacity(path: string): CapacityInfo {
  return fallback(`${path} does not exist (run sudo abox config sync)`);
}

/** capacity.json, or one slot and why: a missing or unreadable file never stops agentd. */
export function readCapacity(path: string): CapacityInfo {
  let raw: string;
  try {
    raw = readFileSync(path, "utf8");
  } catch (error) {
    const code = (error as NodeJS.ErrnoException).code;
    return code === "ENOENT" ? missingCapacity(path) : fallback(`${path}: ${errorMessage(error)}`);
  }
  return parseCapacity(raw, path);
}

/** capacity.json's text (a reload parses the bytes it read); one that does not parse is one slot and why. */
export function parseCapacity(raw: string, path: string): CapacityInfo {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return fallback(`${path} is not valid JSON`);
  }
  const doc = (typeof parsed === "object" && parsed !== null ? parsed : {}) as Record<string, unknown>;
  const slots = doc.slots;
  if (typeof slots !== "number" || !Number.isInteger(slots) || slots < 1 || slots > MAX_PARALLEL_RUNS) {
    return fallback(`${path}: slots must be a whole number from 1 to ${MAX_PARALLEL_RUNS}`);
  }
  const whole = (value: unknown): number | null => (typeof value === "number" && Number.isInteger(value) && value > 0 ? value : null);
  return {
    slots,
    computed: whole(doc.computed),
    limited_by: typeof doc.limited_by === "string" ? doc.limited_by : null,
    override: whole(doc.override),
  };
}

export interface Headroom {
  memAvailable(): number | null;
  diskFree(): number | null;
  need?: { memory: number; disk: number };
}

export function parseMemAvailable(meminfo: string): number | null {
  const match = /^MemAvailable:\s+(\d+)\s*kB/m.exec(meminfo);
  return match ? Number(match[1]) * 1024 : null;
}

/** `disk` paths are tried in order: agentd's unit cannot see the agents' home, so its repositories dir stands in. */
export function systemHeadroom(meminfo: string, disk: string | string[], need?: Headroom["need"]): Headroom {
  const disks = typeof disk === "string" ? [disk] : disk;
  return {
    ...(need ? { need } : {}),
    memAvailable: () => {
      try {
        return parseMemAvailable(readFileSync(meminfo, "utf8"));
      } catch {
        return null;
      }
    },
    diskFree: () => {
      for (const path of disks) {
        try {
          const stats = statfsSync(path);
          return Number(stats.bavail) * Number(stats.bsize);
        } catch {
          // the next path
        }
      }
      return null;
    },
  };
}

export function unreadableProbes(headroom: Headroom): Array<"memory" | "disk"> {
  const out: Array<"memory" | "disk"> = [];
  if (headroom.memAvailable() === null) out.push("memory");
  if (headroom.diskFree() === null) out.push("disk");
  return out;
}

export function headroomShort(headroom: Headroom): "memory" | "disk" | null {
  const need = headroom.need ?? { memory: HEADROOM_MEM_BYTES, disk: HEADROOM_DISK_BYTES };
  const memory = headroom.memAvailable();
  if (memory !== null && memory < need.memory) return "memory";
  const disk = headroom.diskFree();
  if (disk !== null && disk < need.disk) return "disk";
  return null;
}

export interface BoxCapacity {
  info: CapacityInfo;
  headroom: Headroom | null;
  refusal: { reason: "memory" | "disk"; at: string } | null;
}

export function oneSlot(problem = "no capacity was given"): BoxCapacity {
  return { info: { slots: 1, computed: null, limited_by: null, override: null, problem }, headroom: null, refusal: null };
}
