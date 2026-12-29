import { KeyRound, Plus, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";

import type { OpLoggedIn, OpProvider, OpProviders, OpRemoved } from "@api/types";

import { ConfirmOpDialog } from "@/components/controls/confirm-op";
import { ActionButton } from "@/components/settings/action";
import { SettingsFrame } from "@/components/settings/frame";
import { ProbeLine } from "@/components/settings/probe";
import { SecretDialog, SecretField } from "@/components/settings/secret-dialog";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/controls";
import { Field, TextInput } from "@/components/ui/fields";
import { Section } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { Menu, type MenuItem } from "@/components/ui/overlay";
import { StatusBadge } from "@/components/ui/status";
import { KIND_ICONS } from "@/lib/icons";
import { useProviders, useSecretOp, useSettingsRefresh, type SecretOp } from "@/lib/settings";
import type { Tone } from "@/lib/tones";
import { useTitle } from "@/lib/title";

/** As the box accepts it (`box.ValidProviderID`). */
export const PROVIDER_ID = /^[a-z0-9][a-z0-9.-]*$/;

export function SettingsProvidersPage() {
  useTitle("Provider settings");
  const query = useProviders();
  return (
    <SettingsFrame current="/settings/providers">
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read the model providers" error={query.error} />
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <ProviderSettings view={query.data} />
        </>
      )}
    </SettingsFrame>
  );
}

export function ProviderSettings({ view }: { view: OpProviders }) {
  return (
    <Section
      icon={KIND_ICONS.provider}
      title="Model providers"
      description="Each provider has one key, sealed on the box. The agents never see it, and this page never shows it again."
      actions={<AddProviderButton />}
    >
      {view.providers.length === 0 ? (
        <EmptyState icon={KIND_ICONS.provider} title="No provider yet">
          No model is configured and no key is sealed. Choose a model under Models, or add a provider's key.
        </EmptyState>
      ) : (
        <List label="Model providers">
          {view.providers.map((provider) => (
            <ProviderRow key={provider.id} provider={provider} />
          ))}
        </List>
      )}
    </Section>
  );
}

/** The key's state: sealed, the harness's own sign-in, or missing (an error when a model needs it). */
function keyState(provider: OpProvider): { tone: Tone; label: string } {
  if (provider.sealed) return { tone: "ok", label: "key sealed" };
  if (provider.sign_in === true) return { tone: "info", label: "sign-in" };
  return { tone: provider.users.length > 0 ? "error" : "warn", label: "key missing" };
}

function ProviderRow({ provider }: { provider: OpProvider }) {
  const [open, setOpen] = useState<"key" | "remove" | null>(null);
  const used = provider.users.length > 0;
  const key = keyState(provider);
  // the key's rarer actions: replacing it, removing it (not while a model uses it: the row says why)
  const more: MenuItem[] = provider.sealed
    ? [
        { label: "Replace key", icon: KeyRound, onSelect: () => setOpen("key") },
        { label: "Remove", icon: Trash2, danger: true, disabled: used, onSelect: () => setOpen("remove") },
      ]
    : [];
  return (
    <Row
      icon={KIND_ICONS.provider}
      title={<span className="font-mono">{provider.id}</span>}
      meta={
        <>
          {used ? `Used by ${provider.users.join(", ")}.` : "Not used by any model."}{" "}
          {provider.sealed && used ? "Change those models before you remove its key. " : null}
          {provider.sign_in === true ? "The harness uses its own sign-in for this provider, so no key is needed. " : null}
          {provider.env_names.length > 0 ? (
            <>
              Exported as <Code>{provider.env_names.join(", ")}</Code>.
            </>
          ) : (
            "abox cannot run it with one key."
          )}
        </>
      }
      status={<StatusBadge tone={key.tone}>{key.label}</StatusBadge>}
      actions={
        <>
          {provider.sealed && provider.testable ? (
            <ActionButton op="provider.test" args={{ id: provider.id }} label="Test" pending="Testing…" icon={<RefreshCw aria-hidden="true" />} />
          ) : null}
          {!provider.sealed ? (
            <Button variant="outline" size="sm" onClick={() => setOpen("key")}>
              <KeyRound aria-hidden="true" />
              Add key
            </Button>
          ) : null}
          {more.length > 0 ? <Menu label={`More for ${provider.id}`} items={more} /> : null}
          {open === "key" ? <KeyDialog id={provider.id} sealed={provider.sealed} onClose={() => setOpen(null)} /> : null}
          {open === "remove" ? <RemoveDialog id={provider.id} onClose={() => setOpen(null)} /> : null}
        </>
      }
    >
      {provider.sealed ? <ProbeLine probe={provider.probe} none={provider.testable ? "Not tested yet." : "abox cannot test this provider's key because its API is not OpenAI-style."} /> : undefined}
    </Row>
  );
}

async function login(op: SecretOp, id: string, key: string): Promise<OpLoggedIn | undefined> {
  return op.run<OpLoggedIn>("provider.login", { id, key, test: true });
}

function KeyDialog({ id, sealed, onClose }: { id: string; sealed: boolean; onClose: () => void }) {
  const op = useSecretOp();
  const refresh = useSettingsRefresh();
  const send = async (data: FormData) => {
    const result = await login(op, id, String(data.get("key") ?? "").trim());
    refresh({ catalog: true });
    return result !== undefined;
  };
  return (
    <SecretDialog
      title={sealed ? `Replace ${id}'s key` : `Add ${id}'s key`}
      fields={<SecretField label="API key" name="key" hint="Sealed on the box and never shown again." data-autofocus />}
      confirm="Seal the key"
      pending="Sealing…"
      op={op}
      send={send}
      onClose={onClose}
    >
      <KeyNote />
    </SecretDialog>
  );
}

const KeyNote = () => <p>If abox can test the key, it first uses the key in one free request that lists the provider's models. Then the box applies its configuration.</p>;

function AddProviderButton() {
  const [open, setOpen] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const op = useSecretOp();
  const refresh = useSettingsRefresh();
  const send = async (data: FormData) => {
    const id = String(data.get("provider") ?? "").trim();
    if (!PROVIDER_ID.test(id)) {
      setProblem("Enter the provider ID as the harness's catalog names it, such as deepseek, openrouter or zai. An ID has only lower-case letters, digits, dots and dashes.");
      return false;
    }
    setProblem(null);
    const result = await login(op, id, String(data.get("key") ?? "").trim());
    refresh({ catalog: true });
    return result !== undefined;
  };
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>
        <Plus aria-hidden="true" />
        Add a provider's key
      </Button>
      {open ? (
        <SecretDialog
          title="Add a provider's key"
          fields={
            <>
              <Field label="Provider" htmlFor="provider-id">
                <TextInput id="provider-id" name="provider" required autoComplete="off" spellCheck={false} autoCapitalize="off" placeholder="deepseek" data-autofocus />
              </Field>
              <SecretField label="API key" name="key" hint="Sealed on the box and never shown again." />
              {problem !== null ? <p className="text-label text-destructive">{problem}</p> : null}
            </>
          }
          confirm="Seal the key"
          pending="Sealing…"
          op={op}
          send={send}
          onClose={() => {
            setProblem(null);
            setOpen(false);
          }}
        >
          <KeyNote />
          <Alert>If no model uses the key yet, the box keeps it for later. To use it, choose one of its models under Models.</Alert>
        </SecretDialog>
      ) : null}
    </>
  );
}

function RemoveDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const refresh = useSettingsRefresh();
  return (
    <ConfirmOpDialog<OpRemoved>
      call={{ name: "provider.logout", args: { id } }}
      title={`Remove ${id}'s key?`}
      confirm="Remove the key"
      pending="Removing…"
      danger
      onClose={onClose}
      onDone={() => refresh({ reads: false, catalog: true })}
    >
      <p>This deletes the sealed key from the box. No model uses this provider. You can add its key again later, in the same way as the first time.</p>
    </ConfirmOpDialog>
  );
}

