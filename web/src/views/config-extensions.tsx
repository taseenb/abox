import { GitBranch } from "lucide-react";
import { useState } from "react";

import type { OpExtensions, OpExtStatus } from "@api/types";

import { FreshFirst } from "@/components/config/fresh";
import { ConfigFrame, SaidNotice, type Said } from "@/components/config/frame";
import { appliedText, PlannedDialog } from "@/components/config/plan";
import { AddDialog } from "@/components/extensions/add-dialog";
import { BackupDialog, backedUpText, RestoreDialog, restoredText } from "@/components/extensions/data-dialogs";
import { keptTree, nameOf, type Change } from "@/components/extensions/ext";
import { ExtensionRow } from "@/components/extensions/extension-row";
import { LocalSourceDialog } from "@/components/extensions/local-source-dialog";
import { OpDialog, runnableOps } from "@/components/extensions/op-dialog";
import { OptionsDialog } from "@/components/extensions/options-dialog";
import { PurgeDialog } from "@/components/extensions/purge-dialog";
import { StageDialog } from "@/components/extensions/stage-dialog";
import { UpdateDialog } from "@/components/extensions/update-dialog";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Section, Stack } from "@/components/ui/layout";
import { List } from "@/components/ui/list";
import { useExtensions, useExtStatus } from "@/lib/config";
import { KIND_ICONS } from "@/lib/icons";
import { OPENED_BY_LOGIN, opLinkOf } from "@/lib/open-to";
import { navigateTo, useLocation } from "@/lib/router";
import { usePages } from "@/lib/settings";
import { useTitle } from "@/lib/title";

export function ConfigExtensionsPage() {
  useTitle("Extensions");
  const query = useExtensions();
  const status = useExtStatus();
  const [said, setSaid] = useState<Said | null>(null);
  return (
    <ConfigFrame current="/config/extensions">
      <SaidNotice said={said} />
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not list the extensions" error={query.error} />
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <Extensions view={query.data} status={status.data} onSaid={setSaid} />
        </>
      )}
    </ConfigFrame>
  );
}

function Extensions({ view, status, onSaid }: { view: OpExtensions; status: OpExtStatus | undefined; onSaid: (said: Said) => void }) {
  const [change, setChange] = useState<Change | null>(null);
  const close = () => setChange(null);
  // abox web --open's op form (/config/extensions?op=ID.NAME&…): that installed extension's op, its form filled; only
  // when the login's `to` opened the page, never from a link to the query alone
  const { search, state } = useLocation();
  const link = state === OPENED_BY_LOGIN ? (opLinkOf(search) ?? undefined) : undefined;
  const linked = link === undefined ? undefined : view.extensions.find((ext) => runnableOps(ext).some((op) => op.name === link.op));
  const byId = new Map((status?.extensions ?? []).map((s) => [s.id, s]));
  const { pages } = usePages();
  const paged = new Set(pages.map((page) => page.id));
  return (
    <Stack gap={6}>
      <Section
        icon={KIND_ICONS.extension}
        title="Extensions"
        description="abox's own extensions and those from outside abox. Each row shows the extension's state, its risk, and its page in Settings if it has one."
        footer="Adding or removing an extension changes the configuration file. The plan shows what the box would install or remove."
      >
        <List label="Extensions">
          {view.extensions.map((ext) => (
            <ExtensionRow key={ext.id} ext={ext} status={byId.get(ext.id)} hasPage={paged.has(ext.id)} onChange={setChange} />
          ))}
        </List>
      </Section>
      <Section
        icon={KIND_ICONS.extension}
        title="From outside abox"
        description="Add an outside extension from a public git repository. The box clones it without credentials and shows what it does as root and for the agents. It installs the extension only after you approve it."
        footer="To add a folder or a zip file from your computer, run abox ext add --from PATH there."
        actions={
          <Button variant="outline" size="xs" onClick={() => setChange({ kind: "stage" })}>
            <GitBranch aria-hidden="true" />
            Add from a git URL
          </Button>
        }
      />
      {change?.kind === "stage" ? (
        <FreshFirst onClose={close}>
          <StageDialog
            onClose={close}
            onDone={(result, name) => {
              close();
              onSaid(appliedText(result, `${name} is added`));
            }}
          />
        </FreshFirst>
      ) : null}
      {change?.kind === "options" ? (
        <FreshFirst onClose={close}>
          <OptionsDialog ext={change.ext} onClose={close} onPlan={(options) => setChange({ kind: "add", ext: change.ext, options })} />
        </FreshFirst>
      ) : null}
      {change?.kind === "add" ? <AddDialog ext={change.ext} options={change.options} onClose={close} onSaid={onSaid} /> : null}
      {change?.kind === "update" ? (
        change.ext.source?.kind === "git" ? (
          <FreshFirst onClose={close}>
            <UpdateDialog
              ext={change.ext}
              back={change.back}
              onClose={close}
              onDone={(result, version) => {
                close();
                const said = change.back !== undefined ? `${nameOf(change.ext)} is back to ${change.back}` : `${nameOf(change.ext)} is updated${version !== "" ? ` to ${version}` : ""}`;
                onSaid(appliedText(result, said));
              }}
            />
          </FreshFirst>
        ) : (
          <LocalSourceDialog ext={change.ext} onClose={close} />
        )
      ) : null}
      {change?.kind === "remove" ? (
        <PlannedDialog
          title={`Remove ${nameOf(change.ext)}?`}
          op="ext.remove"
          args={{ id: change.ext.id }}
          apply="Remove"
          variant="danger"
          onClose={close}
          details={(planned) => (
            <>
              {(planned.deletes ?? []).map((path) => (
                <p key={path}>
                  After the apply, the box deletes the extension's source tree: <Code>{path}</Code>
                </p>
              ))}
            </>
          )}
          onApplied={(result) => {
            close();
            const tree = (result.deleted ?? []).length > 0 ? " and its source tree is deleted" : "";
            onSaid(appliedText(result, `${nameOf(change.ext)} is removed${tree}. Its data is kept until you purge it`));
          }}
        >
          {keptTree(change.ext) ? (
            <p>Nothing else of {nameOf(change.ext)} is on the box. This deletes the source tree that the outside catalog keeps. Its data stays until you purge it.</p>
          ) : (
            <p>This removes the extension from the configuration file and the box. Its data stays until you purge it.</p>
          )}
        </PlannedDialog>
      ) : null}
      {change?.kind === "backup" ? (
        <FreshFirst onClose={close}>
          <BackupDialog
            ext={change.ext}
            onClose={close}
            onDone={(result) => {
              close();
              onSaid({ variant: "info", text: backedUpText(change.ext, result) });
            }}
          />
        </FreshFirst>
      ) : null}
      {change?.kind === "restore" ? (
        <FreshFirst onClose={close}>
          <RestoreDialog
            ext={change.ext}
            onClose={close}
            onDone={(result) => {
              close();
              onSaid({ variant: "info", text: restoredText(change.ext, result) });
            }}
          />
        </FreshFirst>
      ) : null}
      {change?.kind === "ops" ? <OpDialog ext={change.ext} onClose={close} /> : null}
      {change === null && linked !== undefined ? <OpDialog ext={linked} link={link} onClose={() => navigateTo("/config/extensions", { replace: true })} /> : null}
      {change?.kind === "purge" ? (
        <PurgeDialog
          ext={change.ext}
          onClose={close}
          onDone={(result) => {
            close();
            onSaid({ variant: "info", text: (result.deleted ?? []).length > 0 ? `Deleted ${(result.deleted ?? []).join(", ")}.` : `${nameOf(change.ext)} had no data to delete.` });
          }}
        />
      ) : null}
    </Stack>
  );
}
