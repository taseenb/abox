import type { SearchHit } from "@api/types";
import { useQuery } from "@tanstack/react-query";
import { SearchX } from "lucide-react";
import type { FormEvent } from "react";

import { LoadMore } from "@/components/data-table";
import { Marked } from "@/components/marked";
import { Dimmed, Loading, LoadFailed } from "@/components/states";
import { Time } from "@/components/time";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState, FilterBar } from "@/components/ui/controls";
import { Field, OptionSelect, SyncedInput } from "@/components/ui/fields";
import { Page, Surface } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { api } from "@/lib/api";
import { useCursorRows } from "@/lib/cursor";
import { formatInt } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { Link } from "@/lib/router";
import { TRAIL_KINDS } from "@/lib/trail-text";
import { useTitle } from "@/lib/title";
import { APPLIED_AT_ONCE, useUrlState } from "@/lib/url-state";

/** The URL is the query (`/search?q=`), so a result list can be pasted. */
const SEARCH_FILTERS = { q: "", repo: "", kind: "" };
const PAGE = 50;

const SEARCHABLE = new Set(["tool", "assistant", "user", "shell", "session"]);
const KINDS = TRAIL_KINDS.filter(([kind]) => SEARCHABLE.has(kind));

const hitLink = (hit: SearchHit): string => `/runs/${encodeURIComponent(hit.run_id)}?n=${hit.n}`;

/** A hit: the run and the record it is in (the link opens the run's trail at it), what kind of record, the text. */
function Hit({ hit, q }: { hit: SearchHit; q: string }) {
  return (
    <Row
      icon={KIND_ICONS.trail}
      title={
        <span className="inline-flex max-w-full items-center gap-2">
          <Link to={hitLink(hit)} className="min-w-0 truncate hover:underline">
            <Code>{hit.run_id}</Code>
          </Link>
          <Badge>{hit.kind}</Badge>
          {hit.name !== null ? <Code>{hit.name}</Code> : null}
        </span>
      }
      meta={`record ${hit.n}`}
      value={<Time value={hit.ts} className="text-meta whitespace-nowrap text-muted-foreground" />}
    >
      <p className="text-body break-words whitespace-pre-wrap text-muted-foreground">
        <Marked text={hit.snippet} query={q} />
      </p>
    </Row>
  );
}

export function SearchPage() {
  const [filters, setFilters] = useUrlState(SEARCH_FILTERS);
  const q = filters.q.trim();
  useTitle(q === "" ? "Search" : `Search: ${q}`);
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: 60_000 });
  const list = useCursorRows({
    queryKey: ["search", q, filters.repo, filters.kind],
    fetchPage: (cursor) => api.search({ q, repo: filters.repo, kind: filters.kind, limit: PAGE, cursor }),
    items: (page) => page.hits,
    enabled: q !== "",
    refetchOnWindowFocus: false, // results do not change under the reader; a new search is asked for
  });

  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    setFilters({ q: String(data.get("q") ?? "").trim(), repo: String(data.get("repo") ?? "").trim() });
  };

  return (
    <Page icon={KIND_ICONS.search} title="Search" description="Find a word in what the agents did, across every run: their prompts, the model's replies, the commands and their output.">
      <Surface className="p-4">
        <FilterBar label="Search the trails" onSubmit={onSubmit} actions={<Button type="submit">Search</Button>}>
          <Field label="Words" htmlFor="s-q">
            <SyncedInput id="s-q" name="q" type="search" value={filters.q} placeholder="a word in a prompt, a command or an output" autoComplete="off" autoFocus={q === ""} />
          </Field>
          <Field label="Repository" htmlFor="s-repo">
            <SyncedInput id="s-repo" name="repo" value={filters.repo} placeholder="OWNER/REPO" autoComplete="off" />
          </Field>
          <Field label="Kind" htmlFor="s-kind">
            <OptionSelect id="s-kind" anyLabel="All kinds" value={filters.kind} onChange={(event) => setFilters({ kind: event.target.value }, APPLIED_AT_ONCE)} options={KINDS} />
          </Field>
        </FilterBar>
      </Surface>

      {q === "" ? (
        <EmptyState icon={KIND_ICONS.search} title="Search what the agents did">
          Type a word to find it in the prompts, model replies, commands and command output of every run. The search covers the text that the trail
          stored. Secrets in it are masked, and each text is cut to 500 characters, so only the first part of a long output is searched. Several words
          are searched as a phrase.
          {meta.data !== undefined ? ` ${formatInt(meta.data.index.trail_records)} records are searchable.` : ""}
        </EmptyState>
      ) : list.error !== null && list.rows.length === 0 ? (
        <LoadFailed title="Could not search" error={list.error} />
      ) : list.loading ? (
        <Loading>Searching…</Loading>
      ) : list.rows.length === 0 ? (
        <EmptyState icon={SearchX} title={`Nothing found for “${q}”${filters.repo !== "" || filters.kind !== "" ? " with these filters" : ""}`}>
          Several words are searched as a phrase: next to each other, in that order. The last word may be only the start of a word, so "auth" finds "authentication".
        </EmptyState>
      ) : (
        <Dimmed when={list.stale} className="space-y-3">
          <List label="Search results">
            {list.rows.map((hit) => (
              <Hit key={`${hit.run_id}-${hit.session}-${hit.n}`} hit={hit} q={q} />
            ))}
          </List>
          <LoadMore noun="result" count={list.rows.length} hasMore={list.hasMore} loading={list.loadingMore} onMore={list.loadMore} suffix=", newest first" />
        </Dimmed>
      )}
    </Page>
  );
}
