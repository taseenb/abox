import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";

import type { PageView } from "@api/types";

import { ExtIcon } from "@/components/extensions/ext-icon";
import { OpAnswer } from "@/components/extensions/op-dialog";
import { SettingsFrame } from "@/components/settings/frame";
import { Loading, LoadFailed } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Section } from "@/components/ui/layout";
import { api } from "@/lib/api";
import { useExtensions } from "@/lib/config";
import { KIND_ICONS } from "@/lib/icons";
import { clientFor, OP_ID, pageBroker, sendTheme } from "@/lib/page-broker";
import { Link, Redirect, useLocation, useParams } from "@/lib/router";
import { settingsTabs, usePages } from "@/lib/settings";
import { useResolvedTheme } from "@/lib/theme";
import { useTitle } from "@/lib/title";

/** `/settings`: the first tab, once the box has said which extensions' pages it has. */
export function SettingsIndex() {
  const meta = usePages();
  if (meta.isPending) {
    return (
      <SettingsFrame current="/settings">
        <Loading />
      </SettingsFrame>
    );
  }
  const first = settingsTabs(meta.pages)[0]?.to ?? "/settings/providers";
  return <Redirect to={first} />;
}

/** `/settings/x/:id`: an extension's page, framed and sandboxed; it asks the box through the broker only. */
export function SettingsExtensionPage() {
  const { id = "" } = useParams();
  const meta = usePages();
  const page = meta.pages.find((candidate) => candidate.id === id);
  // its extension's icon (ext.list's): the page's own icon until the list answers, or without one
  const icon = useExtensions().data?.extensions.find((candidate) => candidate.id === id)?.icon;
  useTitle(page !== undefined ? `${page.title} settings` : "Settings");
  const op = new URLSearchParams(useLocation().search).get("op");
  const returned = op !== null && OP_ID.test(op) ? op : null;
  return (
    <SettingsFrame current={`/settings/x/${id}`}>
      {meta.data === undefined ? (
        meta.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read the box's pages" error={meta.error} />
        )
      ) : page === undefined ? (
        returned !== null ? (
          <HandoffAnswer id={id} op={returned} />
        ) : (
          <Alert variant="warning" title="No such page">
            No installed extension has a page named {id}.
          </Alert>
        )
      ) : (
        <Section
          icon={page.harness === true ? KIND_ICONS.harness : KIND_ICONS.page}
          lead={icon !== undefined ? <ExtIcon src={icon} size={40} /> : undefined}
          title={page.title}
          description={`This page belongs to the ${page.harness === true ? "harness" : "extension"}. It runs in a sandbox and can ask the box only for the operations it declares.`}
        >
          <PageFrame key={`${page.id}?${returned ?? ""}`} page={page} returned={returned} />
        </Section>
      )}
    </SettingsFrame>
  );
}

/** How long the UI waits for a returned hand-off's operation: a page's poll waits as long (page-broker.ts). */
const HANDOFF_WAIT_S = 660;

/**
 * A hand-off begun from the Operations form of an extension with no page comes back here (`/settings/x/ID?op=`): the
 * UI waits for the operation and shows its answer, with the way back to the extensions.
 */
function HandoffAnswer({ id, op }: { id: string; op: string }) {
  const query = useQuery({
    queryKey: ["handoff-answer", op],
    queryFn: () => api.awaitOp<unknown>(op, HANDOFF_WAIT_S),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    retry: false,
  });
  return (
    <Section
      icon={KIND_ICONS.extension}
      title={`${id}'s operation`}
      description="The operation came back from the other site. Its answer shows here once it ends."
      footer={
        <Link to="/config/extensions" className="underline">
          Back to Extensions
        </Link>
      }
    >
      {query.isPending ? (
        <Loading>Waiting for the operation…</Loading>
      ) : query.isError ? (
        <LoadFailed title="The operation failed" error={query.error} />
      ) : (
        <OpAnswer result={query.data} />
      )}
    </Section>
  );
}

interface Asked {
  url: string;
  host: string;
  answer: (yes: boolean) => void;
}

function PageFrame({ page, returned }: { page: PageView; returned: string | null }) {
  const ref = useRef<HTMLIFrameElement>(null);
  const theme = useResolvedTheme();
  const themeNow = useRef(theme);
  const [asked, setAsked] = useState<Asked | null>(null);
  useEffect(() => {
    const confirm = (url: string, host: string) => new Promise<boolean>((answer) => setAsked({ url, host, answer }));
    const listener = pageBroker(page, () => ref.current?.contentWindow, returned, clientFor(page.id, confirm));
    window.addEventListener("message", listener);
    return () => window.removeEventListener("message", listener);
  }, [page, returned]);
  useEffect(() => {
    themeNow.current = theme;
    sendTheme(ref.current?.contentWindow, theme);
  }, [theme]);
  const answer = (yes: boolean) => {
    asked?.answer(yes);
    setAsked(null);
  };
  return (
    <>
      {asked !== null && (
        <Dialog
          title={`Open ${asked.host} in a new tab?`}
          onClose={() => answer(false)}
          actions={
            <>
              <Button variant="outline" data-autofocus onClick={() => answer(false)}>
                Cancel
              </Button>
              <Button onClick={() => answer(true)}>
                Open {asked.host}
              </Button>
            </>
          }
        >
          <p>
            The {page.title} page asks to open <code className="break-all">{asked.url}</code>.
          </p>
        </Dialog>
      )}
      <iframe
        ref={ref}
        title={page.title}
        src={`/x/${page.id}/${returned !== null ? `?op=${returned}` : ""}`}
        sandbox="allow-scripts allow-forms"
        referrerPolicy="no-referrer"
        onLoad={() => sendTheme(ref.current?.contentWindow, themeNow.current)}
        className="kit-bordered block h-pane min-h-96 w-full"
      />
    </>
  );
}
