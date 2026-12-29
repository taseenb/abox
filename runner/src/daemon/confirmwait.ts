/**
 * The hold of a task whose decision log a person changed (`confirm.ts` asks): a held run ends as a pause ends it (the
 * work kept, the slot freed), and a task with no run holds at once. Either way the task is `waiting` on `confirm`
 * (`agent:waiting`, "waiting for confirmation"), and the record's `confirm` keeps the state it left.
 */
import type { ActiveRun } from "../state.js";
import type { TaskState } from "../task.js";
import { carrySpend } from "./budgetwait.js";
import type { Deps } from "./deps.js";
import { endKept } from "./endkept.js";
import { ledgerKeys } from "./items.js";
import { dequeue } from "./mentions.js";
import { recordOf, setState, type ThreadRef } from "./threads.js";

/** A held run's end: the work kept, the task `waiting` on `confirm`. The budget carries, as a pause's does. */
export async function confirmWaitRun(d: Deps, active: ActiveRun): Promise<void> {
  if (!d.store.get(active.run_id)) return;
  const confirm = recordOf(d, active)?.confirm;
  if (confirm === undefined) {
    d.log({ level: "warn", msg: "a run asked to hold for a confirmation has none on its record: it goes on", ...ledgerKeys(active) });
    return;
  }
  confirm.held = true;
  confirm.from = "working";
  d.log({ level: "info", msg: "run holds for a confirmation", ...ledgerKeys(active), phase: active.phase });
  carrySpend(d, active);
  await setState(d, active, "wait", "waiting", { from: "working", run_id: active.run_id });
  await endKept(d, active, "confirm");
}

/**
 * A task with no run held at once, from `from` (a queued one's start dropped, as a pause drops it). A task that ended
 * (`done`, stopped) holds nothing: the change is dropped.
 */
export async function holdNow(d: Deps, at: ThreadRef, from: TaskState): Promise<void> {
  const record = recordOf(d, at);
  const confirm = record?.confirm;
  if (record === undefined || confirm === undefined) return;
  if (from !== "queued" && from !== "waiting" && from !== "paused" && from !== "review" && from !== "blocked") {
    delete record.confirm;
    d.state.save();
    d.log({ level: "info", msg: "a change to a decision has nothing to hold: the task ended", thread: at.thread, state: from });
    return;
  }
  if (from === "queued") dequeue(d, (entry) => entry.source === at.source && entry.thread === at.thread);
  confirm.held = true;
  confirm.from = from;
  // a task waiting already (on its budget, on answers) stays `waiting`: only what it waits on changes
  if (from === "waiting") record.on = "confirm";
  else await setState(d, at, "hold", "waiting", { from });
  d.state.save();
  d.log({ level: "info", msg: "the task holds for a confirmation", thread: at.thread, from });
}

/** A change asked while the run was ending another way (a pause, a budget, its questions), or in a step: held now. */
export async function holdPending(d: Deps, at: ThreadRef): Promise<void> {
  const record = recordOf(d, at);
  if (record?.confirm === undefined || record.confirm.held === true || d.store.forThread(at.source, at.thread)) return;
  await holdNow(d, at, record.state);
}
