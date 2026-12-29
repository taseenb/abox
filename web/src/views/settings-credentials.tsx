import type { OpCredential } from "@api/types";

import { SettingsFrame } from "@/components/settings/frame";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Code } from "@/components/ui/code";
import { Section } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { KIND_ICONS } from "@/lib/icons";
import { useAuthStatus } from "@/lib/settings";
import { useTitle } from "@/lib/title";

/** Its label without the trailing "(name)" the CLI's list adds. */
const titleOf = (credential: OpCredential) => credential.label.replace(` (${credential.name})`, "");

/** Every credential the box holds, sealed or missing: never a value, and nothing to do here. */
export function SettingsCredentialsPage() {
  useTitle("Credentials");
  const query = useAuthStatus();
  return (
    <SettingsFrame current="/settings/credentials">
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read the box's credentials" error={query.error} />
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <Section
            icon={KIND_ICONS.credential}
            title="Credentials"
            description={
              <>
                The installer, Settings and the extensions seal these on the box. Replace one from its own tab, or from a terminal with <Code>sudo abox auth set NAME</Code>.
              </>
            }
          >
            <List label="Credentials">
              {query.data.credentials.map((credential) => (
                <Row
                  key={credential.name}
                  icon={KIND_ICONS.credential}
                  title={titleOf(credential)}
                  meta={
                    credential.not_connected ? (
                      <>
                        <span className="font-mono">{credential.name}</span> · The box is not connected yet. Run <Code>{credential.not_connected}</Code> to connect it.
                      </>
                    ) : (
                      <span className="font-mono">{credential.name}</span>
                    )
                  }
                  status={<CredentialState credential={credential} />}
                />
              ))}
            </List>
          </Section>
        </>
      )}
    </SettingsFrame>
  );
}

/** Sealed, missing, not used under the extension's options (neutral: nothing is missing), or not connected yet (its
 * reason in the row's meta). */
function CredentialState({ credential }: { credential: OpCredential }) {
  if (credential.sealed) return <StatusBadge tone="ok">sealed</StatusBadge>;
  if (credential.not_used) return <StatusBadge tone="neutral">not used ({credential.not_used})</StatusBadge>;
  if (credential.not_connected) return <StatusBadge tone="neutral">not connected yet</StatusBadge>;
  return <StatusBadge tone="warn">missing</StatusBadge>;
}
