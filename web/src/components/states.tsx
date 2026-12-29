import { CloudOff, KeyRound, LogIn, ShieldAlert, TimerOff } from "lucide-react";
import { Fragment, type ReactNode } from "react";

import { Badge } from "@brand/parts/badge";
import { Wordmark } from "@brand/parts/wordmark";

import { Dormant } from "@/components/look/lanes";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock } from "@/components/ui/code";
import { Spinner } from "@/components/ui/spinner";
import { ApiFailure } from "@/lib/api";
import { useBox } from "@/lib/box";
import { cn } from "@/lib/cn";
import { absoluteTime } from "@/lib/format";
import { MotionProvider } from "@/lib/motion";
import { usePages } from "@/lib/settings";

/** Every one says what happened and what to do, in the words of the CLI. */

/** abox's mark above a gate screen and the first load: the badge and the wordmark. */
const Mark = () => (
  <div className="flex items-center gap-2 text-foreground">
    <Badge className="size-6" />
    <Wordmark className="h-5 w-auto" />
  </div>
);

/**
 * The gate screens' one frame: the mark, then a card in the frame's shape (rounded-2xl, the brand's 4 px), under
 * the dormant box, still: nothing moves beside an error.
 */
function Screen({ icon, title, children, actions }: { icon: ReactNode; title: string; children: ReactNode; actions?: ReactNode }) {
  return (
    <main className="grid min-h-svh grid-cols-1 place-items-center p-6">
      <div className="w-full max-w-xl space-y-4">
        <Dormant />
        <Mark />
        <div className="space-y-4 rounded-2xl border bg-card p-6 text-card-foreground shadow-xs">
          <div className="flex items-center gap-3">
            <span aria-hidden="true" className="grid size-8 place-items-center rounded-lg border bg-card text-muted-foreground">
              {icon}
            </span>
            <h1 className="text-heading font-semibold tracking-tight">{title}</h1>
          </div>
          <div className="space-y-3 text-body text-muted-foreground">{children}</div>
          {actions !== undefined ? <div className="flex gap-2">{actions}</div> : null}
        </div>
      </div>
    </main>
  );
}

/** The client's command first (it opens the tunnel and the link in one step), the box's for a computer without abox. */
const GetALink = () => (
  <>
    <p>
      On your computer, run <Code>abox web</Code>: it opens the tunnel and logs you in. On a computer without abox, run <Code>sudo abox web</Code> on the
      box. It prints a login link that works once, for 5 minutes, and the SSH tunnel command that makes the link reachable from here.
    </p>
    <CodeBlock>{"# on your computer, in a second terminal (keep it open):\nssh -N -L 49390:127.0.0.1:49381 you@your-box\n\n# on the box:\nsudo abox web"}</CodeBlock>
  </>
);

/** The first load, before the box is known: its motion is the default setting's (no box yet) and the system's. */
export function Splash() {
  return (
    <MotionProvider box={null}>
      <main className="grid min-h-svh place-items-center p-6">
        <div className="flex flex-col items-center gap-4">
          <Mark />
          <p role="status" className="flex items-center gap-2 text-body text-muted-foreground">
            <Spinner /> Loading…
          </p>
        </div>
      </main>
    </MotionProvider>
  );
}

export function NotLoggedIn() {
  return (
    <Screen icon={<LogIn className="size-5" />} title="You are not logged in">
      <p>This page shows what one box is doing. From here you can put it on standby, stop or retry a run, and change its extensions' credentials, provider keys and models. You need a login link from the box to open it.</p>
      <GetALink />
    </Screen>
  );
}

export function SessionExpired() {
  return (
    <Screen icon={<TimerOff className="size-5" />} title="Your login ended">
      <p>
        A login lasts 8 hours, and restarting the web service ends every login. What you asked of the box before it ended still stands.
      </p>
      <GetALink />
    </Screen>
  );
}

export function LoginFailed({ reason, retryAfter }: { reason: "invalid" | "rate-limited" | "unavailable"; retryAfter?: number | undefined }) {
  if (reason === "rate-limited") {
    return (
      <Screen icon={<ShieldAlert className="size-5" />} title="Too many failed logins">
        <p>
          The web service refuses logins for a short while after five failures. Try again in {retryAfter ?? 60} seconds, with a link from{" "}
          <Code>sudo abox web</Code>.
        </p>
      </Screen>
    );
  }
  if (reason === "unavailable") {
    return (
      <Screen icon={<ShieldAlert className="size-5" />} title="The box could not log you in">
        <p>
          The web service answered with an error. Run <Code>abox web status</Code> and <Code>abox doctor</Code> on the box.
        </p>
      </Screen>
    );
  }
  return (
    <Screen icon={<KeyRound className="size-5" />} title="That login link did not work">
      <p>A link works once, for 5 minutes, and only on the box that printed it. You see this page when you open a link a second time or after it expired.</p>
      <GetALink />
    </Screen>
  );
}

export function ApiUnreachable({ onRetry }: { onRetry: () => void }) {
  return (
    <Screen
      icon={<CloudOff className="size-5" />}
      title="The box does not answer"
      actions={
        <Button variant="outline" onClick={onRetry}>
          Try again
        </Button>
      }
    >
      <p>
        If you reach the box through an SSH tunnel, check that the tunnel is still open. It closes when the connection drops. On your computer,{" "}
        <Code>abox web</Code> opens it again. On the box, run <Code>abox web status</Code> to see whether the web service is running.
      </p>
      <CodeBlock>{"ssh -N -L 49390:127.0.0.1:49381 you@your-box"}</CodeBlock>
    </Screen>
  );
}


export function Loading({ children = "Loading…" }: { children?: ReactNode }) {
  return (
    <p role="status" className="flex items-center gap-2 text-body text-muted-foreground">
      <Spinner />
      {children}
    </p>
  );
}

export function LoadFailed({ title, error }: { title: string; error: Error | null }) {
  const unreachable = error instanceof ApiFailure && error.kind === "unreachable";
  return (
    <Alert variant="danger" title={unreachable ? "The box does not answer" : title}>
      {unreachable ? "Check the SSH tunnel. This page retries by itself." : (error?.message ?? "unknown error")}
    </Alert>
  );
}

export function StaleNotice({ error, updatedAt, className }: { error: Error; updatedAt?: number; className?: string }) {
  return (
    <Alert variant="warning" title="Showing the last answer" {...(className !== undefined ? { className } : {})}>
      The box did not answer the latest refresh ({error.message}). This page retries by itself.
      {updatedAt !== undefined && updatedAt > 0 ? (
        <>
          {" "}
          The data below is from <time dateTime={new Date(updatedAt).toISOString()}>{absoluteTime(new Date(updatedAt).toISOString())}</time>.
        </>
      ) : null}
    </Alert>
  );
}

export function Dimmed({ when, className, children }: { when: boolean; className?: string; children: ReactNode }) {
  return (
    <div className={cn("transition-opacity", when && "opacity-60", className)} aria-busy={when}>
      {children}
    </div>
  );
}

/** The commands that open a session, one for each installed harness, from the names in the box's answer (web/src names no
 * extension: cli/internal/layers/boundary_test.go). A harness's command is its name in lower case; none known: nothing. */
function useSessionCommands(): string[] {
  const box = useBox();
  const at = box.box !== null && box.boxes.length > 1 ? `-b ${box.box} ` : "";
  return usePages()
    .pages.filter((page) => page.own_harness === true && /^[a-z][a-z0-9-]*$/i.test(page.title))
    .map((page) => `abox ${at}${page.title.toLowerCase()}`);
}

/** How work starts on the box, a line for each mode, where a page has no work to show. */
export function TwoModes() {
  const commands = useSessionCommands();
  return (
    <>
      <p>
        Autonomous mode: comment <Code>/abox</Code> on an issue, and agents do the work in a run.
      </p>
      <p>
        Direct mode:{" "}
        {commands.length > 0 ? (
          <>
            run{" "}
            {commands.map((command, n) => (
              <Fragment key={command}>
                {n > 0 ? " or " : null}
                <Code>{command}</Code>
              </Fragment>
            ))}{" "}
            in your terminal
          </>
        ) : (
          "open a session from your terminal"
        )}
        , and drive the harness yourself.
      </p>
    </>
  );
}

export function EmptyBox() {
  return (
    <Alert title="No runs yet">
      <TwoModes />
      <p>A new run shows here within a few seconds.</p>
    </Alert>
  );
}

export function NoTrail({ reason, retentionDays }: { reason: "retention" | "missing" | null; retentionDays?: number | null }) {
  if (reason === "retention") {
    return (
      <Alert title="This run's trail was removed">
        Trails are kept for {retentionDays ?? "a limited number of"} days to limit disk use. The summary and the stages from the ledger remain.
      </Alert>
    );
  }
  return (
    <Alert title="This run has no trail">
      It ran before trails existed, or the trail writer failed for it. Trails were added in abox 0.4. The Health page shows the writer's error count. The
      ledger summary is complete either way.
    </Alert>
  );
}

export function TrailsDisabled({ errors }: { errors: number }) {
  return (
    <Alert variant="warning" title="Trail writing is failing">
      The trail writer reported {errors} {errors === 1 ? "error" : "errors"}. Runs are not affected: they continue, and the ledger records them. Some trails are
      missing or short. Run <Code>abox journal</Code> on the box to see the cause.
    </Alert>
  );
}
