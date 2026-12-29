import type { HealthView, OpSourcesSkipped, OpSwitched } from "@api/types";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Pause, Play } from "lucide-react";
import { useState } from "react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { api } from "@/lib/api";
import { toMs } from "@/lib/format";

import { ControlFailure } from "./control-answer";
import { FreshLinkDialog, needsFreshLogin, OpFailure } from "./op-failure";
import { useOp } from "./use-op";

export const HEADER_HEALTH_MS = 30_000;

/**
 * Past this time on standby, "Standby off" asks whether to read or skip the comments made meanwhile, as `abox standby
 * off` does.
 */
export const ASKS_AFTER_MS = 3_600_000;

/** How long the box was on standby, in `abox standby off`'s words (ops.StandbyFor): whole minutes under an hour, whole hours past one. */
export const standbyFor = (ms: number): string => (ms < ASKS_AFTER_MS ? `${Math.floor(ms / 60_000)} min` : `${Math.floor(ms / ASKS_AFTER_MS)} h`);

/** What the skip did, in `abox standby skip`'s words; a queued one in `abox standby off --skip`'s. */
export function skippedLine(result: OpSourcesSkipped): string {
  if (result.answer === "queued") return "agentd is busy and skips the backlog at its next tick, so standby stays on. Press Skip again in a moment.";
  if (result.skipped.length === 0) return "No source has read anything yet: there is no backlog to skip.";
  // a source held by its floor or a back-off is asked later: it reads from the skip if it takes the skip's time, else
  // from that ask
  const held = result.skipped.filter((s) => s.from !== undefined).map((s) => s.source);
  if (held.length > 0) return `Skipped the backlog: every source reads from now; ${held.join(", ")} (held back) ${held.length === 1 ? "is" : "are"} asked later and may read from then.`;
  return "Skipped the backlog: every source reads from now.";
}

const withStandby = (old: HealthView | undefined, result: OpSwitched): HealthView | undefined =>
  old === undefined ? old : { ...old, paused: result.standby, standby_since: result.standby ? result.since : undefined };

/**
 * Standby starts no new work and interrupts nothing in flight, and turning it off undoes it, so neither asks first; but
 * past an hour on standby, turning it off asks whether to read or skip the comments made meanwhile (`StandbyQuestion`).
 */
export function StandbySwitch() {
  const health = useQuery({ queryKey: ["health"], queryFn: api.health, refetchInterval: HEADER_HEALTH_MS });
  const client = useQueryClient();
  const op = useOp<OpSwitched>();
  const [asking, setAsking] = useState<string | null>(null);
  if (health.data === undefined) return null;
  const standby = health.data.paused;
  const since = standby ? toMs(health.data.standby_since) : null;
  const name = standby ? "standby.off" : "standby.on";
  const switched = (result: OpSwitched) => client.setQueryData<HealthView>(["health"], (old) => withStandby(old, result));
  const flip = () => {
    const age = since === null ? 0 : Date.now() - since;
    if (age > ASKS_AFTER_MS) setAsking(standbyFor(age));
    else op.mutate({ name }, { onSuccess: switched });
  };
  const failed = op.isError ? op.error : null;
  return (
    <div className="flex shrink-0 items-center gap-2">
      {standby ? (
        <Badge variant="warning" title="The box starts no new runs until standby is off. Your own sessions still open.">
          On standby
        </Badge>
      ) : null}
      <Button
        variant={standby ? "outline" : "ghost"}
        size="sm"
        onClick={flip}
        disabled={op.isPending || asking !== null}
        aria-label={standby ? "Turn standby off" : "Turn standby on"}
        title={standby ? "Standby off: the box starts runs again" : "Standby on: the box starts no new runs, and the running tasks go on"}
      >
        {standby ? <Play aria-hidden="true" /> : <Pause aria-hidden="true" />}
        <span className="hidden lg:inline">{op.isPending ? (standby ? "Turning off…" : "Turning on…") : standby ? "Standby off" : "Standby on"}</span>
      </Button>
      {asking !== null ? <StandbyQuestion age={asking} onSwitched={switched} onClose={() => setAsking(null)} /> : null}
      {failed !== null && needsFreshLogin(failed) ? (
        <FreshLinkDialog detail={failed.message} onClose={op.reset} />
      ) : failed !== null ? (
        <Dialog
          title={`Could not turn standby ${(op.variables?.name ?? name) === "standby.on" ? "on" : "off"}`}
          onClose={op.reset}
          actions={
            <Button data-autofocus onClick={op.reset}>
              Close
            </Button>
          }
        >
          <OpFailure error={failed} />
        </Dialog>
      ) : null}
    </div>
  );
}

/**
 * `abox standby off`'s question: Read turns standby off (standby.off); Skip skips every source's backlog
 * (sources.skip), then turns standby off, and says what the skip did. Cancel changes nothing. After a skip, a failed
 * standby.off is tried again without skipping twice. A skip that agentd queues (busy) leaves standby on, as `abox
 * standby off --skip` does: the loop would read the backlog otherwise. Skip again skips again.
 */
function StandbyQuestion({ age, onSwitched, onClose }: { age: string; onSwitched: (result: OpSwitched) => void; onClose: () => void }) {
  const skip = useOp<OpSourcesSkipped>();
  const off = useOp<OpSwitched>();
  const [skipped, setSkipped] = useState<OpSourcesSkipped | null>(null);
  const [done, setDone] = useState(false);
  const [choice, setChoice] = useState<"read" | "skip" | null>(null);
  const pending = skip.isPending || off.isPending;
  const failed = skip.isError ? skip.error : off.isError ? off.error : null;
  const turnOff = (then: () => void) =>
    off.mutate(
      { name: "standby.off" },
      {
        onSuccess: (result) => {
          onSwitched(result);
          then();
        },
      },
    );
  const read = () => {
    setChoice("read");
    skip.reset();
    turnOff(onClose);
  };
  const skipThenOff = () => {
    setChoice("skip");
    if (skipped?.answer === "done") {
      turnOff(() => setDone(true));
      return;
    }
    skip.mutate(
      { name: "sources.skip" },
      {
        onSuccess: (result) => {
          setSkipped(result);
          if (result.answer === "done") turnOff(() => setDone(true));
        },
      },
    );
  };
  if (failed !== null && needsFreshLogin(failed)) return <FreshLinkDialog detail={failed.message} onClose={onClose} />;
  if (done && skipped !== null) {
    return (
      <Dialog
        key="done"
        title="Standby is off"
        onClose={onClose}
        actions={
          <Button data-autofocus onClick={onClose}>
            Close
          </Button>
        }
      >
        <p>{skippedLine(skipped)}</p>
      </Dialog>
    );
  }
  return (
    <Dialog
      key="question"
      title="Turn standby off?"
      onClose={pending ? undefined : onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose} disabled={pending} data-autofocus>
            {failed !== null ? "Close" : "Cancel"}
          </Button>
          <Button variant="outline" onClick={skipThenOff} disabled={pending}>
            {skip.isPending ? "Skipping…" : off.isPending && choice === "skip" ? "Turning off…" : "Skip"}
          </Button>
          <Button onClick={read} disabled={pending}>
            {off.isPending && choice === "read" ? "Turning off…" : "Read"}
          </Button>
        </>
      }
    >
      <p>The box was on standby for {age}. Read the comments made meanwhile, or skip them?</p>
      <p>Skip: every source reads from now, and the comments made meanwhile get no answer.</p>
      {skipped !== null ? <p>{skippedLine(skipped)}</p> : null}
      {skip.isError ? <ControlFailure error={skip.error} /> : off.isError ? <OpFailure error={off.error} /> : null}
    </Dialog>
  );
}
