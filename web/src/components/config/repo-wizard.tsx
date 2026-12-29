import { ArrowLeft, ArrowRight, Search } from "lucide-react";
import { useDeferredValue, useId, useState } from "react";

import type { OpCandidates, OpInspected } from "@api/types";

import { type Said } from "@/components/config/frame";
import { appliedText, PlannedDialog } from "@/components/config/plan";
import { ValuesPanel } from "@/components/config/values";
import { Loading, LoadFailed } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Field, Textarea, TextInput } from "@/components/ui/fields";
import { Section } from "@/components/ui/layout";
import { StatusBadge } from "@/components/ui/status";
import { cn } from "@/lib/cn";
import { linesOf, useCandidates, useInspect } from "@/lib/config";
import { KIND_ICONS } from "@/lib/icons";

/** `box.ValidRepoSlug`: owner/name, the repo host's slug limits. */
export const REPO_SLUG = /^[A-Za-z0-9]+(-[A-Za-z0-9]+)*\/[A-Za-z0-9._-]+$/;
export const validSlug = (slug: string): boolean => REPO_SLUG.test(slug) && slug.split("/")[0]!.length <= 39 && !/^\.\.?$/.test(slug.split("/")[1]!) && !slug.endsWith(".git");

const STEPS = ["Repository", "Commands", "Values", "Plan"] as const;

export function RepoWizard({ onClose, onSaid }: { onClose: () => void; onSaid: (said: Said) => void }) {
  const [step, setStep] = useState(0);
  const [slug, setSlug] = useState<string | null>(null);
  return (
    <Section icon={KIND_ICONS.repository} title="Add a repository" description="Choose a repository the box can reach, then its setup and test commands and its values. The last step shows the plan." boxed>
      <ol aria-label="Steps" className="mb-4 flex flex-wrap gap-2 text-label">
        {STEPS.map((name, i) => (
          <li key={name} aria-current={i === step ? "step" : undefined} className={cn("rounded-md border px-2 py-1", i === step ? "border-foreground text-foreground" : "text-muted-foreground")}>
            {i + 1}. {name}
          </li>
        ))}
      </ol>
      {step === 0 ? (
        <ChooseRepo
          chosen={slug}
          onCancel={onClose}
          onNext={(picked) => {
            setSlug(picked);
            setStep(1);
          }}
        />
      ) : slug !== null ? (
        <Inspected slug={slug} step={step} setStep={setStep} onClose={onClose} onSaid={onSaid} />
      ) : null}
    </Section>
  );
}

function ChooseRepo({ chosen, onCancel, onNext }: { chosen: string | null; onCancel: () => void; onNext: (slug: string) => void }) {
  const query = useCandidates();
  const [search, setSearch] = useState("");
  const [typed, setTyped] = useState(chosen ?? "");
  const deferred = useDeferredValue(search.trim().toLowerCase());
  const searchId = useId();
  const typedId = useId();
  const slug = typed.trim();
  return (
    <div className="space-y-3">
      {query.data === undefined ? (
        query.isPending ? (
          <Loading>Asking the repository host which repositories the box can reach…</Loading>
        ) : (
          <LoadFailed title="Could not list the repositories the box can reach" error={query.error} />
        )
      ) : (
        <Candidates view={query.data} search={deferred} searchId={searchId} searchText={search} setSearch={setSearch} picked={slug} onPick={setTyped} />
      )}
      <Field label="Repository (OWNER/REPO)" htmlFor={typedId}>
        <TextInput id={typedId} value={typed} onChange={(event) => setTyped(event.target.value)} autoComplete="off" spellCheck={false} autoCapitalize="off" placeholder="acme/api" />
      </Field>
      {slug !== "" && !validSlug(slug) ? <p className="text-label text-destructive">A repository is OWNER/REPO, as its host names it.</p> : null}
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        <Button disabled={!validSlug(slug)} onClick={() => onNext(slug)}>
          Next
          <ArrowRight aria-hidden="true" />
        </Button>
      </div>
    </div>
  );
}

function Candidates({
  view,
  search,
  searchId,
  searchText,
  setSearch,
  picked,
  onPick,
}: {
  view: OpCandidates;
  search: string;
  searchId: string;
  searchText: string;
  setSearch: (text: string) => void;
  picked: string;
  onPick: (slug: string) => void;
}) {
  const shown = view.repos.filter((repo) => search === "" || repo.slug.toLowerCase().includes(search));
  return (
    <div className="space-y-2">
      <div className="relative">
        <label className="sr-only" htmlFor={searchId}>
          Search the repositories
        </label>
        <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted-foreground" />
        <TextInput id={searchId} type="search" value={searchText} onChange={(event) => setSearch(event.target.value)} placeholder="Search the repositories" className="pl-8" />
      </div>
      {(view.notes ?? []).map((note) => (
        <p key={note} className="text-label text-muted-foreground">
          {note}
        </p>
      ))}
      {view.truncated ? <p className="text-label text-muted-foreground">The repository host's list is incomplete. If the repository is not here, type its name below.</p> : null}
      <ul aria-label="Repositories the box reaches" className="kit-bordered kit-divided max-h-64 overflow-y-auto">
        {shown.length === 0 ? <li className="px-3 py-2 text-body text-muted-foreground">None matches.</li> : null}
        {shown.map((repo) => (
          <li key={repo.slug}>
            <button
              type="button"
              aria-pressed={picked === repo.slug}
              onClick={() => onPick(repo.slug)}
              className={cn("flex min-h-9 w-full flex-wrap items-center gap-2 px-3 py-2 text-left text-body hover:bg-raised", picked === repo.slug && "bg-raised")}
            >
              <KIND_ICONS.repository aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 truncate font-mono">{repo.slug}</span>
              <StatusBadge tone={repo.private ? "neutral" : "warn"}>{repo.private ? "private" : "public"}</StatusBadge>
              {repo.managed ? <StatusBadge tone="info">configured</StatusBadge> : null}
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Inspected({ slug, step, setStep, onClose, onSaid }: { slug: string; step: number; setStep: (step: number) => void; onClose: () => void; onSaid: (said: Said) => void }) {
  const query = useInspect(slug);
  if (query.data === undefined) {
    return query.isPending ? (
      <Loading>Asking the repository host about {slug}…</Loading>
    ) : (
      <div className="space-y-3">
        <LoadFailed title={`Could not inspect ${slug}`} error={query.error} />
        <Button variant="ghost" onClick={() => setStep(0)}>
          <ArrowLeft aria-hidden="true" />
          Back
        </Button>
      </div>
    );
  }
  return <Commands key={slug} inspected={query.data} step={step} setStep={setStep} onClose={onClose} onSaid={onSaid} />;
}

function Commands({ inspected, step, setStep, onClose, onSaid }: { inspected: OpInspected; step: number; setStep: (step: number) => void; onClose: () => void; onSaid: (said: Said) => void }) {
  const [base, setBase] = useState(inspected.default_branch);
  const [setup, setSetup] = useState(inspected.proposal.setup.join("\n"));
  const [test, setTest] = useState(inspected.proposal.test.join("\n"));
  const [planning, setPlanning] = useState(false);
  const baseId = useId();
  const setupId = useId();
  const testId = useId();
  const slug = inspected.slug;
  if (step === 2) {
    return (
      <div className="space-y-3">
        <p className="text-body">Values are optional, and put now (before the repository's apply, as the CLI does): use test or sandbox keys.</p>
        <ValuesPanel repo={slug} />
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="ghost" onClick={() => setStep(1)}>
            <ArrowLeft aria-hidden="true" />
            Back
          </Button>
          <Button onClick={() => setStep(3)}>
            Next
            <ArrowRight aria-hidden="true" />
          </Button>
        </div>
      </div>
    );
  }
  if (step === 3) {
    return (
      <div className="space-y-3">
        <ul className="space-y-1 text-body">
          <li>
            <Code>{slug}</Code> on <Code>{base.trim() === "" ? inspected.default_branch : base.trim()}</Code>
          </li>
          <li>Setup: {linesOf(setup).length > 0 ? linesOf(setup).map((line) => <Code key={line} className="mr-1">{line}</Code>) : "none"}</li>
          <li>Test: {linesOf(test).length > 0 ? linesOf(test).map((line) => <Code key={line} className="mr-1">{line}</Code>) : "none"}</li>
        </ul>
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="ghost" onClick={() => setStep(2)}>
            <ArrowLeft aria-hidden="true" />
            Back
          </Button>
          <Button onClick={() => setPlanning(true)}>Plan</Button>
        </div>
        {planning ? (
          <PlannedDialog
            title={`Add ${slug}?`}
            op="repos.add"
            args={{ slug, base: base.trim(), setup: linesOf(setup), test: linesOf(test) }}
            onClose={() => setPlanning(false)}
            onApplied={(result) => {
              setPlanning(false);
              onSaid(appliedText(result, `${slug} is added`));
              onClose();
            }}
          />
        ) : null}
      </div>
    );
  }
  const p = inspected.proposal;
  return (
    <div className="space-y-4">
      <p className="text-body">
        <Code>{slug}</Code> is {inspected.visibility}
        {inspected.empty === true ? ", and has no commit yet: nothing to propose." : p.stacks.length > 0 ? `; its files say ${p.stacks.join(", ")}.` : "."}
      </p>
      {inspected.visibility === "public" ? (
        <Alert variant="warning">
          This is a public repository. Text in its issues can steer the agents, and the agents reach every repository on this box and the
          values their runs see. Use test or sandbox keys for its values, and give public repositories a box of their own.
        </Alert>
      ) : null}
      {p.needs.length > 0 ? <Alert variant="warning">Its commands need {p.needs.join(", ")}, which this box may not have.</Alert> : null}
      {inspected.preparer ? <Alert>It pins its runtimes: the {inspected.preparer} extension installs them (Extensions).</Alert> : null}
      <Field label="Base branch" htmlFor={baseId}>
        <TextInput id={baseId} value={base} onChange={(event) => setBase(event.target.value)} autoComplete="off" spellCheck={false} autoCapitalize="off" />
      </Field>
      <Field label="Setup commands (one per line)" htmlFor={setupId}>
        <Textarea mono id={setupId} value={setup} onChange={(event) => setSetup(event.target.value)} rows={3} spellCheck={false} />
      </Field>
      <Field label="Test commands (one per line)" htmlFor={testId}>
        <Textarea mono id={testId} value={test} onChange={(event) => setTest(event.target.value)} rows={3} spellCheck={false} />
      </Field>
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="ghost" onClick={() => setStep(0)}>
          <ArrowLeft aria-hidden="true" />
          Back
        </Button>
        <Button onClick={() => setStep(2)}>
          Next
          <ArrowRight aria-hidden="true" />
        </Button>
      </div>
    </div>
  );
}
